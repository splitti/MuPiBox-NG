package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/systemtime"
	"mupibox/internal/timers"
)

const (
	alarmTick = 2 * time.Second
	// alarmZoneRefresh: the process keeps the time zone it started with, so
	// the configured one is read again while alarms exist.
	alarmZoneRefresh = 30 * time.Second
	ntpSyncedMarker  = "/run/systemd/timesync/synchronized"
	rtcEpochPath     = "/sys/class/rtc/rtc0/since_epoch"
)

// alarmEarliestYear: a clock showing less has not been set since it lost power.
const alarmEarliestYear = 2026

type alarmRuntime struct {
	touch  bool
	mu     sync.Mutex
	loaded bool
	list   []timers.Alarm
	state  timers.AlarmState

	zone    *time.Location
	zoneAt  time.Time
	trusted bool // latched: a clock set once stays set until the box restarts

	// Set by tests; nil uses the box.
	location    func() *time.Location
	clockSynced func() bool
}

// clockWasSet: the kernel or the time service has synchronized, or a hardware
// clock kept the time while the box was off.
func clockWasSet() bool {
	if kernelClockSynced() {
		return true
	}
	if _, err := os.Stat(ntpSyncedMarker); err == nil {
		return true
	}
	raw, err := os.ReadFile(rtcEpochPath)
	if err != nil {
		return false
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	return err == nil && time.Unix(seconds, 0).UTC().Year() >= alarmEarliestYear
}

func (a *API) alarmClockTrustedLocked(now time.Time) bool {
	r := &a.alarms
	if !r.trusted {
		synced := r.clockSynced
		if synced == nil {
			synced = clockWasSet
		}
		if now.Year() >= alarmEarliestYear {
			// A clock set earlier in this boot stays set, also for a
			// restarted backend: the time service may have ended since.
			boot, err := a.currentHABootID()
			known := ""
			if err == nil && a.Store != nil {
				known, _ = a.Store.LoadClockSetBoot()
			}
			switch {
			case boot != "" && known == boot:
				r.trusted = true
			case synced():
				r.trusted = true
				if boot != "" && a.Store != nil {
					if err := a.Store.SaveClockSetBoot(boot); err != nil {
						log.Printf("alarm: cannot remember the set clock: %v", err)
					}
				}
			}
		}
	}
	return r.trusted
}

func (a *API) alarmZoneLocked(now time.Time) *time.Location {
	r := &a.alarms
	if r.location != nil {
		return r.location()
	}
	if r.zone == nil || now.Sub(r.zoneAt) >= alarmZoneRefresh || now.Before(r.zoneAt) {
		r.zoneAt = now
		if name, err := systemtime.Current(); err == nil {
			if zone, err := time.LoadLocation(name); err == nil {
				r.zone = zone
			}
		}
		if r.zone == nil {
			r.zone = time.Local
		}
	}
	return r.zone
}

func (a *API) loadAlarmsLocked() error {
	r := &a.alarms
	if r.loaded {
		return nil
	}
	if a.Store == nil {
		return errors.New("alarm storage unavailable")
	}
	list, err := a.Store.LoadAlarms()
	if err != nil {
		return err
	}
	state, err := a.Store.LoadAlarmState()
	if err != nil {
		log.Printf("alarm: state lost: %v", err)
		state = timers.AlarmState{}
	}
	touch, err := a.Store.LoadAlarmTouch()
	if err != nil {
		touch = false
	}
	r.list, r.state, r.touch, r.loaded = list, state, touch, true
	return nil
}

// commitAlarmsLocked stores what changed. A box that cannot write still wakes:
// the state in memory keeps an alarm from ringing twice.
func (a *API) commitAlarmsLocked(list []timers.Alarm, state timers.AlarmState) {
	r := &a.alarms
	if !reflect.DeepEqual(state, r.state) {
		if err := a.Store.SaveAlarmState(state); err != nil {
			log.Printf("alarm: cannot save the state: %v", err)
		}
	}
	if !reflect.DeepEqual(list, r.list) {
		if err := a.Store.SaveAlarms(list); err != nil {
			log.Printf("alarm: cannot save the alarms: %v", err)
		}
	}
	r.list, r.state = list, state
}

// stepAlarms advances the alarms to now and returns the id of the one that
// has to sound, empty for none.
func (a *API) stepAlarms(now time.Time) string {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := a.loadAlarmsLocked(); err != nil {
		return ""
	}
	// Looked at without alarms too: the box may lose the time service before
	// the first one is entered.
	trusted := a.alarmClockTrustedLocked(now)
	if len(r.list) == 0 && r.state.Ringing == "" && r.state.Snoozed == "" {
		a.soundAlarm("", "", "")
		return ""
	}
	if !trusted {
		return ""
	}
	before := r.state.Ringing
	list, state := timers.Step(r.list, r.state, now.In(a.alarmZoneLocked(now)))
	a.commitAlarmsLocked(list, state)
	if state.Ringing != before && state.Ringing != "" {
		log.Printf("alarm: %q rings", state.Ringing)
	}
	// Under the alarm lock, so that a concurrent stop is not undone.
	soundID, folder := "", ""
	for _, alarm := range list {
		if alarm.ID == state.Ringing {
			soundID, folder = alarm.Sound, alarm.Folder
		}
	}
	a.soundAlarm(state.Ringing, soundID, folder)
	return state.Ringing
}

// StartAlarmMonitor runs the alarms until ctx ends.
func (a *API) StartAlarmMonitor(ctx context.Context) {
	if a == nil || a.Store == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(alarmTick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				a.soundAlarm("", "", "")
				return
			case now := <-ticker.C:
				a.stepAlarms(now)
			}
		}
	}()
}

