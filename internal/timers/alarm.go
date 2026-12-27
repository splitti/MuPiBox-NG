package timers

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// AlarmRingLimit ends an alarm nobody reacts to.
	AlarmRingLimit = 10 * time.Minute
	// AlarmSnooze is the pause after "snooze".
	AlarmSnooze = 5 * time.Minute
	// alarmCatchUp bounds how late an alarm still rings after the box was busy,
	// restarting or the clock was set. Matches the power-off timer.
	alarmCatchUp = 5 * time.Minute
	// AlarmLimit is the number of alarms a box keeps.
	AlarmLimit = 10
)

var weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} // index = time.Weekday

var (
	alarmID    = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	soundName  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)
	alarmClock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// Alarm rings at a local time of day. Without days it rings once.
type Alarm struct {
	ID      string   `json:"id"`
	Label   string   `json:"label,omitempty"`
	Time    string   `json:"time"` // HH:MM, local time of the box
	Days    []string `json:"days,omitempty"`
	Enabled bool     `json:"enabled"`
	// Sound is a system sound assigned to alarms, empty for the built-in one.
	Sound string `json:"sound,omitempty"`
	// Folder is a local library folder whose titles wake instead of a sound.
	Folder string `json:"folder,omitempty"`
	// ArmedAt is set when the alarm is switched on or changed: times before it
	// never ring.
	ArmedAt time.Time `json:"armed_at"`
}

// ValidateAlarms checks a complete list as entered by parents.
func ValidateAlarms(list []Alarm) error {
	if len(list) > AlarmLimit {
		return errors.New("too many alarms")
	}
	seen := map[string]bool{}
	for _, a := range list {
		if !alarmID.MatchString(a.ID) || seen[a.ID] {
			return errors.New("alarm id is invalid or used twice")
		}
		seen[a.ID] = true
		if !alarmClock.MatchString(a.Time) {
			return errors.New("alarm time must be HH:MM")
		}
		if !utf8.ValidString(a.Label) || utf8.RuneCountInString(a.Label) > 40 || strings.ContainsAny(a.Label, "\r\n") {
			return errors.New("alarm label is too long")
		}
		if a.Sound != "" && !soundName.MatchString(a.Sound) {
			return errors.New("alarm sound is invalid")
		}
		if len(a.Folder) > 300 || !utf8.ValidString(a.Folder) || strings.ContainsAny(a.Folder, "\r\n\x00") {
			return errors.New("alarm folder is invalid")
		}
		days := map[string]bool{}
		for _, day := range a.Days {
			if !slices.Contains(weekdays, day) || days[day] {
				return errors.New("alarm days are invalid")
			}
			days[day] = true
		}
	}
	return nil
}

// occurrence is the alarm's moment on the calendar day of day. A time skipped
// by the change to summer time still yields one moment on that day.
func (a Alarm) occurrence(day time.Time) (at time.Time, ok bool) {
	clock, err := time.Parse("15:04", a.Time)
	if err != nil {
		return time.Time{}, false
	}
	at = time.Date(day.Year(), day.Month(), day.Day(), clock.Hour(), clock.Minute(), 0, 0, day.Location())
	return at, len(a.Days) == 0 || slices.Contains(a.Days, weekdays[at.Weekday()])
}

// key names one occurrence by calendar day and time of day, so that neither the
// repeated hour in autumn nor a changed time zone rings it twice.
func (a Alarm) key(at time.Time) string { return at.Format("2006-01-02 ") + a.Time }

// Next is the first moment after now at which the alarm rings.
func (a Alarm) Next(now time.Time) (time.Time, bool) {
	if !a.Enabled {
		return time.Time{}, false
	}
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	for offset := 0; offset <= 7; offset++ {
		if at, ok := a.occurrence(noon.AddDate(0, 0, offset)); ok && at.After(now) && at.After(a.ArmedAt) {
			return at, true
		}
	}
	return time.Time{}, false
}

// due returns the key of the occurrence that has to ring now.
func (a Alarm) due(now time.Time) (string, bool) {
	if !a.Enabled {
		return "", false
	}
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	for _, day := range []time.Time{noon, noon.AddDate(0, 0, -1)} {
		at, ok := a.occurrence(day)
		if ok && !at.After(now) && now.Sub(at) < alarmCatchUp && !at.Before(a.ArmedAt) {
			return a.key(at), true
		}
	}
	return "", false
}

// AlarmState is what has to survive a restart of the backend.
type AlarmState struct {
	// Fired holds the last occurrence of every alarm.
	Fired        map[string]string `json:"fired,omitempty"`
	Ringing      string            `json:"ringing,omitempty"` // alarm id
	RingingSince time.Time         `json:"ringing_since,omitzero"`
	Snoozed      string            `json:"snoozed,omitempty"` // alarm id
	SnoozeUntil  time.Time         `json:"snooze_until,omitzero"`
}

// Snooze pauses the ringing alarm.
func (s AlarmState) Snooze(now time.Time) AlarmState {
	if s.Ringing != "" {
		s.Snoozed, s.SnoozeUntil = s.Ringing, now.Add(AlarmSnooze)
		s.Ringing, s.RingingSince = "", time.Time{}
	}
	return s
}

// Stop ends the ringing or snoozed alarm.
func (s AlarmState) Stop() AlarmState {
	s.Ringing, s.RingingSince, s.Snoozed, s.SnoozeUntil = "", time.Time{}, "", time.Time{}
	return s
}

// Step advances the alarms to now. It returns the new state and the alarms,
// changed only where a one-time alarm has been used up. The caller stores both
// before it makes a sound and only calls Step while the clock can be trusted.
func Step(list []Alarm, s AlarmState, now time.Time) ([]Alarm, AlarmState) {
	list = slices.Clone(list)
	fired := maps.Clone(s.Fired)
	if fired == nil {
		fired = map[string]string{}
	}
	s.Fired = fired
	exists := func(id string) bool {
		return slices.ContainsFunc(list, func(a Alarm) bool { return a.ID == id })
	}
	for id := range fired {
		if !exists(id) {
			delete(fired, id)
		}
	}

	if s.Ringing != "" {
		if s.RingingSince.After(now) {
			s.RingingSince = now // the clock was set back
		}
		if !exists(s.Ringing) || now.Sub(s.RingingSince) >= AlarmRingLimit {
			s.Ringing, s.RingingSince = "", time.Time{}
		}
	}
	if s.Snoozed != "" {
		switch {
		case !exists(s.Snoozed) || now.Sub(s.SnoozeUntil) >= AlarmRingLimit:
			s.Snoozed, s.SnoozeUntil = "", time.Time{}
		case s.SnoozeUntil.Sub(now) > AlarmSnooze:
			s.SnoozeUntil = now.Add(AlarmSnooze) // the clock was set back
		case !s.SnoozeUntil.After(now) && s.Ringing == "":
			s.Ringing, s.RingingSince = s.Snoozed, now
			s.Snoozed, s.SnoozeUntil = "", time.Time{}
		}
	}

	for i, a := range list {
		key, ok := a.due(now)
		if !ok || fired[a.ID] == key {
			continue
		}
		fired[a.ID] = key
		if len(a.Days) == 0 {
			list[i].Enabled = false
		}
		// One sound at a time; a second alarm in the same minute is covered
		// by the one already ringing.
		if s.Ringing == "" {
			s.Ringing, s.RingingSince = a.ID, now
			s.Snoozed, s.SnoozeUntil = "", time.Time{}
		}
	}
	return list, s
}
