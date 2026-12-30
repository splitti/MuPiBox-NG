package store

import (
	"strconv"
	"strings"
	"time"
)

var displayWeekdayKeys = [...]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func displayMinutes(value string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 2 {
		return 0, false
	}
	hour, errHour := strconv.Atoi(parts[0])
	minute, errMinute := strconv.Atoi(parts[1])
	if errHour != nil || errMinute != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, false
	}
	return hour*60 + minute, true
}

func displayWindowHasDay(window DisplayNightWindow, day string) bool {
	for _, candidate := range window.Weekdays {
		if candidate == day {
			return true
		}
	}
	return false
}

// DisplayNightActiveAt evaluates the configured wall-clock schedule in the
// timezone carried by now. For a window crossing midnight, the after-midnight
// portion belongs to the weekday on which the window started.
func DisplayNightActiveAt(settings DisplaySettings, now time.Time) bool {
	_, night := displayNightSince(settings, now)
	return night
}

// displayNightSince also reports for how many minutes the night has been
// running; of overlapping windows the longest one counts.
func displayNightSince(settings DisplaySettings, now time.Time) (since int, night bool) {
	if !settings.NightEnabled {
		return 0, false
	}
	currentMinute := now.Hour()*60 + now.Minute()
	currentDay := displayWeekdayKeys[int(now.Weekday())]
	previousDay := displayWeekdayKeys[(int(now.Weekday())+6)%7]
	for _, window := range settings.NightWindows {
		if !window.Enabled {
			continue
		}
		start, okStart := displayMinutes(window.Start)
		end, okEnd := displayMinutes(window.End)
		if window.Sun && settings.NightPlace != nil {
			if sunrise, sunset, ok := SunMinutes(*settings.NightPlace, now); ok {
				start, end, okStart, okEnd = sunset, sunrise, true, true
			}
		}
		if !okStart || !okEnd || start == end {
			continue
		}
		active := false
		if start < end {
			active = displayWindowHasDay(window, currentDay) && currentMinute >= start && currentMinute < end
		} else {
			active = currentMinute >= start && displayWindowHasDay(window, currentDay) ||
				currentMinute < end && displayWindowHasDay(window, previousDay)
		}
		if active {
			since, night = max(since, (currentMinute-start+24*60)%(24*60)), true
		}
	}
	return since, night
}

func EffectiveDisplayBrightnessAt(settings DisplaySettings, now time.Time) (brightness int, night bool) {
	since, night := displayNightSince(settings, now)
	if night {
		if fade := settings.NightFadeMinutes; since < fade {
			return settings.Brightness + (settings.NightBrightness-settings.Brightness)*since/fade, true
		}
		return settings.NightBrightness, true
	}
	return settings.Brightness, false
}

func EffectiveIlluminationBrightnessAt(display DisplaySettings, illumination IlluminationSettings, displayIdle bool, now time.Time) int {
	if displayIdle && illumination.FollowDisplayIdle {
		return illumination.IdleBrightness
	}
	if illumination.FollowNight && DisplayNightActiveAt(display, now) {
		return illumination.IdleBrightness
	}
	return illumination.ActiveBrightness
}