// alarmRinging reports whether an alarm sounds right now.
func (a *API) alarmRinging() bool {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loaded && r.state.Ringing != ""
}

// alarmHoldAhead: an alarm due within this time keeps the box from switching
// itself off. Longer would leave it on over a whole weekend.
const alarmHoldAhead = 24 * time.Hour

// alarmHoldsPower reports whether switching off now would lose an alarm. It
// covers only what the box does on its own (idle, sleep timer). Whoever
// switches it off deliberately still can, and so can a critical battery.
func (a *API) alarmHoldsPower(now time.Time) bool { return a.alarmWithin(now, alarmHoldAhead) }

// alarmWithin: an alarm rings now or in the given time.
func (a *API) alarmWithin(now time.Time, ahead time.Duration) bool {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.loadAlarmsLocked() != nil {
		return false
	}
	if r.state.Ringing != "" {
		return true
	}
	if len(r.list) == 0 && r.state.Snoozed == "" || !a.alarmClockTrustedLocked(now) {
		return false // without a set clock nothing would ring anyway
	}
	_, at, ok := a.nextAlarmLocked(now)
	return ok && at.Sub(now) <= ahead
}

type uiAlarm struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	Time  string `json:"time"`
}

// ringingAlarm is what the display shows, nil while nothing rings.
func (a *API) ringingAlarm() *uiAlarm {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return nil
	}
	for _, alarm := range r.list {
		if alarm.ID == r.state.Ringing {
			return &uiAlarm{ID: alarm.ID, Label: alarm.Label, Time: alarm.Time}
		}
	}
	return nil
}

type alarmNext struct {
	ID string `json:"id"`
	At string `json:"at"`
}

// alarmTimer is the alarm's entry in the common timer view.
func (a *API) alarmTimer(now time.Time) (timers.Timer, bool) {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.loadAlarmsLocked() != nil {
		return timers.Timer{}, false
	}
	if r.state.Ringing != "" {
		return timers.Timer{Kind: timers.AlarmClock, Reason: "ringing", Cancellable: true}, true
	}
	if len(r.list) == 0 && r.state.Snoozed == "" || !a.alarmClockTrustedLocked(now) {
		return timers.Timer{}, false
	}
	_, at, ok := a.nextAlarmLocked(now)
	if !ok {
		return timers.Timer{}, false
	}
	reason := "scheduled"
	if r.state.Snoozed != "" && at.Equal(r.state.SnoozeUntil) {
		reason = "snoozed"
	}
	return timers.Timer{Kind: timers.AlarmClock, Reason: reason, Cancellable: reason == "snoozed", RemainingSeconds: secondsUntil(at, now), EndsAt: at.UTC().Format(time.RFC3339)}, true
}

type alarmView struct {
	Alarms      []timers.Alarm `json:"alarms"`
	Ringing     string         `json:"ringing,omitempty"`
	Snoozed     string         `json:"snoozed,omitempty"`
	SnoozeUntil string         `json:"snooze_until,omitempty"`
	Next        *alarmNext     `json:"next,omitempty"`
	// ClockTrusted false: nothing rings until the time has been set.
	ClockTrusted bool `json:"clock_trusted"`
	// Touch: alarms may be set on the display with the sleep timer PIN.
	Touch bool `json:"touch"`
}

// nextAlarmLocked is the next moment any alarm rings, a snooze included.
func (a *API) nextAlarmLocked(now time.Time) (string, time.Time, bool) {
	r := &a.alarms
	local := now.In(a.alarmZoneLocked(now))
	id, at := r.state.Snoozed, r.state.SnoozeUntil
	for _, alarm := range r.list {
		if next, ok := alarm.Next(local); ok && (id == "" || next.Before(at)) {
			id, at = alarm.ID, next
		}
	}
	return id, at, id != ""
}

func (a *API) alarmViewAt(now time.Time) (alarmView, error) {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := a.loadAlarmsLocked(); err != nil {
		return alarmView{}, err
	}
	view := alarmView{Touch: r.touch, Alarms: slices.Clone(r.list), Ringing: r.state.Ringing, Snoozed: r.state.Snoozed, ClockTrusted: a.alarmClockTrustedLocked(now)}
	if view.Snoozed != "" {
		view.SnoozeUntil = r.state.SnoozeUntil.UTC().Format(time.RFC3339)
	}
	if id, at, ok := a.nextAlarmLocked(now); ok {
		view.Next = &alarmNext{ID: id, At: at.UTC().Format(time.RFC3339)}
	}
	return view, nil
}

