package themepacks

import (
	"bytes"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func editorFixture() store.CustomThemeSettings {
	v := store.NormalizeBoxSettings(store.BoxSettings{Theme: "custom"})
	return v.CustomTheme
}

func TestCustomThemeExportRoundtrip(t *testing.T) {
	v := editorFixture()
	v.Accent = "#46D9F1"
	v.Background = "#101A2D"
	v.Font = "sniglet"
	v.StatusShape = "floating"
	v.RadiusPercent = 185
	v.StatusOpacityPct = 60
	v.BorderWidth = 3
	blob, err := ExportCustomTheme("community.custom-blue", "Mein blaues Theme", v)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(blob, []byte("PK")) {
		t.Fatal("export is not a ZIP archive")
	}
	p, err := Inspect(blob)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "community.custom-blue" || p.Name != "Mein blaues Theme" {
		t.Fatalf("unexpected metadata: %s %s", p.ID, p.Name)
	}
	expected := map[string]any{
		"bg": "#101A2D", "accent": "#46D9F1", "font": "Sniglet",
		"radius": 1.85, "statusAlpha": 0.6, "cardBorder": float64(3),
		"statusShape": "floating",
	}
	for k, want := range expected {
		if got := p.Tokens[k]; got != want {
			t.Errorf("%s: got %v, want %v", k, got, want)
		}
	}
	m := &Manager{Root: t.TempDir()}
	if _, err = m.Install(blob); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Lookup("community.custom-blue"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Asset("community.custom-blue", "theme.json"); err == nil {
		t.Fatal("theme metadata must never be served as raw asset")
	}
}

func TestCustomThemeExportRejectsInvalidValues(t *testing.T) {
	v := editorFixture()
	for _, c := range []struct {
		id, name string
		custom   store.CustomThemeSettings
	}{
		{"../../root", "Theme", v},
		{"modern-dark", "Theme", v},
		{"community.theme", "", v},
		{"community.theme", strings.Repeat("x", 101), v},
		{"community.theme", "Theme", func() store.CustomThemeSettings { x := v; x.Background = "purple"; return x }()},
		{"community.theme", "Theme", func() store.CustomThemeSettings { x := v; x.Font = "../evil"; return x }()},
		{"community.theme", "Theme", func() store.CustomThemeSettings { x := v; x.RadiusPercent = 250; return x }()},
	} {
		if _, err := ExportCustomTheme(c.id, c.name, c.custom); err == nil {
			t.Errorf("invalid theme accepted: %q %q", c.id, c.name)
		}
	}
}
