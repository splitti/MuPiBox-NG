package themepacks

import (
	"bytes"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func designerFixture() DesignerExportRequest {
	return DesignerExportRequest{
		ID: "community.designer-test", Name: "Designer Test",
		Extends: "modern-dark", Version: "1.0.0",
		Tokens: map[string]any{"bg": "#101820", "text": "#EDF9FF", "accent": "#44CDEE", "font": "DejaVu Sans"},
		Components: map[string]map[string]any{
			"navigation.bar":  {"gap": float64(12), "titleSize": float64(20)},
			"media.coverflow": {"tiltDegrees": float64(45), "overlap": float64(.4)},
			"media.list":      {"spacing": float64(11), "rowHeight": float64(98)},
		},
		Decorations: []Decoration{{
			Type: "ellipse", X: 120, Y: 80, Width: 100, Height: 100,
			Color: "#EDF9FF", Opacity: func() *float64 { v := 0.2; return &v }(),
		}},
	}
}

func TestDesignerExportRoundtrip(t *testing.T) {
	fixture := designerFixture()
	blob, err := ExportDesignerTheme(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(blob, []byte("PK")) {
		t.Fatal("invalid ZIP signature")
	}
	theme, err := Inspect(blob)
	if err != nil {
		t.Fatal(err)
	}
	if theme.ID != fixture.ID || theme.Tokens["navigationBarGap"] != float64(12) ||
		theme.Tokens["mediaListRowHeight"] != float64(98) || len(theme.Decorations) != 1 {
		t.Fatalf("designer theme mismatch: %+v", theme)
	}
	imported, err := ImportDesignerTheme(blob)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Name != fixture.Name || imported.Components["media.coverflow"]["tiltDegrees"] != float64(45) {
		t.Fatalf("invalid draft import: %+v", imported)
	}
	if imported.License != "" {
		t.Fatal("invented license")
	}
	again, err := ExportDesignerTheme(imported)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Inspect(again); err != nil {
		t.Fatal(err)
	}
}

func TestImportSyntheticSDKFixtureAndReexport(t *testing.T) {
	blob, err := os.ReadFile("testdata-sternenreise.mupitheme")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := ImportDesignerTheme(blob)
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Decorations) != 3 || len(draft.Icons) != 4 || draft.Files[draft.Icons["player.play"]] == "" ||
		draft.Visuals["home.card"].BottomRight == nil || *draft.Visuals["home.card"].BottomRight != 22 {
		t.Fatalf("sample assets not imported: decorations=%d icons=%d files=%d", len(draft.Decorations), len(draft.Icons), len(draft.Files))
	}
	if draft.Components["home.card"]["coverFit"] != "crop" || draft.Components["home.card"]["clipCover"] != true ||
		draft.Components["home.card"]["coverInset"] != float64(0) {
		t.Fatalf("cover controls lost on import: %+v", draft.Components["home.card"])
	}
	if draft.ID != "community.sternenreise" || draft.Components["media.list"]["rowHeight"] != float64(94) ||
		draft.ColorAlphas["card"] != 0.68 || draft.Visuals["home.card"].BorderOpacity == nil ||
		*draft.Visuals["home.card"].BorderOpacity != 0.65 {
		t.Fatal("sample metadata or layout lost")
	}
	reexported, err := ExportDesignerTheme(draft)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := Inspect(reexported)
	if err != nil {
		t.Fatal(err)
	}
	if valid.ID != draft.ID || len(valid.Icons) != 4 {
		t.Fatal("reexport lost icon slots")
	}
}

func TestDesignerExportRejectsUntrustedAssets(t *testing.T) {
	validPNG := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 0}
	b64 := base64.StdEncoding.EncodeToString(validPNG)
	for name, mutate := range map[string]func(*DesignerExportRequest){
		"traversal": func(x *DesignerExportRequest) {
			x.Assets.Background = "../danger.png"
			x.Files = map[string]string{"../danger.png": b64}
		},
		"foreign-link": func(x *DesignerExportRequest) { x.Assets.Background = "https://attacker/image.png" },
		"unreferenced": func(x *DesignerExportRequest) { x.Files = map[string]string{"assets/evil.png": b64} },
		"invalid-data": func(x *DesignerExportRequest) {
			x.Assets.Background = "assets/a.png"
			x.Files = map[string]string{"assets/a.png": "d3Jvbmc="}
		},
		"executable": func(x *DesignerExportRequest) {
			x.Assets.Background = "assets/evil.qml"
			x.Files = map[string]string{"assets/evil.qml": b64}
		},
		"unknown-slot": func(x *DesignerExportRequest) {
			x.Icons = map[string]string{"system.power": "assets/icon.png"}
			x.Files = map[string]string{"assets/icon.png": b64}
		},
		"oversized": func(x *DesignerExportRequest) {
			x.Files = map[string]string{"assets/image.png": strings.Repeat("A", 6<<20)}
			x.Assets.Background = "assets/image.png"
		},
		"embedded-font":  func(x *DesignerExportRequest) { x.Assets.Font = "assets/unknown.ttf" },
		"invalid-layout": func(x *DesignerExportRequest) { x.Components["media.list"]["rowHeight"] = float64(35) },
	} {
		t.Run(name, func(t *testing.T) {
			fixture := designerFixture()
			mutate(&fixture)
			if _, err := ExportDesignerTheme(fixture); err == nil {
				t.Fatal("unsafe designer package accepted")
			}
		})
	}
}

func TestDesignerImportRejectsGarbage(t *testing.T) {
	if _, err := ImportDesignerTheme([]byte("not a zip")); err == nil {
		t.Fatal("garbage accepted")
	}
}
