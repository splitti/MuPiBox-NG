// Package timers is the common view of everything on the box that runs towards
// a point in time: parental rules, media time, the two timers that end playback
// or switch the box off, and timers of community apps. Each of them keeps its
// own logic and storage; this package only describes and orders them.
package timers

import (
	"cmp"
	"slices"
)

// Kind names what a timer does when it ends.
type Kind string

const (
	ParentalLock Kind = "parental_lock" // locked now, ends with the release
	QuietTime    Kind = "quiet_time"    // the next lock by schedule or quiet time
	MediaTime    Kind = "media_time"    // listening time left today, counts only while playing
	PowerOff     Kind = "poweroff"
	Sleep        Kind = "sleep"
	App          Kind = "app"
	// Alarm stands outside the precedence; Reason is ringing, snoozed or
	// scheduled.
	AlarmClock Kind = "alarm"
)

// rank is the precedence when timers conflict: parental lock and quiet time,
// media time, power-off timer, sleep timer, app timers.
var rank = map[Kind]int{ParentalLock: 0, QuietTime: 0, MediaTime: 1, PowerOff: 2, Sleep: 3, App: 4, AlarmClock: 5}

// Timer is one entry of the common view.
type Timer struct {
	Kind Kind `json:"kind"`
	// RemainingSeconds is zero for a lock that only parents can lift.
	RemainingSeconds int64  `json:"remaining_seconds"`
	EndsAt           string `json:"ends_at,omitempty"`
	// Action is what a sleep timer does besides stopping: stop, standby or poweroff.
	Action string `json:"action,omitempty"`
	// Reason tells why the box is or will be locked.
	Reason string `json:"reason,omitempty"`
	AppID  string `json:"app_id,omitempty"`
	Slot   int    `json:"slot,omitempty"`
	// Cancellable: the box offers a way to cancel it early.
	Cancellable bool `json:"cancellable"`
	PINRequired bool `json:"pin_required"`
}

// Order sorts by precedence, within the same precedence by the time left.
func Order(list []Timer) {
	slices.SortStableFunc(list, func(a, b Timer) int {
		return cmp.Or(
			cmp.Compare(rank[a.Kind], rank[b.Kind]),
			cmp.Compare(a.RemainingSeconds, b.RemainingSeconds),
			cmp.Compare(a.AppID, b.AppID),
			cmp.Compare(a.Slot, b.Slot),
		)
	})
}
