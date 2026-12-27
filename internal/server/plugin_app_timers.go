package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"sort"
	"sync"
	"time"

	"log"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

// Timers belong to the running core, not the WebEngine process. No timer
// goroutine per app, disk polling, or unbounded queue is necessary. A due
// timer is dispatched at most once through the existing native UI poll.
const (
	pluginTimerMinDelay    = 5 * time.Second
	pluginTimerMaxDelay    = 30 * 24 * time.Hour
	pluginTimerLaunchGrace = 5 * time.Minute
	pluginTimerLimit       = 64
)

type pluginTimerKey struct {
	AppID, Profile string
	Slot           int
}
type pluginTimer struct {
	Slot      int       `json:"slot"`
	DueAt     time.Time `json:"dueAt"`
	Delivered bool      `json:"delivered"`
	Version   string    `json:"-"`
}
type pluginTimerState struct {
	// Serializes scheduling with administrative cancellation.
	dispatchMu  sync.Mutex
	mu          sync.Mutex
	timers      map[pluginTimerKey]pluginTimer
	db          *store.Store
	loadErr     error
	initialized bool
}

// Load once when the core builds its HTTP handler. No disk reads on UI
// polls. Failed persistence never acknowledges a schedule or launches an alarm.
func (s *pluginTimerState) initialize(db *store.Store) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initialized {
		return s.loadErr
	}
	return s.loadLocked(db)
}

