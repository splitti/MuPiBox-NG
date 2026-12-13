package store

import "testing"

func TestCommunityAppsSwitchMigration(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		settings := NormalizeBoxSettings(BoxSettings{Services: ServiceSettings{Games: GamesServiceSettings{Enabled: enabled}}})
		if settings.Services.CommunityApps == nil || settings.Services.CommunityApps.Enabled != enabled {
			t.Fatal("legacy switch lost")
		}
		settings.Services.Games.Enabled = !enabled
		settings = NormalizeBoxSettings(settings)
		if settings.Services.CommunityApps.Enabled != enabled {
			t.Fatal("native switch changed independent service")
		}
	}
}
