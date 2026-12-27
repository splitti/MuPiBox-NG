package server

// WLED lights (F25-F28): the core talks to the controllers; the community app
// only sees names and states, never an address.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/wled"
)

const (
	wledMaxDevices = 8
	// How long the list shown to apps is reused.
	wledListFor = 3 * time.Second
	// Polls during which a missed event is repeated, about a minute.
	wledRetries = 30
)

// Replaced by tests.
var (
	wledPoll = 2 * time.Second
	// The box is really going down, not just the service restarting.
	wledSystemStopping = func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		out, _ := exec.CommandContext(ctx, "systemctl", "is-system-running").Output()
		return strings.TrimSpace(string(out)) == "stopping"
	}
)

var wledID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)

type wledRuntime struct {
	mu     sync.Mutex
	base   context.Context
	cancel context.CancelFunc
	// last command of an app, for the rate limit
	appAt time.Time
	// the shutdown action goes out once
	offSent  bool
	listMu   sync.Mutex
	list     []wledAppDevice
	listedAt time.Time
}

type wledAppDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Reachable bool   `json:"reachable"`
	wled.Status
}

// wledAppList asks all allowed devices at once, so that a dead one does not
// make the others look gone.
func (a *API) wledAppList(ctx context.Context) ([]wledAppDevice, error) {
	a.wled.listMu.Lock()
	defer a.wled.listMu.Unlock()
	if a.wled.list != nil && time.Since(a.wled.listedAt) < wledListFor {
		return a.wled.list, nil
	}
	cfg, err := a.Store.LoadWLED()
	if err != nil {
		return nil, err
	}
	out := []wledAppDevice{}
	for _, d := range cfg.Devices {
		if d.Child {
			out = append(out, wledAppDevice{ID: d.ID, Name: d.Name, Status: wled.Status{MAC: d.Address}})
		}
	}
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(entry *wledAppDevice) {
			defer wg.Done()
			status, err := wled.Read(ctx, entry.MAC)
			status.Name, status.MAC, status.Version = "", "", ""
			entry.Status, entry.Reachable = status, err == nil
		}(&out[i])
	}
	wg.Wait()
	a.wled.list, a.wled.listedAt = out, time.Now()
	return out, nil
}

func validateWLED(c store.WLEDConfig) (store.WLEDConfig, error) {
	if len(c.Devices) > wledMaxDevices {
		return c, errors.New("too many devices")
	}
	seen := map[string]bool{}
	for i := range c.Devices {
		d := &c.Devices[i]
		d.Name = strings.TrimSpace(clipRunes(d.Name, 60))
		if !wledID.MatchString(d.ID) || seen[d.ID] || d.Name == "" {
			return c, errors.New("every device needs its own ID and a name")
		}
		seen[d.ID] = true
		address, err := wled.ParseAddress(d.Address)
		if err != nil {
			return c, err
		}
		d.Address = address
		for event, action := range d.Events {
			known := false
			for _, e := range wled.Events {
				known = known || e == event
			}
			if !known {
				return c, errors.New("unknown event")
			}
			if _, err = action.Command(); err != nil {
				return c, err
			}
		}
	}
	if c.Devices == nil {
		c.Devices = []store.WLEDDevice{}
	}
	return c, nil
}

func wledHasEvents(c store.WLEDConfig) bool {
	for _, d := range c.Devices {
		if len(d.Events) > 0 {
			return true
		}
	}
	return false
}

// wledFire sends one event to every device that has an action for it, all at
// once, and returns the devices that did not take it.
func wledFire(ctx context.Context, c store.WLEDConfig, event string) store.WLEDConfig {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed store.WLEDConfig
	for _, d := range c.Devices {
		action, found := d.Events[event]
		if !found {
			continue
		}
		command, err := action.Command()
		if err != nil {
			continue
		}
		wg.Add(1)
		go func(d store.WLEDDevice) {
			defer wg.Done()
			if wled.Send(ctx, d.Address, command) != nil {
				mu.Lock()
				failed.Devices = append(failed.Devices, d)
				mu.Unlock()
			}
		}(d)
	}
	wg.Wait()
	return failed
}

// wledTimer notices that a sleep timer ran out, as opposed to being cancelled.
type wledTimer struct{ ends time.Time }

func (t *wledTimer) ended(status ParentalControlStatus, now time.Time) bool {
	if ends, err := time.Parse(time.RFC3339, status.SleepTimerEndsAt); err == nil {
		t.ends = ends
	} else if now.Before(t.ends) {
		t.ends = time.Time{}
	}
	if t.ends.IsZero() || now.Before(t.ends) {
		return false
	}
	if status.QuietNow || status.SleepTimerEndsAt != "" || status.SleepReleaseAt != "" {
		return true
	}
	t.ends = time.Time{}
	return false
}

