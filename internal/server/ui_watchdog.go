package server

// The touchscreen UI asks for /api/ui-state twice a second, also with the
// screensaver on and the display dark. systemd restarts a UI that crashed, but
// not one that hangs; its silence is the only sign of that. A UI that still
// asks but ignores touches cannot be told apart from a healthy one here.

import (
	"context"
	"log"
	"time"
)

const (
	uiWatchInterval = 10 * time.Second
	uiSilentTicks   = 6 // a minute without a single request
	uiRestartPause  = 10 * time.Minute
)

type uiWatch struct {
	seen      uint64
	silent    int
	armed     bool // the running UI has asked since the last restart or standby
	restarted time.Time
}

// tick reports whether the UI has to be restarted now.
func (w *uiWatch) tick(polls uint64, standby bool, now time.Time) bool {
	switch {
	case standby: // the UI is frozen on purpose
		w.seen, w.silent, w.armed = polls, 0, false
	case polls != w.seen:
		w.seen, w.silent, w.armed = polls, 0, true
	case w.armed:
		w.silent++
		if w.silent >= uiSilentTicks && (w.restarted.IsZero() || now.Sub(w.restarted) >= uiRestartPause) {
			w.silent, w.armed, w.restarted = 0, false, now
			return true
		}
	}
	return false
}

func (a *API) inStandby() bool {
	a.standby.mu.Lock()
	defer a.standby.mu.Unlock()
	return a.standby.active
}

// uiSilent: no request of the screen's UI for a few seconds.
func (a *API) uiSilent(now time.Time) bool {
	last := a.uiLastPoll.Load()
	return last != 0 && now.Sub(time.Unix(0, last)) > 5*time.Second
}

func (a *API) restartHangingUI(ctx context.Context) {
	if a.Connectivity == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	if err := a.Connectivity.RestartUI(ctx); err != nil {
		log.Printf("ui watchdog: restart failed: %v", err)
	}
}

// StartUIWatchdog restarts a touchscreen UI that stopped answering.
func (a *API) StartUIWatchdog(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(uiWatchInterval)
		defer ticker.Stop()
		var watch uiWatch
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if watch.tick(a.uiLocalPolls.Load(), a.inStandby(), time.Now()) {
					log.Printf("MUPIBOX_UI_HANGING: no request for a minute, restarting the touchscreen UI")
					a.restartHangingUI(ctx)
				}
			}
		}
	}()
}
