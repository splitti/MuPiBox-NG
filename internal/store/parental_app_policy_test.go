package store

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestParentAppPolicyPatchPreservesUnrelatedAndRejectsStale(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	cfg := defaultBoxSettingsForTest()
	cfg.ParentalControl.Enabled = true
	cfg.ParentalControl.DailyLimitsMinutes = map[string]int{"mon": 45}
	cfg.ParentalControl.QuietWindows = []ParentalQuietWindow{{Name: "Night", Enabled: true, Weekdays: []string{"mon", "tue"}, Start: "20:00", End: "06:00"}}
	if e = s.SaveBoxSettings(cfg); e != nil {
		t.Fatal(e)
	}
	doc := rawSetting(t, s, "box.settings")
	policy := doc["parental_control"].(map[string]any)
	policy["future_rule"] = true
	policy["quiet_windows"].([]any)[0].(map[string]any)["future_window"] = "keep"
	data, _ := json.Marshal(doc)
	if _, e = s.db.Exec("UPDATE settings SET value=? WHERE key='box.settings'", string(data)); e != nil {
		t.Fatal(e)
	}
	s.invalidateBoxSettingsCache()
	got, _, e := s.LoadBoxSettings()
	if e != nil {
		t.Fatal(e)
	}
	rev := ParentAppPolicyRevision(got.ParentalControl)
	on := true
	edit := ParentAppPolicyChange{Revision: rev, Action: "listening_enabled", Enabled: &on, Confirmed: true}
	if e = s.ChangeParentAppPolicy(edit); e != nil {
		t.Fatal(e)
	}
	if e = s.ChangeParentAppPolicy(edit); !errors.Is(e, ErrParentAppPolicyChanged) {
		t.Fatal("stale edit", e)
	}
	got, _, _ = s.LoadBoxSettings()
	if !got.ParentalControl.DailyLimitsEnabled || got.ParentalControl.DailyLimitsMinutes["mon"] != 45 || !got.ParentalControl.Enabled {
		t.Fatal(got.ParentalControl)
	}
	rev = ParentAppPolicyRevision(got.ParentalControl)
	if e = s.ChangeParentAppPolicy(ParentAppPolicyChange{Revision: rev, Action: "quiet_day", Weekday: "mon", Start: "21:00", End: "07:00", Confirmed: true}); e != nil {
		t.Fatal(e)
	}
	got, _, _ = s.LoadBoxSettings()
	w := got.ParentalControl.QuietWindows
	if len(w) != 2 || len(w[0].Weekdays) != 1 || w[0].Weekdays[0] != "tue" || w[1].Start != "21:00" {
		t.Fatal(w)
	}
	doc = rawSetting(t, s, "box.settings")
	policy = doc["parental_control"].(map[string]any)
	if policy["future_rule"] != true || policy["quiet_windows"].([]any)[0].(map[string]any)["future_window"] != "keep" {
		t.Fatal("unknown data lost")
	}
	rev = ParentAppPolicyRevision(got.ParentalControl)
	if e = s.ChangeParentAppPolicy(ParentAppPolicyChange{Revision: rev, Action: "enabled", Enabled: &on, Confirmed: true}); e == nil {
		t.Fatal("master switch exposed")
	}
	if e = s.ChangeParentAppPolicy(ParentAppPolicyChange{Revision: rev, Action: "schedule", Enabled: &on, Start: "20:00", End: "20:00", Confirmed: true}); e == nil {
		t.Fatal("invalid schedule accepted")
	}
}