func (a *API) wledSituation(timer *wledTimer, now time.Time) wled.Situation {
	status := a.parentalStatusAt(now)
	return wled.Situation{
		Playing:    a.parentalPlaybackActive(),
		Standby:    a.StandbyActive(),
		Quiet:      status.QuietNow || status.InQuietWindow,
		TimerEnded: timer.ended(status, now),
	}
}

// StartWLED watches the box for the events devices react to. Without such a
// device nothing runs.
func (a *API) StartWLED(ctx context.Context) {
	a.wled.mu.Lock()
	a.wled.base = ctx
	a.wled.mu.Unlock()
	a.restartWLED(true)
}

// wledWanted says whether lights have to react to what the box does.
func (a *API) wledWanted() (store.WLEDConfig, bool) {
	if a.Store == nil {
		return store.WLEDConfig{}, false
	}
	cfg, err := a.Store.LoadWLED()
	return cfg, err == nil && wledHasEvents(cfg) && a.integrationActive("wled")
}

// syncWLED starts or ends the watching if that is due. A running one is left
// alone, it knows about timers and events still to be delivered.
func (a *API) syncWLED() {
	_, wanted := a.wledWanted()
	a.wled.mu.Lock()
	differs := a.wled.base != nil && !a.wled.offSent && wanted != (a.wled.cancel != nil)
	a.wled.mu.Unlock()
	if differs {
		a.restartWLED(false)
	}
}

func (a *API) restartWLED(boot bool) {
	a.wled.mu.Lock()
	defer a.wled.mu.Unlock()
	if a.wled.cancel != nil {
		a.wled.cancel()
		a.wled.cancel = nil
	}
	if a.wled.base == nil || a.Store == nil {
		return
	}
	cfg, wanted := a.wledWanted()
	if !wanted {
		return
	}
	ctx, cancel := context.WithCancel(a.wled.base)
	a.wled.cancel = cancel
	a.runBackground(func(background context.Context) {
		defer cancel()
		stop := context.AfterFunc(background, cancel)
		defer stop()
		for _, d := range cfg.Devices {
			if len(d.Events) > 0 {
				wled.Prepare(ctx, d.Address)
			}
		}
		timer := &wledTimer{}
		// After a boot the lights are brought to the present state: what
		// already holds, such as quiet hours, counts as a change.
		var before wled.Situation
		var pending store.WLEDConfig
		last := wled.EventStart
		if boot {
			pending = wledFire(ctx, cfg, last)
		} else {
			before = a.wledSituation(timer, time.Now())
		}
		tries, missed := 0, false
		tick := time.NewTicker(wledPoll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			now := a.wledSituation(timer, time.Now())
			// A gap between two titles is not the end of playback.
			if before.Playing && !now.Playing && !missed {
				missed, now.Playing = true, true
			} else {
				missed = false
			}
			if event := wled.Next(before, now); event != "" {
				last, tries = event, 0
				pending = wledFire(ctx, cfg, last)
			} else if len(pending.Devices) > 0 && tries < wledRetries {
				// The network may not be up yet: the latest event is repeated
				// for the devices that missed it.
				tries++
				pending = wledFire(ctx, pending, last)
			}
			before = now
		}
	})
}

// wledPoweroff sends the shutdown action while the network is still there,
// and never holds the shutdown up for more than a second.
func (a *API) wledPoweroff() {
	cfg, wanted := a.wledWanted()
	if !wanted {
		return
	}
	a.wled.mu.Lock()
	sent := a.wled.offSent
	a.wled.offSent = true
	if a.wled.cancel != nil {
		a.wled.cancel()
		a.wled.cancel = nil
	}
	a.wled.mu.Unlock()
	if !sent {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		wledFire(ctx, cfg, wled.EventShutdown)
	}
}

// wledPowerFailed brings the lights back to work when the box stays on after
// all.
func (a *API) wledPowerFailed() {
	a.wled.mu.Lock()
	sent := a.wled.offSent
	a.wled.offSent = false
	a.wled.mu.Unlock()
	if sent {
		a.restartWLED(false)
	}
}

// wledShutdown runs when the service ends. A restart or an update leaves the
// lights alone.
func (a *API) wledShutdown() {
	a.wled.mu.Lock()
	running := a.wled.cancel != nil
	a.wled.mu.Unlock()
	if running && wledSystemStopping() {
		a.wledPoweroff()
	}
}

func (a *API) wledDevice(id string) (store.WLEDDevice, bool) {
	cfg, err := a.Store.LoadWLED()
	if err == nil {
		for _, d := range cfg.Devices {
			if d.ID == id {
				return d, true
			}
		}
	}
	return store.WLEDDevice{}, false
}

type wledCommandInput struct {
	ID         string `json:"id"`
	On         *bool  `json:"on"`
	Brightness int    `json:"brightness"`
	Preset     int    `json:"preset"`
	Color      string `json:"color"`
	Effect     *int   `json:"effect"`
}

