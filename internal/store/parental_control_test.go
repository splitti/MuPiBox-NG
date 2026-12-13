package store

import "testing"

func TestParentalControlNormalizationAndValidation(t *testing.T) {
	settings := NormalizeBoxSettings(BoxSettings{
		Language:      "de",
		AdminLanguage: "de",
		Audio:         AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:       DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
		ParentalControl: ParentalControlSettings{
			Enabled:            true,
			BlockedProviders:   []string{" Spotify ", "spotify", "podcast"},
			CameraApprovedApps: []string{"community.fotospass", "community.fotospass", "official.webcam-preview"},
		},
	})
	if settings.ParentalControl.AllowedStart != "06:00" || settings.ParentalControl.AllowedEnd != "21:00" {
		t.Fatalf("unexpected parental defaults: %#v", settings.ParentalControl)
	}
	if len(settings.ParentalControl.BlockedProviders) != 2 ||
		settings.ParentalControl.BlockedProviders[0] != "podcast" ||
		settings.ParentalControl.BlockedProviders[1] != "spotify" {
		t.Fatalf("blocked providers not normalized: %#v", settings.ParentalControl.BlockedProviders)
	}
	if got := settings.ParentalControl.CameraApprovedApps; len(got) != 2 || got[0] != "community.fotospass" || got[1] != "official.webcam-preview" {
		t.Fatalf("camera approvals not normalized: %#v", got)
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("valid parental settings rejected: %v", err)
	}

	settings.ParentalControl.ScheduleEnabled = true
	settings.ParentalControl.AllowedEnd = settings.ParentalControl.AllowedStart
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("equal parental schedule boundaries were accepted")
	}

	settings.ParentalControl.AllowedEnd = "21:00"
	settings.ParentalControl.CameraApprovedApps = []string{"../../video0"}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("invalid camera app ID accepted")
	}
	settings.ParentalControl.CameraApprovedApps = nil
	settings.ParentalControl.BlockedProviders = []string{"made-up-provider"}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("unknown parental provider was accepted")
	}
}