// replaceAlarms stores the list parents entered. A new or changed alarm is
// armed now, so that it does not ring for a time already past.
func (a *API) replaceAlarms(list []timers.Alarm, now time.Time) error {
	if err := timers.ValidateAlarms(list); err != nil {
		return err
	}
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := a.loadAlarmsLocked(); err != nil {
		return err
	}
	for i := range list {
		list[i].ArmedAt = now
		for _, old := range r.list {
			if old.ID == list[i].ID && old.Enabled == list[i].Enabled && old.Time == list[i].Time && slices.Equal(old.Days, list[i].Days) {
				list[i].ArmedAt = old.ArmedAt
			}
		}
	}
	if err := a.Store.SaveAlarms(list); err != nil {
		return err
	}
	r.list = list
	return nil
}

func (a *API) sleepPINHash() string {
	if a.Store == nil {
		return ""
	}
	c, err := a.Store.LoadTouchSleepConfig()
	if err != nil {
		return ""
	}
	return c.PINHash
}

func (a *API) setAlarmTouch(allowed bool) error {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := a.Store.SaveAlarmTouch(allowed); err != nil {
		return err
	}
	r.touch = allowed
	return nil
}

// alarmTouchAllowed: parents allowed it and there is a PIN to ask for.
func (a *API) alarmTouchAllowed(pinHash string) bool {
	r := &a.alarms
	r.mu.Lock()
	defer r.mu.Unlock()
	return pinHash != "" && a.loadAlarmsLocked() == nil && r.touch
}

// registerTouchAlarmRoutes serve only the box's own display.
func (a *API) registerTouchAlarmRoutes(mux *http.ServeMux, answer func(http.ResponseWriter)) {
	mux.HandleFunc("GET /api/alarms", func(w http.ResponseWriter, r *http.Request) {
		if !trustedTouchSleepRequest(r) || !a.alarmTouchAllowed(a.sleepPINHash()) {
			haV1Error(w, http.StatusForbidden, "forbidden", "Alarms are not set on this display")
			return
		}
		answer(w)
	})
	mux.HandleFunc("PUT /api/alarms", func(w http.ResponseWriter, r *http.Request) {
		hash := a.sleepPINHash()
		if !trustedTouchSleepRequest(r) || !a.alarmTouchAllowed(hash) {
			haV1Error(w, http.StatusForbidden, "forbidden", "Alarms are not set on this display")
			return
		}
		var in struct {
			Alarms []timers.Alarm `json:"alarms"`
			PIN    string         `json:"pin"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		if in.Alarms == nil || len(in.PIN) > 4 {
			haV1Error(w, http.StatusBadRequest, "invalid_value", "Invalid request")
			return
		}
		a.touchSleepMu.Lock()
		defer a.touchSleepMu.Unlock()
		if !a.checkTouchPIN(w, hash, in.PIN, time.Now()) {
			return
		}
		if err := a.replaceAlarms(in.Alarms, time.Now()); err != nil {
			haV1Error(w, http.StatusBadRequest, "invalid_value", err.Error())
			return
		}
		answer(w)
	})
}

func (a *API) registerAlarmRoutes(mux *http.ServeMux) {
	answer := func(w http.ResponseWriter) {
		view, err := a.alarmViewAt(time.Now())
		if err != nil {
			problem(w, http.StatusServiceUnavailable, errors.New("alarms unavailable"))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, view)
	}
	mux.HandleFunc("GET /api/admin/alarms", func(w http.ResponseWriter, r *http.Request) {
		if !a.parentActionAuthorized(r) {
			problem(w, http.StatusForbidden, errors.New("parent scope required"))
			return
		}
		answer(w)
	})
	mux.HandleFunc("PUT /api/admin/alarms", func(w http.ResponseWriter, r *http.Request) {
		if !a.parentActionAuthorized(r) {
			problem(w, http.StatusForbidden, errors.New("parent scope required"))
			return
		}
		var in struct {
			Alarms []timers.Alarm `json:"alarms"`
			Touch  *bool          `json:"touch"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		if in.Alarms == nil {
			problem(w, http.StatusBadRequest, errors.New("alarms required"))
			return
		}
		if in.Touch != nil && *in.Touch && a.sleepPINHash() == "" {
			problem(w, http.StatusConflict, errors.New("set a sleep timer PIN first"))
			return
		}
		if err := a.replaceAlarms(in.Alarms, time.Now()); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if in.Touch != nil {
			if err := a.setAlarmTouch(*in.Touch); err != nil {
				problem(w, http.StatusInternalServerError, errors.New("cannot save"))
				return
			}
		}
		answer(w)
	})
	a.registerTouchAlarmRoutes(mux, answer)
}
