package main

import (
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The public update artifact must include the same default colouring pages
// that fresh installation and test deployment put into persistent storage.
func TestBundledColoringPagesInstallAndUpdateWiring(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, name := range []string{"car.png", "dog.png", "house.png", "sun.png"} {
		path := filepath.Join(root, "assets", "coloring-pages", name)
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("bundled %s: %v", name, err)
		}
		cfg, _, err := image.DecodeConfig(f)
		f.Close()
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 20_000_000 {
			t.Fatalf("invalid bundled coloring page %s: %#v %v", name, cfg, err)
		}
	}
	for file, required := range map[string][]string{
		"release/runtime-inputs.json": {
			"coloring-pages/car.png", "assets/coloring-pages/car.png",
			"coloring-pages/dog.png", "coloring-pages/house.png",
			"coloring-pages/sun.png", "scripts/sync-coloring-pages.sh",
		},
		"scripts/install-from-release.sh": {
			`bash "$RELEASE_DIR/scripts/sync-coloring-pages.sh" "$RELEASE_DIR"`,
		},
		"scripts/sync-runtime-dependencies.sh": {
			`bash "$ROOT/scripts/sync-coloring-pages.sh" "$ROOT"`,
		},
		"scripts/sync-coloring-pages.sh": {
			`[[ -e "$dest" || -L "$dest" ]] && continue`,
			`ln -- "$tmp" "$dest"`,
		},
	} {
		raw, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range required {
			if !strings.Contains(string(raw), needle) {
				t.Errorf("%s is missing %q", file, needle)
			}
		}
	}
}
