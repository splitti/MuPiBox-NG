package store

import (
	"strings"
	"testing"
)

func TestRotaryPushSwitchValidation(t *testing.T) {
	makeSettings := func() BoxSettings {
		s := defaultBoxSettingsForTest()
		s.Rotary = RotarySettings{
			Enabled: true, ClockPin: 5, DataPin: 6, PullMode: "up", DebounceMS: 2,
			PressPin: 22, PressAction: "play_pause", PressPullMode: "up", PressDebounceMS: 50,
		}
		return s
	}
	for _, action := range []string{"play_pause", "next", "forward", "standby", "poweroff"} {
		s := makeSettings()
		s.Rotary.PressAction = action
		if err := ValidateBoxSettings(s); err != nil {
			t.Errorf("valid action %s: %v", action, err)
		}
	}
	for _, tc := range []struct {
		name    string
		modify  func(*BoxSettings)
		errText string
	}{
		{"pin collision", func(s *BoxSettings) { s.Rotary.PressPin = 5 }, "both"},
		{"hardware collision", func(s *BoxSettings) {
			s.Buttons = ButtonSettings{Enabled: true, PlayPause: GPIOButtonPin{Pin: 22, PullMode: "up", DebounceMS: 50}}
		}, "both"},
		{"invalid action", func(s *BoxSettings) { s.Rotary.PressAction = "execute-shell" }, "not supported"},
		{"missing action", func(s *BoxSettings) { s.Rotary.PressAction = "none" }, "required"},
		{"invalid pin", func(s *BoxSettings) { s.Rotary.PressPin = 54 }, "1..53"},
		{"invalid pull", func(s *BoxSettings) { s.Rotary.PressPullMode = "upside-down" }, "pull_mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := makeSettings()
			tc.modify(&s)
			err := ValidateBoxSettings(s)
			if err == nil || !strings.Contains(err.Error(), tc.errText) {
				t.Fatalf("expected %s: got %v", tc.errText, err)
			}
		})
	}
	s := makeSettings()
	s.Rotary.PressPin = 0
	s.Rotary.PressAction = "none"
	if err := ValidateBoxSettings(s); err != nil {
		t.Fatalf("existing rotary without SW must work: %v", err)
	}
}
