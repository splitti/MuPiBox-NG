package server

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Operating states recorded with every battery sample, so the battery history
// can show what the box was doing while it drained. When several apply, the
// first one in this list wins.
const (
	powerStateStandby    = "standby"
	powerStateDisplayOff = "display_off"
	powerStateIdle       = "idle"
	powerStatePlaying    = "playing"
	powerStateInUse      = "in_use"
)

var powerStateOrder = []string{powerStateStandby, powerStateDisplayOff, powerStateIdle, powerStatePlaying, powerStateInUse}

// powerStateTracker collects which state the box was in during the running
// minute and the CPU load since the previous battery sample.
type powerStateTracker struct {
	mu        sync.Mutex
	uiStage   string // last idle stage reported by the touch UI; "" = never reported
	counts    map[string]int
	cpuTotal  uint64
	cpuIdle   uint64
	cpuAt     time.Time
	cpuPrimed bool
}

func validUIIdleStage(stage string) bool {
	switch stage {
	case "awake", "dimmed", "screensaver", "off":
		return true
	}
	return false
}

// resolvePowerState applies the priority order. Without any UI report and
// without playback or standby the state is unknown ("").
func resolvePowerState(standby, playing bool, uiStage string) string {
	switch {
	case standby:
		return powerStateStandby
	case uiStage == "off":
		return powerStateDisplayOff
	case uiStage == "dimmed" || uiStage == "screensaver":
		return powerStateIdle
	case playing:
		return powerStatePlaying
	case uiStage == "awake":
		return powerStateInUse
	}
	return ""
}

func (t *powerStateTracker) setUIStage(stage string) {
	t.mu.Lock()
	t.uiStage = stage
	t.mu.Unlock()
}

func (t *powerStateTracker) stage() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.uiStage
}

// observe counts one look at the current state; the battery monitor calls it
// on every tick (every 15 s).
func (t *powerStateTracker) observe(state string) {
	if state == "" {
		return
	}
	t.mu.Lock()
	if t.counts == nil {
		t.counts = map[string]int{}
	}
	t.counts[state]++
	t.mu.Unlock()
}

// takeDominant returns the state seen most often since the last call and
// starts counting anew. Ties go to the higher-priority state.
func (t *powerStateTracker) takeDominant() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	best, bestCount := "", 0
	for _, state := range powerStateOrder {
		if n := t.counts[state]; n > bestCount {
			best, bestCount = state, n
		}
	}
	t.counts = map[string]int{}
	return best
}

// takeCPUPercent returns the average CPU load since the previous call, or
// nil for the first call or after a long pause (no meaningful average).
func (t *powerStateTracker) takeCPUPercent(now time.Time, total, idle uint64, ok bool) *float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !ok {
		t.cpuPrimed = false
		return nil
	}
	prevTotal, prevIdle, prevAt, primed := t.cpuTotal, t.cpuIdle, t.cpuAt, t.cpuPrimed
	t.cpuTotal, t.cpuIdle, t.cpuAt, t.cpuPrimed = total, idle, now, true
	if !primed || total <= prevTotal || idle < prevIdle || now.Sub(prevAt) > 3*time.Minute {
		return nil
	}
	busy := 100 * (1 - float64(idle-prevIdle)/float64(total-prevTotal))
	busy = math.Round(math.Max(0, math.Min(100, busy))*10) / 10
	return &busy
}

func (a *API) currentPowerState() string {
	return resolvePowerState(a.StandbyActive(), a.parentalPlaybackActive(), a.powerState.stage())
}

func (a *API) registerPowerStateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ui/idle-state", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("UI idle state is local-only"))
			return
		}
		var input struct {
			Stage string `json:"stage"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		stage := strings.TrimSpace(input.Stage)
		if !validUIIdleStage(stage) {
			problem(w, http.StatusBadRequest, errors.New("stage must be awake, dimmed, screensaver or off"))
			return
		}
		a.powerState.setUIStage(stage)
		jsonResponse(w, http.StatusOK, map[string]string{"stage": stage})
	})
}
