package wled

import "errors"

// Events the box reacts to (F27). Volume and title changes are left out.
const (
	EventStart    = "start"
	EventShutdown = "shutdown"
	EventPlay     = "play"
	EventStop     = "stop"
	EventStandby  = "standby"
	EventQuiet    = "quiet"
	EventTimer    = "timer"
)

var Events = []string{EventStart, EventShutdown, EventPlay, EventStop, EventStandby, EventQuiet, EventTimer}

// Action is what one device does on one event.
type Action struct {
	Type       string `json:"type"` // "preset", "off" or "on"
	Preset     int    `json:"preset,omitempty"`
	Brightness int    `json:"brightness,omitempty"`
}

func (a Action) Command() (Command, error) {
	on, off := true, false
	c := Command{Brightness: a.Brightness}
	switch a.Type {
	case "preset":
		if a.Preset < 1 {
			return c, errors.New("preset missing")
		}
		c.On, c.Preset = &on, a.Preset
	case "off":
		c.On, c.Brightness = &off, 0
	case "on":
		c.On = &on
	default:
		return c, errors.New("unknown action")
	}
	return c, c.Validate()
}

// Situation is what the box is doing, as far as the lights care.
type Situation struct {
	Playing, Standby, Quiet, TimerEnded bool
}

// Next returns the one event to act on for a change, or "". Standby wins over
// quiet hours, quiet hours over playback; lights do not follow playback while
// either lasts.
func Next(before, now Situation) string {
	switch {
	case now.Standby:
		if !before.Standby {
			return EventStandby
		}
	case now.TimerEnded:
		// What stops because of the timer must not replace its action.
		if !before.TimerEnded {
			return EventTimer
		}
		if now.Playing && !before.Playing {
			return EventPlay
		}
	case now.Quiet:
		if !before.Quiet || before.Standby {
			return EventQuiet
		}
	case before.Standby || before.Quiet || now.Playing != before.Playing:
		if now.Playing {
			return EventPlay
		}
		return EventStop
	}
	return ""
}
