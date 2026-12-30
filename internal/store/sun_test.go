package store

import (
	"testing"
	"time"
)

func near(got, want int) bool { return got >= want-4 && got <= want+4 }

func TestSunMinutes(t *testing.T) {
	berlin := NightPlace{Latitude: 52.5, Longitude: 13.4}
	winter, summer := time.FixedZone("CET", 3600), time.FixedZone("CEST", 7200)
	for _, tc := range []struct {
		name            string
		place           NightPlace
		at              time.Time
		sunrise, sunset int
	}{
		// Published almanac times.
		{"Berlin, winter solstice", berlin, time.Date(2026, 12, 21, 9, 0, 0, 0, winter), 8*60 + 15, 15*60 + 54},
		{"Berlin, summer solstice", berlin, time.Date(2026, 6, 21, 23, 0, 0, 0, summer), 4*60 + 43, 21*60 + 33},
		{"Sydney, December", NightPlace{Latitude: -33.9, Longitude: 151.2}, time.Date(2026, 12, 21, 1, 0, 0, 0, time.FixedZone("AEDT", 11*3600)), 5*60 + 41, 20*60 + 5},
	} {
		sunrise, sunset, ok := SunMinutes(tc.place, tc.at)
		if !ok || !near(sunrise, tc.sunrise) || !near(sunset, tc.sunset) {
			t.Errorf("%s: %02d:%02d to %02d:%02d (%v)", tc.name, sunrise/60, sunrise%60, sunset/60, sunset%60, ok)
		}
	}
	if _, _, ok := SunMinutes(NightPlace{Latitude: 69.6, Longitude: 18.9}, time.Date(2026, 6, 21, 12, 0, 0, 0, summer)); ok {
		t.Error("the sun does not set in Tromsø in June")
	}
}

func TestNightFromSunsetDimsGradually(t *testing.T) {
	zone := time.FixedZone("CET", 3600)
	settings := DisplaySettings{Brightness: 90, NightEnabled: true, NightBrightness: 30, NightFadeMinutes: 60,
		NightPlace:   &NightPlace{Latitude: 52.5, Longitude: 13.4},
		NightWindows: []DisplayNightWindow{{Enabled: true, Sun: true, Weekdays: []string{"mon"}, Start: "20:00", End: "07:00"}}}
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, zone) }
	_, sunset, _ := SunMinutes(*settings.NightPlace, at(21, 12, 0)) // a Monday
	check := func(when time.Time, want int, wantNight bool) {
		t.Helper()
		if got, night := EffectiveDisplayBrightnessAt(settings, when); got != want || night != wantNight {
			t.Errorf("%s: %d %v, want %d %v", when.Format("Mon 15:04"), got, night, want, wantNight)
		}
	}
	check(at(21, 0, sunset-1), 90, false)
	check(at(21, 0, sunset), 90, true)
	check(at(21, 0, sunset+30), 60, true)
	check(at(21, 0, sunset+60), 30, true)
	check(at(22, 7, 30), 30, true) // before sunrise, later than the fixed end
	check(at(22, 9, 0), 90, false)
	check(at(22, 18, 0), 90, false) // only Monday was chosen
	settings.NightPlace = nil       // without a place the fixed times apply
	check(at(21, 18, 0), 90, false)
	check(at(21, 20, 30), 60, true)
	check(at(22, 6, 0), 30, true)
	settings.NightFadeMinutes = 0
	check(at(21, 20, 0), 30, true)
}

func TestNightPlaceIsKeptCoarse(t *testing.T) {
	v := NormalizeBoxSettings(BoxSettings{Display: DisplaySettings{NightPlace: &NightPlace{Name: " X ", Latitude: 12.34567, Longitude: -98.76543}}})
	if got := *v.Display.NightPlace; got != (NightPlace{Name: "X", Latitude: 12.3, Longitude: -98.8}) {
		t.Fatalf("%+v", got)
	}
}
