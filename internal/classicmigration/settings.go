package classicmigration

import (
	"fmt"
	"mupibox/internal/store"
	"slices"
	"strconv"
	"strings"
)

func object(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }
func integer(v any) (int, bool) {
	switch x := v.(type) {
	case string:
		n, e := strconv.Atoi(strings.TrimSpace(x))
		return n, e == nil
	case float64:
		if x >= 0 && x <= 2147483647 && x == float64(int(x)) {
			return int(x), true
		}
	}
	return 0, false
}
func bounded(m map[string]any, k string, lo, hi int) (int, bool) {
	n, ok := integer(m[k])
	return n, ok && n >= lo && n <= hi
}
func enabled(m map[string]any, k string) bool { v, _ := m[k].(bool); return v }

// Apply only settings whose meaning is compatible. Do not copy tokens,
// password hashes, GPIO or battery charging configuration.
func (p Plan) applySettings(s *store.Store) error {
	settings, err := s.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "en", AdminLanguageAutoDetect: true,
		TTS:     store.TTSSettings{Language: "de"},
		Audio:   store.AudioSettings{Device: "alsa", StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100, UISize: "large"},
		Power:   store.PowerSettings{StandbyBluetoothOff: true}, Theme: "modern-dark",
	})
	if err != nil {
		return err
	}
	m := object(p.config, "mupibox")
	if n, ok := p.maxVolume(); ok {
		settings.Audio.MaxVolume = n
	}
	if n, ok := bounded(m, "startVolume", 0, 100); ok {
		settings.Audio.StartupVolume = min(n, settings.Audio.MaxVolume)
		settings.Audio.StartupVolumeRelative = false
	}
	settings.Audio.StartupVolume = min(settings.Audio.StartupVolume, settings.Audio.MaxVolume)
	if n, ok := bounded(m, "displayBrightness", 1, 100); ok {
		settings.Display.Brightness = n
	}
	if v := val(m, "ttsLanguage"); v != "" && len(v) == 2 {
		settings.TTS.Language = v
	}
	if p.resumeOff() {
		settings.Player.ResumePositions = "off"
	}
	timeout := object(p.config, "timeout")
	display, dok := bounded(timeout, "idleDisplayOff", 0, 1440)
	shutdown, sok := bounded(timeout, "idlePiShutdown", 0, 1440)
	if dok || sok {
		settings.Display.IdlePlaying = nil
		settings.Display.IdleStopped = nil
		settings.Display.IdleStepsConfigured = true
		if display > 0 {
			settings.Display.IdlePlaying = []store.IdleStep{{AfterSeconds: display * 60, Action: "off"}}
			if shutdown == 0 || display < shutdown {
				settings.Display.IdleStopped = append(settings.Display.IdleStopped, settings.Display.IdlePlaying...)
			}
		}
		if shutdown > 0 {
			after := shutdown * 60
			if len(settings.Display.IdleStopped) > 0 {
				after -= display * 60
			}
			settings.Display.IdleStopped = append(settings.Display.IdleStopped, store.IdleStep{AfterSeconds: after, Action: "shutdown"})
		}
	}
	p.applyLimitEnd(&settings.ParentalControl)
	if p.family != nil {
		// Each profile has its own rules; NG applies them only while the
		// parental controls of the box are on.
		profiles, err := p.profiles()
		if err != nil {
			return err
		}
		for _, profile := range profiles {
			if len(profile.ListeningLimits) > 0 || len(profile.QuietWindows) > 0 {
				settings.ParentalControl.Enabled = true
			}
		}
		return s.SaveBoxSettings(settings)
	}
	limits, _, err := dailyLimits(p.config)
	if err != nil {
		return err
	}
	if limits != nil {
		settings.ParentalControl.Enabled = true
		settings.ParentalControl.DailyLimitsEnabled = true
		settings.ParentalControl.DailyLimitsMinutes = limits
	}
	quiet, err := quietWindows(p.config)
	if err != nil {
		return err
	}
	if len(quiet) > 0 {
		settings.ParentalControl.Enabled = true
		settings.ParentalControl.QuietWindows = append(settings.ParentalControl.QuietWindows, quiet...)
	}
	return s.SaveBoxSettings(settings)
}

// migrated lists the users whose settings count.
func (p Plan) migrated() []userPlan {
	var users []userPlan
	for _, u := range p.users {
		if !u.stored {
			users = append(users, u)
		}
	}
	return users
}

// maxVolume protects hearing: NG has one maximum for all, so the lowest counts.
func (p Plan) maxVolume() (int, bool) {
	lowest := 0
	for _, u := range p.migrated() {
		if n, ok := bounded(object(u.rules, "mupibox"), "maxVolume", 1, 100); ok && (lowest == 0 || n < lowest) {
			lowest = n
		}
	}
	return lowest, lowest > 0
}

// resumeOff: NG has one switch for all, so nobody may lose their positions.
func (p Plan) resumeOff() bool {
	users := p.migrated()
	for _, u := range users {
		if n, ok := bounded(object(u.rules, "mupibox"), "resume", 0, 1000); !ok || n != 0 {
			return false
		}
	}
	return len(users) > 0
}