func (in wledCommandInput) command() (wled.Command, error) {
	c := wled.Command{On: in.On, Brightness: in.Brightness, Preset: in.Preset, Effect: in.Effect}
	if in.Color != "" {
		raw, err := strconv.ParseUint(strings.TrimPrefix(in.Color, "#"), 16, 32)
		if len(in.Color) != 7 || in.Color[0] != '#' || err != nil {
			return c, errors.New("colour must be #rrggbb")
		}
		c.Color = &[3]uint8{uint8(raw >> 16), uint8(raw >> 8), uint8(raw)}
	}
	return c, c.Validate()
}

// wledBridge answers the app bridge. The caller has checked the permission.
func (a *API) wledBridge(w http.ResponseWriter, r *http.Request, method string, params json.RawMessage) {
	if a.Store == nil {
		problem(w, 503, errors.New("store unavailable"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	switch method {
	case "wled.list":
		out, err := a.wledAppList(ctx)
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"devices": out})
	case "wled.command":
		var in wledCommandInput
		if json.Unmarshal(params, &in) != nil {
			problem(w, 400, errors.New("invalid command"))
			return
		}
		command, err := in.command()
		if err != nil {
			problem(w, 400, err)
			return
		}
		d, ok := a.wledDevice(in.ID)
		if !ok || !d.Child {
			problem(w, 404, errors.New("unknown device"))
			return
		}
		if a.parentalStatusAt(time.Now()).Locked {
			problem(w, 403, errors.New("not available during the rest time"))
			return
		}
		a.wled.mu.Lock()
		early := time.Since(a.wled.appAt) < 200*time.Millisecond
		if !early {
			a.wled.appAt = time.Now()
		}
		a.wled.mu.Unlock()
		if early {
			problem(w, 429, errors.New("too many commands"))
			return
		}
		if err = wled.Send(ctx, d.Address, command); err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	default:
		problem(w, 404, errors.New("unknown method"))
	}
}

func (a *API) registerWLEDRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h func(http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !a.requireAdminProtected(w, r) {
				return
			}
			if a.Store == nil {
				problem(w, 503, errors.New("store unavailable"))
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			h(w, r)
		})
	}
	read := func(w http.ResponseWriter, r *http.Request, into any) bool {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		d.DisallowUnknownFields()
		if err := d.Decode(into); err != nil {
			problem(w, 400, err)
			return false
		}
		return true
	}
	handle("GET /api/admin/wled", func(w http.ResponseWriter, r *http.Request) {
		cfg, err := a.Store.LoadWLED()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"devices": cfg.Devices, "events": wled.Events})
	})
	handle("PUT /api/admin/wled", func(w http.ResponseWriter, r *http.Request) {
		var in store.WLEDConfig
		if !read(w, r, &in) {
			return
		}
		good, err := validateWLED(in)
		if err != nil {
			problem(w, 400, err)
			return
		}
		if err = a.Store.SaveWLED(good); err != nil {
			problem(w, 500, err)
			return
		}
		a.restartWLED(false)
		a.wled.listMu.Lock()
		a.wled.list = nil
		a.wled.listMu.Unlock()
		jsonResponse(w, 200, map[string]any{"devices": good.Devices})
	})
	handle("POST /api/admin/wled/probe", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Address string `json:"address"`
		}
		if !read(w, r, &in) {
			return
		}
		address, err := wled.ParseAddress(in.Address)
		if err != nil {
			problem(w, 400, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		status, err := wled.Read(ctx, address)
		if err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"address": address, "status": status})
	})
	handle("POST /api/admin/wled/discover", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		addresses, err := wled.Discover(ctx)
		if err != nil {
			problem(w, 502, errors.New("search not possible on this network"))
			return
		}
		type found struct {
			Address string `json:"address"`
			Name    string `json:"name"`
			MAC     string `json:"mac"`
		}
		out := []found{}
		probe, done := context.WithTimeout(r.Context(), 6*time.Second)
		defer done()
		for _, address := range addresses {
			if status, err := wled.Read(probe, address); err == nil {
				out = append(out, found{address, status.Name, status.MAC})
			}
		}
		// USB ports are only listed; one is opened when a parent picks it.
		for _, address := range wled.SerialAddresses() {
			out = append(out, found{Address: address, Name: "USB"})
		}
		jsonResponse(w, 200, map[string]any{"devices": out})
	})
	handle("POST /api/admin/wled/command", func(w http.ResponseWriter, r *http.Request) {
		var in wledCommandInput
		if !read(w, r, &in) {
			return
		}
		command, err := in.command()
		if err != nil {
			problem(w, 400, err)
			return
		}
		d, ok := a.wledDevice(in.ID)
		if !ok {
			problem(w, 404, errors.New("unknown device"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		if err = wled.Send(ctx, d.Address, command); err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
}
