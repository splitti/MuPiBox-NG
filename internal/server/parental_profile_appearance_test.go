package server

import (
	"context"
	"mupibox/internal/store"
	"testing"
	"time"
)

func TestProfileAppearanceDoesNotChangeBoxSettings(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})}
	_, err := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: "one", Name: "One"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.changeParentProfile(parentProfileInput{Action: "appearance", ID: "one", Appearance: &store.ProfileAppearance{Theme: "mupi-kids", Brightness: 20, ClockFormat: "12h"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.changeParentProfile(parentProfileInput{Action: "select", ID: "one"})
	if err != nil {
		t.Fatal(err)
	}
	original := store.BoxSettings{Theme: "modern-dark", Display: store.DisplaySettings{Brightness: 80, NightBrightness: 30, ClockFormat: "24h"}}
	effective := a.profileAppearance(original, time.Now())
	if effective.Theme != "mupi-kids" || effective.Display.Brightness != 20 || effective.Display.NightBrightness != 20 || effective.Display.ClockFormat != "12h" {
		t.Fatalf("effective: %+v", effective)
	}
	if original.Theme != "modern-dark" || original.Display.Brightness != 80 || original.Display.NightBrightness != 30 {
		t.Fatal("box settings changed")
	}
	if _, err = a.changeParentProfile(parentProfileInput{Action: "appearance", ID: "one", Appearance: &store.ProfileAppearance{Brightness: 101}}); err == nil {
		t.Fatal("invalid brightness accepted")
	}
	_, err = a.changeParentProfile(parentProfileInput{Action: "select", ID: ""})
	if err != nil {
		t.Fatal(err)
	}
	if got := a.profileAppearance(original, time.Now()); got.Theme != original.Theme || got.Display.Brightness != 80 {
		t.Fatal("box mode did not inherit")
	}
}

func TestProfileVolumePresetHonorsOutputMaximum(t *testing.T) {
	a, _ := localTestAPI(t)
	a.Store = parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	_, err := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: "one", Name: "One"})
	if err != nil {
		t.Fatal(err)
	}
	v := 50
	_, err = a.changeParentProfile(parentProfileInput{Action: "appearance", ID: "one", Appearance: &store.ProfileAppearance{VolumePercent: &v}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.selectProfileRequest(context.Background(), parentProfileInput{Action: "select", ID: "one"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	volume, maximum := a.Player.VolumeLevels()
	if volume != 30 || maximum != 60 {
		t.Fatalf("volume=%d max=%d", volume, maximum)
	}
	v = 101
	if _, err = a.changeParentProfile(parentProfileInput{Action: "appearance", ID: "one", Appearance: &store.ProfileAppearance{VolumePercent: &v}}); err == nil {
		t.Fatal("invalid volume")
	}
}
