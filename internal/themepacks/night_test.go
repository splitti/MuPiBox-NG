package themepacks

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"
)

func TestNightExampleLifecycle(t *testing.T) {
	// Original, synthetic fixture: no third-party theme package is required.
	entries := validEntries()
	entries["theme.json"] = `{"tokens":{"bg":"#101820"},"assets":{"background":"assets/day-background.png","coverPlaceholder":"assets/day-cover.png","mascotAwake":"assets/day-awake.png","mascotSleeping":"assets/day-sleep.png"},"night":{"from":"18:00","until":"07:00","duringQuietTime":true,"assets":{"background":"assets/night-background.png","coverPlaceholder":"assets/night-cover.png","mascotAwake":"assets/night-awake.png","mascotSleeping":"assets/night-sleep.png"}}}`
	for i, name := range []string{"day-background", "day-cover", "day-awake", "day-sleep", "night-background", "night-cover", "night-awake", "night-sleep", "preview"} {
		img := image.NewRGBA(image.Rect(0, 0, 8, 8))
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				img.Set(x, y, color.RGBA{R: uint8(20 + i*20), G: uint8(x * 20), B: uint8(y * 20), A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		entries["assets/"+name+".png"] = buf.String()
	}
	delete(entries, "assets/background.webp")
	entries["LICENSE.txt"] = "Synthetic test fixture"
	blob := archive(t, entries)
	manager := Manager{Root: t.TempDir()}
	pack, err := manager.Install(blob)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := manager.Lookup(pack.ID)
	if err != nil || !reflect.DeepEqual(pack, loaded) {
		t.Fatalf("reload: %v", err)
	}
	if pack.Night == nil || pack.Night.From != "18:00" || pack.Night.Until != "07:00" || !pack.Night.DuringQuietTime {
		t.Fatal("missing Classic rule")
	}
	paths := imagePaths(pack.Assets.ThemeImages, pack.Night)
	if len(paths) != 8 {
		t.Fatalf("expected 8 day/night images, got %v", paths)
	}
	for _, name := range paths {
		if _, err := manager.Asset(pack.ID, name); err != nil {
			t.Fatal(name, err)
		}
	}
	if _, err := manager.Asset(pack.ID, "LICENSE.txt"); err == nil {
		t.Fatal("unreferenced file exposed")
	}
	draft, err := ImportDesignerTheme(blob)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := ExportDesignerTheme(draft)
	if err != nil {
		t.Fatal(err)
	}
	roundtrip, err := Inspect(rebuilt)
	if err != nil || !reflect.DeepEqual(roundtrip.Night, pack.Night) || roundtrip.Assets != pack.Assets {
		t.Fatalf("designer round trip: %v", err)
	}
}

func TestRejectInvalidNightVariant(t *testing.T) {
	for name, rule := range map[string]string{
		"time":       `{"from":"24:00","until":"07:00"}`,
		"ambiguous":  `{"from":"07:00","until":"07:00"}`,
		"incomplete": `{"from":"18:00"}`,
		"external":   `{"from":"18:00","until":"07:00","assets":{"background":"https://example.org/bg.png"}}`,
		"missing":    `{"from":"18:00","until":"07:00","assets":{"mascotAwake":"assets/missing.webp"}}`,
		"palette":    `{"from":"18:00","until":"07:00","tokens":{"bg":"tomato"}}`,
		"behavior":   `{"from":"18:00","until":"07:00","tokens":{"font":"custom"}}`,
		"code":       `{"from":"18:00","until":"07:00","onEnter":"script"}`,
	} {
		t.Run(name, func(t *testing.T) {
			entries := validEntries()
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(theme), &fields); err != nil {
				t.Fatal(err)
			}
			fields["night"] = json.RawMessage(rule)
			raw, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			entries["theme.json"] = string(raw)
			if _, err := Inspect(archive(t, entries)); err == nil {
				t.Fatal("invalid night accepted")
			}
		})
	}
}