func (s *pluginTimerState) loadLocked(db *store.Store) error {
	s.initialized = true
	s.db, s.loadErr, s.timers = db, nil, nil
	if db == nil {
		return nil
	}
	rows, err := db.LoadCommunityTimers()
	if err != nil {
		s.loadErr = err
		return err
	}
	s.timers = make(map[pluginTimerKey]pluginTimer)
	for _, r := range rows {
		s.timers[pluginTimerKey{r.AppID, r.Profile, r.Slot}] = pluginTimer{Slot: r.Slot, DueAt: r.DueAt, Delivered: r.Delivered, Version: r.Version}
	}
	return nil
}
func (s *pluginTimerState) copyLocked() map[pluginTimerKey]pluginTimer {
	next := make(map[pluginTimerKey]pluginTimer, len(s.timers))
	for k, t := range s.timers {
		next[k] = t
	}
	return next
}
func (s *pluginTimerState) commitLocked(next map[pluginTimerKey]pluginTimer) error {
	if s.loadErr != nil {
		return s.loadErr
	}
	if s.db != nil {
		rows := make([]store.CommunityTimer, 0, len(next))
		for k, t := range next {
			rows = append(rows, store.CommunityTimer{AppID: k.AppID, Profile: k.Profile, Slot: k.Slot, Version: t.Version, DueAt: t.DueAt.UTC(), Delivered: t.Delivered})
		}
		sort.Slice(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			if a.AppID != b.AppID {
				return a.AppID < b.AppID
			}
			if a.Profile != b.Profile {
				return a.Profile < b.Profile
			}
			return a.Slot < b.Slot
		})
		if err := s.db.SaveCommunityTimers(rows); err != nil {
			return err
		}
	}
	s.timers = next
	return nil
}
func (s *pluginTimerState) set(key pluginTimerKey, version string, delay time.Duration, now time.Time) error {
	if key.Slot < 1 || key.Slot > 2 || delay < pluginTimerMinDelay || delay > pluginTimerMaxDelay || version == "" {
		return errors.New("invalid timer slot or delay")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	for k, t := range next {
		if now.Sub(t.DueAt) > pluginTimerMaxDelay {
			delete(next, k)
		}
	}
	if _, exists := next[key]; !exists && len(next) >= pluginTimerLimit {
		return errors.New("community timer limit reached")
	}
	next[key] = pluginTimer{Slot: key.Slot, DueAt: now.Add(delay), Version: version}
	return s.commitLocked(next)
}

// pending copies the timers that have not fired yet.
func (s *pluginTimerState) pending() map[pluginTimerKey]pluginTimer {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := s.copyLocked()
	for key, t := range result {
		if t.Delivered {
			delete(result, key)
		}
	}
	return result
}
func (s *pluginTimerState) list(id, profile, version string) []pluginTimer {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := []pluginTimer{}
	for key, t := range s.timers {
		if key.AppID == id && key.Profile == profile && t.Version == version {
			result = append(result, t)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Slot < result[j].Slot })
	return result
}
func (s *pluginTimerState) cancel(key pluginTimerKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	delete(next, key)
	return s.commitLocked(next)
}
func (s *pluginTimerState) clearApp(id string) error {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	for k := range next {
		if k.AppID == id {
			delete(next, k)
		}
	}
	if len(next) == len(s.timers) && s.loadErr == nil {
		return nil
	}
	return s.commitLocked(next)
}

// moveApp keeps the timers of an app whose new version may still use them.
func (s *pluginTimerState) moveApp(id, version string) error {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	changed := false
	for k, t := range next {
		if k.AppID == id && t.Version != version {
			t.Version = version
			next[k] = t
			changed = true
		}
	}
	if !changed && s.loadErr == nil {
		return nil
	}
	return s.commitLocked(next)
}
func (s *pluginTimerState) clearProfile(profile string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	for k := range next {
		if k.Profile == profile {
			delete(next, k)
		}
	}
	if len(next) == len(s.timers) && s.loadErr == nil {
		return nil
	}
	return s.commitLocked(next)
}
func timerReady(t pluginTimer, now time.Time) bool {
	return !t.Delivered && !now.Before(t.DueAt) && now.Sub(t.DueAt) <= pluginTimerLaunchGrace
}
func (s *pluginTimerState) anyDue(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.timers {
		if timerReady(t, now) {
			return true
		}
	}
	return false
}
func (s *pluginTimerState) hasDue(profile string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, t := range s.timers {
		if k.Profile == profile && timerReady(t, now) {
			return true
		}
	}
	return false
}
func (s *pluginTimerState) claim(profile string, now time.Time) (pluginTimerKey, pluginTimer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var chosen pluginTimerKey
	var timer pluginTimer
	found := false
	for k, t := range s.timers {
		if k.Profile != profile || !timerReady(t, now) {
			continue
		}
		if !found || t.DueAt.Before(timer.DueAt) || (t.DueAt.Equal(timer.DueAt) && (k.AppID < chosen.AppID || (k.AppID == chosen.AppID && k.Slot < chosen.Slot))) {
			chosen, timer, found = k, t, true
		}
	}
	if found {
		timer.Delivered = true
		next := s.copyLocked()
		next[chosen] = timer
		if err := s.commitLocked(next); err != nil {
			log.Print("community timer: delivery persistence failed")
			return pluginTimerKey{}, pluginTimer{}, false
		}
	}
	return chosen, timer, found
}
func timerPermission(manager *pluginapps.Manager, id string) bool {
	grants, err := manager.EffectivePermissions(id)
	if err != nil {
		return false
	}
	for _, p := range grants {
		if p == "timers" {
			return true
		}
	}
	return false
}
func (a *API) hasPluginTimerLaunch() bool {
	now := time.Now()
	if !a.pluginTimers.anyDue(now) {
		return false
	}
	return a.pluginTimers.hasDue(a.activeProgressProfile(), now)
}
func (a *API) handlePluginTimer(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id, method string, raw json.RawMessage) {
	a.profileSwitchMu.Lock()
	defer a.profileSwitchMu.Unlock()
	a.pluginTimers.dispatchMu.Lock()
	defer a.pluginTimers.dispatchMu.Unlock()
	if a.pluginTimers.loadErr != nil {
		problem(w, 503, errors.New("timer storage unavailable"))
		return
	}
	if !touchRequestIsLocal(r) || !pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session")) || !timerPermission(manager, id) {
		problem(w, 403, errors.New("timer requires an approved local touch session"))
		return
	}
	app, err := manager.Lookup(id)
	if err != nil || !app.Enabled || app.Runtime != "web" || !a.communityAppsEnabled() || a.parentalGameAllowed(id) != nil {
		problem(w, 403, errors.New("timer app not available"))
		return
	}
	profile := a.activeProgressProfile()
	var payload struct {
		Slot         int   `json:"slot"`
		DelaySeconds int64 `json:"delaySeconds"`
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&payload) != nil || d.Decode(new(any)) != io.EOF {
		problem(w, 400, errors.New("invalid timer request"))
		return
	}
	key := pluginTimerKey{AppID: id, Profile: profile, Slot: payload.Slot}
	switch method {
	case "timer.set":
		if payload.DelaySeconds < 5 || payload.DelaySeconds > int64(pluginTimerMaxDelay.Seconds()) {
			problem(w, 400, errors.New("timer delay must be between five seconds and thirty days"))
			return
		}
		if err := a.pluginTimers.set(key, app.Version, time.Duration(payload.DelaySeconds)*time.Second, time.Now()); err != nil {
			problem(w, 400, err)
			return
		}
	case "timer.cancel":
		if payload.Slot < 1 || payload.Slot > 2 || payload.DelaySeconds != 0 {
			problem(w, 400, errors.New("invalid timer slot"))
			return
		}
		if err := a.pluginTimers.cancel(key); err != nil {
			problem(w, 500, errors.New("could not persist timer cancellation"))
			return
		}
	case "timer.list":
		if payload.Slot != 0 || payload.DelaySeconds != 0 {
			problem(w, 400, errors.New("timer.list takes no arguments"))
			return
		}
	default:
		problem(w, 400, errors.New("unsupported timer method"))
		return
	}
	jsonResponse(w, 200, map[string]any{"timers": a.pluginTimers.list(id, profile, app.Version)})
}
func (a *API) claimPluginTimer(w http.ResponseWriter, r *http.Request) {
	_, remote := remoteAppScope(r.Context())
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if remote || !touchRequestIsLocal(r) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || err != nil || media != "application/json" {
		problem(w, 403, errors.New("local native UI required"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	a.profileSwitchMu.Lock()
	defer a.profileSwitchMu.Unlock()
	none := func() { jsonResponse(w, 200, map[string]any{}) }
	if a.StandbyActive() {
		none()
		return
	}
	key, timer, found := a.pluginTimers.claim(a.activeProgressProfile(), time.Now())
	if !found {
		none()
		return
	}
	// Re-check the installed version, grant, and all parental rules at
	// delivery. Disabled/revoked/updated apps never receive a pending launch.
	app, err := a.rfidLaunchableApp(key.AppID)
	if err != nil || app.Runtime != "web" || app.Version != timer.Version || !timerPermission(pluginAppManager(), key.AppID) {
		none()
		return
	}
	a.noteUIActivity()
	jsonResponse(w, 200, map[string]any{"slot": key.Slot, "app": map[string]any{"id": app.ID, "name": app.Name, "version": app.Version, "entry": app.Entry, "runtime": app.Runtime, "category": app.Settings.Category, "presentation": app.Settings, "display": app.Display, "icon": app.Icon, "cover": app.Cover}})
}
