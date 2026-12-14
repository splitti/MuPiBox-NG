package themepacks

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const manifest = `{"apiVersion":"1","kind":"theme","id":"community.test-theme","name":"Sample Theme","version":"1.0.0","extends":"modern-dark","theme":"theme.json","preview":"assets/preview.png"}`
const theme = `{"tokens":{"bg":"#101820","accent":"#FFABCD","radius":1.25},"components":{"player.progress":{"track":"#123456","fill":"#654321","thumb":"#FFFFFF"}},"assets":{"background":"assets/background.webp"}}`

func archive(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range entries {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func validEntries() map[string]string {
	return map[string]string{"manifest.json": manifest, "theme.json": theme, "assets/preview.png": "fake preview bytes", "assets/background.webp": "fake bg"}
}
func TestThemePackInstallAndLookup(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	p, err := m.Install(archive(t, validEntries()))
	if err != nil {
		t.Fatal(err)
	}
	if p.Tokens["progressFill"] != "#654321" {
		t.Fatalf("component token not mapped: %v", p.Tokens)
	}
	got, err := m.Lookup(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tokens["radius"] != 1.25 {
		t.Fatalf("radius: %v", got.Tokens)
	}
	list, err := m.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("list %v %v", list, err)
	}
	asset, err := m.Asset(p.ID, "assets/background.webp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(asset); err != nil {
		t.Fatal(err)
	}
	for _, missing := range []string{"theme.json", "assets/../manifest.json", "assets/not-exists.jpg"} {
		if _, err := m.Asset(p.ID, missing); err == nil {
			t.Errorf("asset %s should not be served", missing)
		}
	}
	if err := m.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Lookup(p.ID); !os.IsNotExist(err) {
		t.Fatalf("theme remains: %v", err)
	}
}
func TestRejectInvalidThemeArchives(t *testing.T) {
	tests := map[string]func(map[string]string){
		"no manifest": func(m map[string]string) { delete(m, "manifest.json") },
		"traversal":   func(m map[string]string) { m["assets/../secret.txt"] = "bad" },
		"HTML":        func(m map[string]string) { m["assets/evil.html"] = "<script>x</script>" },
		"unlisted component": func(m map[string]string) {
			m["theme.json"] = strings.Replace(theme, "player.progress", "system.exec", 1)
		},
		"unlisted token": func(m map[string]string) {
			m["theme.json"] = strings.Replace(theme, "\"radius\"", "\"arbitraryQML\"", 1)
		},
		"invalid color":      func(m map[string]string) { m["theme.json"] = strings.Replace(theme, "#101820", "red;Qt.quit()", 1) },
		"missing background": func(m map[string]string) { delete(m, "assets/background.webp") },
		"code in font": func(m map[string]string) {
			m["theme.json"] = strings.Replace(theme, "assets/background.webp", "assets/background.js", 1)
		},
		"invalid id": func(m map[string]string) {
			m["manifest.json"] = strings.Replace(manifest, "community.test-theme", "modern-dark", 1)
		},
		"unknown base": func(m map[string]string) {
			m["manifest.json"] = strings.Replace(manifest, "modern-dark", "community.unknown", 1)
		},
		"unknown manifest field": func(m map[string]string) {
			m["manifest.json"] = strings.Replace(manifest, "\"kind\":\"theme\"", "\"kind\":\"theme\",\"shell\":\"bash\"", 1)
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			entries := validEntries()
			change(entries)
			if _, err := Inspect(archive(t, entries)); err == nil {
				t.Fatal("unsafe pack accepted")
			}
		})
	}
}
func TestFailedUpdateKeepsInstalledTheme(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	if _, err := m.Install(archive(t, validEntries())); err != nil {
		t.Fatal(err)
	}
	changed := validEntries()
	changed["theme.json"] = strings.Replace(theme, "#101820", "NOT-A-COLOR", 1)
	if _, err := m.Install(archive(t, changed)); err == nil {
		t.Fatal("unsafe update accepted")
	}
	old, err := m.Lookup("community.test-theme")
	if err != nil {
		t.Fatal(err)
	}
	if old.Tokens["bg"] != "#101820" {
		t.Fatalf("old theme modified: %v", old.Tokens)
	}
	if _, err := os.Stat(filepath.Join(m.Root, "community.test-theme", "manifest.json")); err != nil {
		t.Fatal(err)
	}
}
func TestCatalogValidation(t *testing.T) {
	e := CatalogEntry{ID: "community.test-theme", Name: "Sample Theme", Version: "1.0.0", ReleaseTag: "v1.0.0-preview.1", Asset: "sample.mupitheme", SHA256: strings.Repeat("a", 64)}
	if err := ValidateCatalog(Catalog{Schema: 1, Themes: []CatalogEntry{e}}); err != nil {
		t.Fatal(err)
	}
	e.Asset = "../evil.mupitheme"
	if err := ValidateCatalog(Catalog{Schema: 1, Themes: []CatalogEntry{e}}); err == nil {
		t.Fatal("unsafe asset accepted")
	}
	e.Asset = "sample.mupitheme"
	e.SHA256 = fmt.Sprintf("%064d", 0)
	if err := ValidateCatalog(Catalog{Schema: 1, Themes: []CatalogEntry{e, e}}); err == nil {
		t.Fatal("duplicate theme accepted")
	}
}

func TestSyntheticSDKFixtureParity(t *testing.T) {
	blob, err := os.ReadFile("testdata-sternenreise.mupitheme")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Inspect(blob)
	if err != nil {
		t.Fatalf("synthetic Theme SDK fixture disagrees with host validator: %v", err)
	}
	if p.Tokens["homeCardCoverFit"] != "crop" || p.Tokens["homeCardCoverClip"] != true ||
		p.Tokens["homeCardCoverInset"] != float64(0) {
		t.Fatalf("home-card cover controls invalid: %+v", p.Tokens)
	}
	if p.ID != "community.sternenreise" || p.Tokens["progressFill"] != "#4DDFF2" ||
		p.Tokens["coverflowTiltDegrees"] != float64(48) || len(p.Decorations) != 3 ||
		p.Tokens["mediaListSpacing"] != float64(12) || len(p.Icons) != 4 || p.Visuals["home.card"].TopLeft == nil || *p.Visuals["home.card"].TopLeft != 0 {
		t.Fatalf("SDK example not mapped correctly: %#v", p)
	}
}

func TestVersionOrdering(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0}, {"1.0.0", "1.0.1", -1},
		{"1.1.0", "1.0.9", 1}, {"1.0.0-preview.1", "1.0.0", -1},
		{"1.0.0", "1.0.0-preview.2", 1},
	} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Fatalf("%s vs %s = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestDecorationsValidation(t *testing.T) {
	base := validEntries()
	base["assets/glow.png"] = "fake raster asset"
	base["theme.json"] = `{"tokens":{"bg":"#101820"},"decorations":[{"type":"ellipse","x":40,"y":20,"width":180,"height":180,"color":"#FFDDEE","opacity":0.1},{"type":"image","x":60,"y":70,"width":95,"height":95,"asset":"assets/glow.png","rotation":16}]}`
	p, err := Inspect(archive(t, base))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Decorations) != 2 || p.Decorations[1].Opacity == nil || *p.Decorations[1].Opacity != 0.25 {
		t.Fatalf("decoration defaults: %#v", p.Decorations)
	}
	m := &Manager{Root: t.TempDir()}
	if _, err := m.Install(archive(t, base)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Asset(p.ID, "assets/glow.png"); err != nil {
		t.Fatal("declared decoration not served:", err)
	}
	tests := map[string]string{
		"oversized":        "\"width\":950",
		"opacity":          "\"opacity\":1.18",
		"bad asset":        "\"asset\":\"/etc/passwd\"",
		"missing asset":    "\"asset\":\"assets/missing.png\"",
		"script injection": "\"type\":\"qml\"",
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			c := validEntries()
			c["assets/glow.png"] = "fake"
			raw := base["theme.json"]
			switch name {
			case "oversized":
				raw = strings.Replace(raw, "\"width\":180", change, 1)
			case "opacity":
				raw = strings.Replace(raw, "\"opacity\":0.1", change, 1)
			case "bad asset", "missing asset":
				raw = strings.Replace(raw, "\"asset\":\"assets/glow.png\"", change, 1)
			case "script injection":
				raw = strings.Replace(raw, "\"type\":\"ellipse\"", change, 1)
			}
			c["theme.json"] = raw
			if _, err := Inspect(archive(t, c)); err == nil {
				t.Fatal("unsafe decoration accepted")
			}
		})
	}
}

