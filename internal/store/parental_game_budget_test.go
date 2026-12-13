package store

import "testing"

func TestParentalGameBudgetSettingsNormalizeValidate(t *testing.T) {
	base := NormalizeBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		ParentalControl: ParentalControlSettings{
			GameLimitsEnabled:    true,
			GameLimitsMinutes:    map[string]int{" Mon ": 30, "sun": 0},
			GameUnrestrictedApps: []string{"builtin.memory", "community.mupi-klavier", "builtin.memory"},
		}})
	if got := base.ParentalControl.GameLimitsMinutes["mon"]; got != 30 {
		t.Fatalf("weekday normalization lost game limit: %d", got)
	}
	if got := base.ParentalControl.GameUnrestrictedApps; len(got) != 2 {
		t.Fatalf("duplicate game exemptions: %v", got)
	}
	if err := ValidateBoxSettings(base); err != nil {
		t.Fatalf("valid game limits rejected: %v", err)
	}
	base.ParentalControl.GameLimitsMinutes["mon"] = 1441
	if err := ValidateBoxSettings(base); err == nil {
		t.Fatal("game limit above 24 hours accepted")
	}
	base.ParentalControl.GameLimitsMinutes["mon"] = 30
	base.ParentalControl.GameUnrestrictedApps = []string{"../../invalid"}
	if err := ValidateBoxSettings(base); err == nil {
		t.Fatal("path traversal accepted as app ID")
	}
}
func TestParentalGameRuntimeSeparatePersistenceAndTrim(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	value := NormalizeParentalRuntime(ParentalRuntimeState{
		ListeningSeconds:     map[string]int64{"2026-11-21": 4500},
		GameSeconds:          map[string]int64{"2026-11-21": 360, "2026-11-22": 120},
		GameExtensionMinutes: map[string]int{"2026-11-21": 15, "2026-11-22": 30},
	})
	if err := db.SaveParentalRuntime(value); err != nil {
		t.Fatal(err)
	}
	reloaded, err := db.LoadParentalRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.ListeningSeconds["2026-11-21"] != 4500 || reloaded.GameSeconds["2026-11-22"] != 120 {
		t.Fatalf("distinct budgets not preserved: %#v", reloaded)
	}
	trim := TrimParentalRuntime(reloaded, "2026-11-22")
	if trim.GameSeconds["2026-11-21"] != 0 || trim.GameExtensionMinutes["2026-11-21"] != 0 {
		t.Fatalf("old game entries not trimmed: %#v", trim)
	}
}