// dailyLimits returns the play time per weekday, nil if Classic has none. A
// missing weekday means 60 minutes there. 0 minutes block the day in Classic
// but mean "no limit" in NG, so such days (counted in blocked) get 1 minute.
func dailyLimits(config map[string]any) (limits map[string]int, blocked int, err error) {
	section := object(config, "playtimeLimit")
	if !enabled(section, "enabled") {
		return nil, 0, nil
	}
	minutes := object(section, "limitsMinutes")
	limits = map[string]int{}
	for day := range store.ValidParentalWeekdays {
		limits[day] = 60
		if minutes[day] == nil {
			continue
		}
		n, ok := bounded(minutes, day, 0, 1440)
		if !ok {
			return nil, 0, fmt.Errorf("invalid Classic play time limit for %s", day)
		}
		if n == 0 {
			blocked++
		}
		limits[day] = max(n, 1)
	}
	return limits, blocked, nil
}

// dayStart is the hour at which Classic starts counting anew, -1 without a limit.
func dayStart(config map[string]any) int {
	limit := object(config, "playtimeLimit")
	if !enabled(limit, "enabled") {
		return -1
	}
	n, ok := bounded(limit, "resetHour", 0, 23)
	if !ok {
		return 0
	}
	return n
}

// classicEnd reads what may finish at the end of a limit or before quiet
// times, with Classic's own defaults.
func classicEnd(section map[string]any) (mode string, minutes int) {
	mode, _ = section["graceMode"].(string)
	switch mode {
	case "stop":
		return "", 0
	case "album":
		mode = "queue"
	case "track":
	default:
		if n, ok := integer(section["maxOverrunMinutes"]); ok && n == 0 {
			return "", 0
		}
		mode = "track"
	}
	minutes, ok := bounded(section, "graceMaxMinutes", 1, 180)
	if !ok {
		minutes = 15
	}
	return mode, minutes
}

// applyLimitEnd takes over how a limit ends. NG has one rule for the whole
// box: the strictest of all users, so nobody gets more time than before.
func (p Plan) applyLimitEnd(control *store.ParentalControlSettings) {
	strict := map[string]int{"": 0, "track": 1, "queue": 2}
	for _, rule := range []struct {
		section string
		mode    *string
		minutes *int
	}{{"playtimeLimit", &control.LimitEnd, &control.LimitEndMaxMinutes}, {"quietHours", &control.QuietEnd, &control.QuietEndMaxMinutes}} {
		found := false
		for _, u := range p.migrated() {
			section := object(u.rules, rule.section)
			if !enabled(section, "enabled") {
				continue
			}
			mode, minutes := classicEnd(section)
			if !found {
				*rule.mode, *rule.minutes, found = mode, minutes, true
				continue
			}
			if strict[mode] < strict[*rule.mode] {
				*rule.mode = mode
			}
			*rule.minutes = min(*rule.minutes, minutes)
		}
	}
	hour := -1
	for _, u := range p.migrated() {
		n := dayStart(u.rules)
		if n < 0 {
			continue
		}
		if hour >= 0 && n != hour {
			return
		}
		hour = n
	}
	control.DayStartHour = max(hour, 0)
}

// quietWindows keeps the windows but uses NG's enforcement. An enabled
// schedule that is not understood is refused, never dropped.
func quietWindows(config map[string]any) ([]store.ParentalQuietWindow, error) {
	quiet := object(config, "quietHours")
	if !enabled(quiet, "enabled") {
		return nil, nil
	}
	schedule := object(quiet, "schedule")
	if schedule == nil {
		return nil, fmt.Errorf("Classic quiet-hours schedule missing")
	}
	var windows []store.ParentalQuietWindow
	index := map[string]int{}
	for _, day := range []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"} {
		if _, present := schedule[day]; !present {
			continue
		}
		list, ok := schedule[day].([]any)
		if !ok {
			return nil, fmt.Errorf("invalid Classic quiet-hours schedule for %s", day)
		}
		for _, raw := range list {
			window, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid Classic quiet-hours window")
			}
			start, end := val(window, "from"), val(window, "to")
			if start == "" || end == "" || start == end {
				return nil, fmt.Errorf("invalid Classic quiet-hours window")
			}
			name := strings.Join(strings.Fields(val(window, "label")), " ")
			if runes := []rune(name); len(runes) > 40 {
				name = strings.TrimSpace(string(runes[:40]))
			}
			name = first(name, "Classic")
			// The same window on several days counts once (a profile holds 14).
			key := start + " " + end + " " + name
			if i, ok := index[key]; ok {
				if !slices.Contains(windows[i].Weekdays, day) {
					windows[i].Weekdays = append(windows[i].Weekdays, day)
				}
				continue
			}
			index[key] = len(windows)
			windows = append(windows, store.ParentalQuietWindow{Name: name, Enabled: true, Weekdays: []string{day}, Start: start, End: end})
		}
	}
	return windows, nil
}

// ValidateOfflineSettings checks conversion before the installer changes the OS.
func (p Plan) ValidateOfflineSettings(database string) error {
	s, err := store.Open(database)
	if err != nil {
		return err
	}
	defer s.Close()
	return p.applySettings(s)
}
