package store

import (
	"encoding/json"
	"sync"
	"testing"
)

func TestSetGameLimitWeekdayPreservesOtherSettings(t *testing.T) {
	s, err := Open(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := defaultBoxSettingsForTest()
	cfg.ParentalControl.GameLimitsEnabled = true
	cfg.ParentalControl.GameLimitsMinutes = map[string]int{"mon": 30, "tue": 45}
	if err := s.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	doc := rawSetting(t, s, "box.settings")
	doc["future_feature"] = "untouched"
	doc["parental_control"].(map[string]any)["future_policy"] = true
	raw, _ := json.Marshal(doc)
	if _, err := s.db.Exec(`UPDATE settings SET value=? WHERE key='box.settings'`, string(raw)); err != nil {
		t.Fatal(err)
	}
	s.invalidateBoxSettingsCache()
	_, _, _ = s.LoadBoxSettings()
	var wg sync.WaitGroup
	for day, minutes := range map[string]int{"mon": 0, "sat": 90, "sun": 120} {
		wg.Add(1)
		go func(day string, minutes int) {
			defer wg.Done()
			if err := s.SetGameLimitWeekday(day, minutes); err != nil {
				t.Error(err)
			}
		}(day, minutes)
	}
	wg.Wait()
	got, ok, err := s.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load: %v %v", ok, err)
	}
	for day, want := range map[string]int{"mon": 0, "tue": 45, "sat": 90, "sun": 120} {
		if got.ParentalControl.GameLimitsMinutes[day] != want {
			t.Fatalf("%s: %v", day, got.ParentalControl.GameLimitsMinutes)
		}
	}
	if !got.ParentalControl.GameLimitsEnabled || got.Language != cfg.Language {
		t.Fatal("unrelated policy changed")
	}
	stored := rawSetting(t, s, "box.settings")
	if stored["future_feature"] != "untouched" || stored["parental_control"].(map[string]any)["future_policy"] != true {
		t.Fatal("unknown settings lost")
	}
	for _, day := range []string{"today", "../mon"} {
		if s.SetGameLimitWeekday(day, 30) == nil {
			t.Fatal("invalid weekday accepted")
		}
	}
	if s.SetGameLimitWeekday("fri", 1441) == nil {
		t.Fatal("invalid duration accepted")
	}
}
