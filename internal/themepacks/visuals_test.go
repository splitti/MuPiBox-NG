package themepacks

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestVisualStylesValidation(t *testing.T) {
	opacity := 0.45
	zero := 0.0
	round := 32.0
	border := 1.5
	styles := map[string]ElementStyle{
		"status.bar":   {Opacity: &opacity, TopLeft: &round, TopRight: &zero, BorderColor: "#AABBCC", BorderWidth: &border},
		"home.card":    {TopLeft: &zero, TopRight: &zero, BottomRight: &round, BottomLeft: &round},
		"home.heading": {Opacity: &opacity},
		"icons":        {Opacity: &opacity},
	}
	if err := ValidateVisualStyles(styles); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name   string
		styles map[string]ElementStyle
	}{
		{"unknown target", map[string]ElementStyle{"system.battery": {Opacity: &opacity}}},
		{"invalid opacity", map[string]ElementStyle{"home.card": {Opacity: &round}}},
		{"invalid corner", map[string]ElementStyle{"home.card": {TopLeft: func() *float64 { v := 100.0; return &v }()}}},
		{"invalid color", map[string]ElementStyle{"dialog": {BorderColor: "javascript:alert(1)"}}},
		{"non surface corners", map[string]ElementStyle{"icons": {BottomRight: &round}}},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			// Direct validation checks numeric and approved slots; structural JSON
			// validation blocks unexpected properties for non-surface scopes.
			if err := ValidateVisualStyles(tc.styles); err == nil {
				t.Fatal("unsafe style accepted")
			}
		})
	}
}

func TestThemeVisualStylesPackageRoundtrip(t *testing.T) {
	zipTheme := func(blob []byte) []byte {
		t.Helper()
		entries := validEntries()
		entries["theme.json"] = string(blob)
		return archive(t, entries)
	}
	raw := []byte(`{"tokens":{"bg":"#101820"},"visuals":{"home.card":{"opacity":0.42,"topLeft":0,"topRight":30,"bottomRight":0,"bottomLeft":30,"borderWidth":2,"borderColor":"#ABCDEF"},"player.surface":{"opacity":0.3}}}`)
	pack, err := Inspect(zipTheme(raw))
	if err != nil {
		t.Fatal(err)
	}
	if pack.Visuals["home.card"].TopLeft == nil || *pack.Visuals["home.card"].TopLeft != 0 {
		t.Fatalf("corner zero was lost: %+v", pack.Visuals["home.card"])
	}
	if *pack.Visuals["home.card"].Opacity != 0.42 {
		t.Fatal("opacity lost")
	}
	m := &Manager{Root: t.TempDir()}
	if _, err = m.Install(zipTheme(raw)); err != nil {
		t.Fatal(err)
	}
	reloaded, err := m.Lookup(pack.ID)
	if err != nil || *reloaded.Visuals["home.card"].BottomLeft != 30 {
		t.Fatalf("installed style lost: %v", err)
	}
	for _, bad := range []string{
		`{"tokens":{"bg":"#101820"},"visuals":{"home.card":{"opacity":1.1}}}`,
		`{"tokens":{"bg":"#101820"},"visuals":{"home.card":{"topLeft":99}}}`,
		`{"tokens":{"bg":"#101820"},"visuals":{"home.card":{"borderColor":"#GGGGGG"}}}`,
		`{"tokens":{"bg":"#101820"},"visuals":{"system.wifi":{"opacity":0}}}`,
		`{"tokens":{"bg":"#101820"},"visuals":{"home.heading":{"topLeft":5}}}`,
	} {
		if _, err := Inspect(zipTheme([]byte(bad))); err == nil {
			t.Fatalf("invalid theme accepted: %s", bad)
		}
	}
	// Also assert that JSON encoder includes zero-valued corner overrides.
	check, _ := json.Marshal(pack.Visuals)
	if !bytes.Contains(check, []byte(`"topLeft":0`)) {
		t.Fatal("zero corner did not survive JSON")
	}
}

func TestColorTokenAlphasRoundtripAndBounds(t *testing.T) {
	base := validEntries()
	replace := func(src string) (Pack, error) {
		entries := map[string]string{}
		for k, v := range base {
			entries[k] = v
		}
		entries["theme.json"] = src
		return Inspect(archive(t, entries))
	}
	content := `{"tokens":{"bg":"#101820","text":"#EDF9FF","card":"#222244"},"colorAlphas":{"bg":0.1,"text":0.99,"card":0},"visuals":{"home.card":{"borderColor":"#00AAFF","borderOpacity":0.42}},"decorations":[{"type":"rect","x":1,"y":5,"width":20,"height":20,"color":"#AABBCC","colorOpacity":0.65,"opacity":1}]}`
	pack, err := replace(content)
	if err != nil {
		t.Fatal(err)
	}
	if pack.ColorAlphas["bg"] != 0.1 || pack.ColorAlphas["card"] != 0 ||
		*pack.Visuals["home.card"].BorderOpacity != 0.42 || *pack.Decorations[0].ColorOpacity != 0.65 {
		t.Fatalf("color alpha lost: %+v", pack)
	}
	manager := &Manager{Root: t.TempDir()}
	entries := validEntries()
	entries["theme.json"] = content
	if _, err = manager.Install(archive(t, entries)); err != nil {
		t.Fatal(err)
	}
	loaded, err := manager.Lookup(pack.ID)
	if err != nil || loaded.ColorAlphas["bg"] != .1 || loaded.ColorAlphas["card"] != 0 {
		t.Fatalf("installed color alpha lost: %v", err)
	}
	for _, invalid := range []string{
		`{"tokens":{"bg":"#101820"},"colorAlphas":{"bg":1.01}}`,
		`{"tokens":{"bg":"#101820"},"colorAlphas":{"text":-0.1}}`,
		`{"tokens":{"bg":"#101820"},"colorAlphas":{"radius":0.5}}`,
		`{"tokens":{"bg":"#101820"},"colorAlphas":{"__proto__":0.5}}`,
		`{"tokens":{"bg":"#101820"},"visuals":{"home.card":{"borderOpacity":1.1}}}`,
		`{"tokens":{"bg":"#101820"},"decorations":[{"type":"rect","x":1,"y":1,"width":20,"height":20,"color":"#AABBCC","colorOpacity":1.1}]}`,
		`{"tokens":{"bg":"#101820"},"decorations":[{"type":"image","x":1,"y":1,"width":20,"height":20,"asset":"assets/image.png","colorOpacity":0.3}]}`,
	} {
		if _, err = replace(invalid); err == nil {
			t.Fatalf("invalid alpha accepted: %s", invalid)
		}
	}
}
