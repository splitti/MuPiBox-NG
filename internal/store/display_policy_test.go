package store

import (
	"testing"
	"time"
)

func testDisplayTime(t *testing.T, value string) time.Time {
	t.Helper()
	got, err := time.ParseInLocation("2006-01-02 15:04", value, time.FixedZone("test", 2*60*60))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestDisplayNightScheduleAcrossMidnight(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "en",
		Audio: AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{
			Brightness: 90, NightEnabled: true, NightBrightness: 25,
			NightWindows: []DisplayNightWindow{{
				Enabled: true, Weekdays: []string{"mon"}, Start: "22:00", End: "07:00",
			}},
		},
		Theme: "modern-dark",
	})
	tests := []struct {
		at    string
		night bool
	}{
		{"2026-10-05 21:59", false}, // Monday
		{"2026-10-05 22:00", true},
		{"2026-10-06 06:59", true}, // Tuesday belongs to Monday's window
		{"2026-10-06 07:00", false},
		{"2026-10-06 22:30", false},
	}
	for _, tc := range tests {
		if got := DisplayNightActiveAt(settings.Display, testDisplayTime(t, tc.at)); got != tc.night {
			t.Fatalf("%s night=%v want %v", tc.at, got, tc.night)
		}
	}
}

func TestEffectiveDisplayBrightnessUsesNightLevel(t *testing.T) {
	settings := DisplaySettings{
		Brightness: 85, NightEnabled: true, NightBrightness: 20,
		NightWindows: []DisplayNightWindow{{
			Enabled: true, Weekdays: []string{"mon"}, Start: "18:00", End: "23:00",
		}},
	}
	if got, night := EffectiveDisplayBrightnessAt(settings, testDisplayTime(t, "2026-10-05 20:00")); got != 20 || !night {
		t.Fatalf("night brightness=%d night=%v", got, night)
	}
	if got, night := EffectiveDisplayBrightnessAt(settings, testDisplayTime(t, "2026-10-05 12:00")); got != 85 || night {
		t.Fatalf("day brightness=%d night=%v", got, night)
	}
}

func TestDisplayIdleLegacyMinutesMigrateToSeconds(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "en",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80, IdleOffMinutes: 3},
		Theme:   "modern-dark",
	})
	if settings.Display.IdleTimeoutSeconds != 180 || settings.Display.IdleOffMinutes != 0 || settings.Display.IdleAction != "off" {
		t.Fatalf("unexpected display migration: %+v", settings.Display)
	}
}

func TestIlluminationMigrationPreservesAlwaysOnBehavior(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "en",
		Audio:   AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	})
	if !settings.Illumination.Configured || settings.Illumination.ActiveBrightness != 100 || settings.Illumination.IdleBrightness != 20 {
		t.Fatalf("unexpected illumination defaults: %+v", settings.Illumination)
	}
	if settings.Illumination.FollowDisplayIdle || settings.Illumination.FollowNight {
		t.Fatalf("legacy lighting must remain always-on after migration: %+v", settings.Illumination)
	}
}

func TestEffectiveIlluminationBrightnessPolicy(t *testing.T) {
	display := DisplaySettings{
		Brightness: 80, NightEnabled: true, NightBrightness: 25,
		NightWindows: []DisplayNightWindow{{
			Enabled: true, Weekdays: []string{"mon"}, Start: "20:00", End: "23:00",
		}},
	}
	illumination := IlluminationSettings{
		Configured: true, FollowDisplayIdle: true, FollowNight: true,
		ActiveBrightness: 90, IdleBrightness: 15,
	}
	if got := EffectiveIlluminationBrightnessAt(display, illumination, false, testDisplayTime(t, "2026-10-05 12:00")); got != 90 {
		t.Fatalf("day active brightness=%d want 90", got)
	}
	if got := EffectiveIlluminationBrightnessAt(display, illumination, true, testDisplayTime(t, "2026-10-05 12:00")); got != 15 {
		t.Fatalf("idle brightness=%d want 15", got)
	}
	if got := EffectiveIlluminationBrightnessAt(display, illumination, false, testDisplayTime(t, "2026-10-05 21:00")); got != 15 {
		t.Fatalf("night brightness=%d want 15", got)
	}
}
