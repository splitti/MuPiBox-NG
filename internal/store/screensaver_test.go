package store

import "testing"

func TestScreensaverDefaultsAndValidation(t *testing.T) {
	v := validPhase14PlayerSettings()
	if v.Display.ScreensaverStyle != "pixel-worm" || v.Display.ScreensaverPixelSize != 14 || v.Display.ScreensaverLength != 26 {
		t.Fatalf("unexpected screensaver defaults: %#v", v.Display)
	}
	v.Display.IdleAction = "screensaver"
	if err := ValidateBoxSettings(v); err != nil {
		t.Fatalf("screensaver settings should validate: %v", err)
	}
	v.Display.ScreensaverPixelSize = 2
	if err := ValidateBoxSettings(v); err == nil {
		t.Fatal("invalid screensaver pixel size accepted")
	}
}

func TestPhotoGalleryScreensaverSelectionAndDefaults(t *testing.T) {
	v := validPhase14PlayerSettings()
	if v.Display.ScreensaverStyle != "pixel-worm" {
		t.Fatal("existing installations must keep the original pixel-worm default")
	}
	v.Display.ScreensaverStyle = "photo-gallery"
	v.Display.ScreensaverGalleryAlbum = "immich:album-123"
	if err := ValidateBoxSettings(v); err != nil {
		t.Fatalf("photo screensaver selection should validate: %v", err)
	}
	v.Display.ScreensaverStyle = "unknown"
	if err := ValidateBoxSettings(v); err == nil {
		t.Fatal("invalid screensaver style was accepted")
	}
	v.Display.ScreensaverStyle = "photo-gallery"
	v.Display.ScreensaverGalleryAlbum = string(make([]byte, 301))
	if err := ValidateBoxSettings(v); err == nil {
		t.Fatal("oversized photo screensaver album key was accepted")
	}
}
