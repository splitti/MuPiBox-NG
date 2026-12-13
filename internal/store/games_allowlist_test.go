package store

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestGamesAllowlistLegacyAndExplicitSelection(t *testing.T) {
	base := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		Services: ServiceSettings{Games: GamesServiceSettings{Enabled: true}},
	})
	if !reflect.DeepEqual(base.Services.Games.AllowedGames, []string{"memory"}) {
		t.Fatalf("legacy settings must allow Memory: %#v", base.Services.Games)
	}
	if err := ValidateBoxSettings(base); err != nil {
		t.Fatal(err)
	}
	legacy := base
	legacy.Services.Games.AllowedGames = []string{"mupi", "cover-memory"}
	legacy.ParentalControl.GameUnrestrictedApps = []string{"builtin.mupi"}
	legacy = NormalizeBoxSettings(legacy)
	if !reflect.DeepEqual(legacy.Services.Games.AllowedGames, []string{"cover-memory"}) ||
		!reflect.DeepEqual(legacy.ParentalControl.GameUnrestrictedApps, []string{"official.mupi-lost-notes"}) {
		t.Fatalf("retired game settings were not migrated: %#v", legacy.Services.Games)
	}
	legacy.Services.Games.AllowedGames = []string{"mupi"}
	legacy = NormalizeBoxSettings(legacy)
	if legacy.Services.Games.Enabled || len(legacy.Services.Games.AllowedGames) != 0 {
		t.Fatal("removing the only allowed game must not activate another game")
	}
	if err := ValidateBoxSettings(legacy); err != nil {
		t.Fatal(err)
	}

	base.Services.Games.AllowedGames = []string{"memory"}
	if !base.Services.Games.Allows("memory") || base.Services.Games.Allows("mupi") {
		t.Fatal("per-game allowlist not enforced")
	}
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var decoded BoxSettings
	if err = json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded = NormalizeBoxSettings(decoded)
	if !reflect.DeepEqual(decoded.Services.Games.AllowedGames, []string{"memory"}) {
		t.Fatalf("selection lost on round trip: %#v", decoded.Services.Games.AllowedGames)
	}
	base.Services.Games.AllowedGames = []string{}
	base.Services.Games.Enabled = false
	raw, err = json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"allowed_games":[]`) {
		t.Fatal("explicit empty allowlist must not be omitted")
	}
	if err = json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded = NormalizeBoxSettings(decoded)
	if len(decoded.Services.Games.AllowedGames) != 0 || decoded.Services.Games.Allows("memory") {
		t.Fatal("empty allowlist unexpectedly resets to legacy defaults")
	}
	base.Services.Games.Enabled = true
	if err = ValidateBoxSettings(base); err == nil {
		t.Fatal("enabled Games without allowed game accepted")
	}
	for _, invalid := range [][]string{{"unknown"}, {"memory", "memory"}} {
		base.Services.Games.AllowedGames = invalid
		if err = ValidateBoxSettings(base); err == nil {
			t.Fatalf("invalid games allowlist accepted: %v", invalid)
		}
	}
}