func TestThemeIconSlotsAndAssets(t *testing.T) {
	files := validEntries()
	files["assets/transport.png"] = "fake icon pixels"
	files["theme.json"] = `{"tokens":{"bg":"#101820"},"icons":{"player.play":"assets/transport.png"}}`
	theme, err := Inspect(archive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if theme.Icons["player.play"] != "assets/transport.png" {
		t.Fatal("icon omitted")
	}
	m := &Manager{Root: t.TempDir()}
	if _, err = m.Install(archive(t, files)); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Asset(theme.ID, "assets/transport.png"); err != nil {
		t.Fatal("declared icon denied:", err)
	}
	for _, name := range []string{"unsupported", "missing", "SVG", "unsafe"} {
		t.Run(name, func(t *testing.T) {
			cloned := validEntries()
			cloned["assets/transport.png"] = "fake icon"
			iconPath := "assets/transport.png"
			slot := "player.play"
			if name == "unsupported" {
				slot = "system.admin-command"
			}
			if name == "missing" {
				iconPath = "assets/absent.png"
			}
			if name == "SVG" {
				iconPath = "assets/transport.svg"
				cloned[iconPath] = "<svg />"
			}
			if name == "unsafe" {
				iconPath = "../../escape.png"
			}
			cloned["theme.json"] = fmt.Sprintf(`{"tokens":{"bg":"#101820"},"icons":{%q:%q}}`, slot, iconPath)
			if _, err := Inspect(archive(t, cloned)); err == nil {
				t.Fatal("unsupported icon accepted")
			}
		})
	}
}

func TestThemeRejectsSymlinkSubstitutions(t *testing.T) {
	for _, name := range []string{"manifest.json", "theme.json", "assets", "assets/background.webp"} {
		t.Run(name, func(t *testing.T) {
			m := &Manager{Root: t.TempDir()}
			p, err := m.Install(archive(t, validEntries()))
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(m.Root, p.ID, filepath.FromSlash(name))
			external := filepath.Join(t.TempDir(), "fixture")
			if err := os.Rename(target, external); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, target); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Lookup(p.ID); err == nil {
				t.Fatal("symlinked installed content accepted")
			}
			if f, _, err := m.OpenAsset(p.ID, "assets/background.webp"); err == nil {
				f.Close()
				t.Fatal("symlinked asset served")
			}
			if err := m.Remove(p.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(external); err != nil {
				t.Fatal("external fixture was removed")
			}
		})
	}
}
func TestThemeInstallRejectsSymlinkTarget(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	external := t.TempDir()
	id := "community.test-theme"
	fixture := filepath.Join(external, "keep")
	if err := os.WriteFile(fixture, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(m.Root, id)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(archive(t, validEntries())); err == nil {
		t.Fatal("symlink install target accepted")
	}
	if err := m.Remove(id); err == nil {
		t.Fatal("symlink theme removal accepted")
	}
	if b, err := os.ReadFile(fixture); err != nil || string(b) != "fixture" {
		t.Fatal("external fixture modified")
	}
}
func TestOpenedThemeAssetSurvivesReplacement(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	p, err := m.Install(archive(t, validEntries()))
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := m.OpenAsset(p.ID, "assets/background.webp")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	updated := validEntries()
	updated["assets/background.webp"] = "new image"
	if _, err := m.Install(archive(t, updated)); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "fake bg" {
		t.Fatal("opened asset changed during update")
	}
	next, _, err := m.OpenAsset(p.ID, "assets/background.webp")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	b, err = io.ReadAll(next)
	if err != nil || string(b) != "new image" {
		t.Fatal("new asset not visible")
	}
}
