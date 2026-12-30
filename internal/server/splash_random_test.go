package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSplashRandomChangesOnlyBetweenStarts(t *testing.T) {
	api, state := imageUploadTestAPI(t)
	db, assets := api.Store, api.SplashAssetsDir
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Theme = "space"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	for _, name := range bundledSplashAssets[:4] {
		if err := os.WriteFile(filepath.Join(assets, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	space := themeSplashAsset("space")
	if err := os.WriteFile(filepath.Join(assets, space), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := func() string {
		t.Helper()
		target, err := os.Readlink(filepath.Join(state, "boot-splash.jpg"))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Base(target)
	}

	if err := api.SyncBootSplashFromStore(); err != nil {
		t.Fatal(err)
	}
	if err := api.rotateBootSplash(); err != nil || link() != space {
		t.Fatalf("without the setting the theme picture must stay: %s, %v", link(), err)
	}

	settings.Display.SplashRandom = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	before := link()
	for i := 0; i < 5; i++ { // saving and starting keep the chosen picture
		if err := api.SyncBootSplashFromStore(); err != nil || link() != before {
			t.Fatalf("picture changed without a new start: %s -> %s, %v", before, link(), err)
		}
	}
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		if err := api.rotateBootSplash(); err != nil {
			t.Fatal(err)
		}
		now := link()
		if now == before {
			t.Fatalf("the same picture twice in a row: %s", now)
		}
		if _, err := os.Stat(filepath.Join(assets, now)); err != nil {
			t.Fatalf("missing picture chosen: %s", now)
		}
		seen[now], before = true, now
	}
	if len(seen) != 5 {
		t.Fatalf("pictures shown: %v", seen)
	}
	if status, err := api.currentSplashStatus(); err != nil || status.Effective != "random" {
		t.Fatalf("status: %+v, %v", status, err)
	}

	// An own picture wins over the random choice.
	if err := os.WriteFile(filepath.Join(state, "custom-splash.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings.Display.SplashMode = "custom"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := api.SyncBootSplashFromStore(); err != nil || link() != "custom-splash.jpg" {
		t.Fatalf("own picture not used: %s, %v", link(), err)
	}
	if err := api.rotateBootSplash(); err != nil || link() != "custom-splash.jpg" {
		t.Fatalf("own picture replaced: %s, %v", link(), err)
	}
}

func TestBundledSplashAssetsMatchTheThemes(t *testing.T) {
	files, err := filepath.Glob("../../ui/qtquick/assets/mupibox-startscreen-*.jpg")
	if err != nil || len(files)+1 != len(bundledSplashAssets) {
		t.Fatalf("%d pictures in the package, %d in the list (%v)", len(files)+1, len(bundledSplashAssets), err)
	}
	for _, name := range bundledSplashAssets[1:] {
		if _, err := os.Stat("../../ui/qtquick/assets/" + name); err != nil {
			t.Fatal(err)
		}
	}
}
