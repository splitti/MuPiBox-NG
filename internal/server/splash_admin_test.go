package server

import "testing"

func TestThemeSplashAsset(t *testing.T) {
	tests := map[string]string{
		"modern-dark":    "mupibox-startscreen.jpg",
		"pulse":          "mupibox-startscreen.jpg",
		"arcade-8bit":    "mupibox-startscreen-c64.jpg",
		"block-world":    "mupibox-startscreen-block-world.jpg",
		"mupi-kids":      "mupibox-startscreen-mupi-kids.jpg",
		"space":          "mupibox-startscreen-space.jpg",
		"magic":          "mupibox-startscreen-magic.jpg",
		"dino":           "mupibox-startscreen-dino.jpg",
		"neon-arcade":    "mupibox-startscreen-neon-arcade.jpg",
		"neon-grid":      "mupibox-startscreen-tron.jpg",
		"neon-grid-red":  "mupibox-startscreen-tron.jpg",
		"lcars":          "mupibox-startscreen-lcars.jpg",
		"dreamy-pastel":  "mupibox-startscreen-dreamy-pastel.jpg",
		"kawaii-pop":     "mupibox-startscreen-kawaii-pop.jpg",
		"fairy-garden":   "mupibox-startscreen-fairy-garden.jpg",
		"moonwalk":       "mupibox-startscreen-moonwalk.jpg",
		"web-hero":       "mupibox-startscreen-web-hero.jpg",
		"night-guardian": "mupibox-startscreen-night-guardian.jpg",
		"classic":        "mupibox-startscreen-classic.jpg",
		"football":       "mupibox-startscreen-football.jpg",
	}
	for theme, want := range tests {
		if got := themeSplashAsset(theme); got != want {
			t.Fatalf("themeSplashAsset(%q) = %q, want %q", theme, got, want)
		}
	}
}
