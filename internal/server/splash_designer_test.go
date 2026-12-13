package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

func TestSplashDesignerConfigValidation(t *testing.T) {
	config := defaultSplashDesignerConfig()
	if err := validateSplashDesignerConfig(config); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if len(config.Texts) != 3 {
		t.Fatalf("default text slots=%d, want 3", len(config.Texts))
	}

	config.Texts[0].Font = "not-a-font"
	if err := validateSplashDesignerConfig(config); err == nil {
		t.Fatal("unknown font should be rejected")
	}

	config = defaultSplashDesignerConfig()
	config.Background = splashDesignerBackground{Source: "template", TemplateID: "not-a-template"}
	if err := validateSplashDesignerConfig(config); err == nil {
		t.Fatal("unknown template should be rejected")
	}
}

func TestSplashDesignerRoundTrip(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		Theme:   "space",
	})); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	assetsDir := t.TempDir()
	api := &API{
		Store:           db,
		Player:          testPlayer(t),
		SplashStateDir:  stateDir,
		SplashAssetsDir: assetsDir,
	}
	handler := api.Handler()

	config := defaultSplashDesignerConfig()
	config.Background = splashDesignerBackground{Source: "template", TemplateID: "dino"}
	config.Texts[0].Text = "Sample"
	config.Texts[0].X = 315
	config.Texts[0].Y = 123
	config.Texts[1].Enabled = true
	config.Texts[1].Text = "Meine MuPiBox"
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}

	put := ttsRequest(t, handler, http.MethodPut, "/api/admin/splash/designer", string(raw))
	if put.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", put.Code, put.Body.String())
	}
	if _, err := os.Stat(filepath.Join(stateDir, "splash-designer.json")); err != nil {
		t.Fatalf("designer state not persisted: %v", err)
	}

	get := ttsRequest(t, handler, http.MethodGet, "/api/admin/splash/designer", "")
	if get.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", get.Code, get.Body.String())
	}
	var payload splashDesignerResponse
	if err := json.Unmarshal(get.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.CurrentTheme != "space" {
		t.Fatalf("current_theme=%q, want space", payload.CurrentTheme)
	}
	if payload.Config.Background.TemplateID != "dino" {
		t.Fatalf("template=%q, want dino", payload.Config.Background.TemplateID)
	}
	if payload.Config.Texts[0].Text != "Sample" || payload.Config.Texts[0].X != 315 || payload.Config.Texts[0].Y != 123 {
		t.Fatalf("text did not round-trip: %#v", payload.Config.Texts[0])
	}
	if len(payload.Templates) < 10 {
		t.Fatalf("templates=%d, expected built-in theme gallery", len(payload.Templates))
	}
	if len(payload.Fonts) < 5 {
		t.Fatalf("fonts=%d, expected bundled font selection", len(payload.Fonts))
	}

	reset := ttsRequest(t, handler, http.MethodDelete, "/api/admin/splash/designer", "")
	if reset.Code != http.StatusOK {
		t.Fatalf("DELETE status=%d body=%s", reset.Code, reset.Body.String())
	}
	if _, err := os.Stat(filepath.Join(stateDir, "splash-designer.json")); !os.IsNotExist(err) {
		t.Fatalf("designer state should be removed, err=%v", err)
	}
}

func TestSplashDesignerRejectsUploadWithoutBackground(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	})); err != nil {
		t.Fatal(err)
	}
	api := &API{
		Store:           db,
		Player:          testPlayer(t),
		SplashStateDir:  t.TempDir(),
		SplashAssetsDir: t.TempDir(),
	}
	config := defaultSplashDesignerConfig()
	config.Background.Source = "upload"
	raw, _ := json.Marshal(config)
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/splash/designer", string(raw))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
func TestSplashDesignerBackgroundUpload(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	})); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	api := &API{
		Store:           db,
		Player:          testPlayer(t),
		SplashStateDir:  stateDir,
		SplashAssetsDir: t.TempDir(),
	}

	img := image.NewRGBA(image.Rect(0, 0, 800, 480))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("background", "background.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(encoded.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/admin/splash/designer/background", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status=%d body=%s", rec.Code, rec.Body.String())
	}

	backgroundPath := filepath.Join(stateDir, "splash-designer-background.jpg")
	if _, err := os.Stat(backgroundPath); err != nil {
		t.Fatalf("background not persisted: %v", err)
	}
	config, err := api.loadSplashDesignerConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Background.Source != "upload" {
		t.Fatalf("background source=%q, want upload", config.Background.Source)
	}

	get := httptest.NewRecorder()
	api.Handler().ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/admin/splash/designer/background", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET background status=%d body=%s", get.Code, get.Body.String())
	}
	if got := get.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("content-type=%q, want image/jpeg", got)
	}
}

func TestSplashDesignerDiscoversBackgroundLibrary(t *testing.T) {
	assetsDir := t.TempDir()
	backgrounds := filepath.Join(assetsDir, "backgrounds")
	if err := os.MkdirAll(backgrounds, 0755); err != nil {
		t.Fatal(err)
	}
	for name := range map[string]bool{
		"penguin-family.jpg": true,
		"rocket-galaxy.png":  true,
		"ignore.txt":         true,
	} {
		if err := os.WriteFile(filepath.Join(backgrounds, name), []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	api := &API{SplashStateDir: t.TempDir(), SplashAssetsDir: assetsDir}
	templates, paths := api.splashDesignerGalleryTemplates()
	if len(templates) != 2 {
		t.Fatalf("gallery templates=%d, want 2: %#v", len(templates), templates)
	}
	if templates[0].Name != "Penguin Family" || templates[1].Name != "Rocket Galaxy" {
		t.Fatalf("unexpected gallery names/order: %#v", templates)
	}
	for _, template := range templates {
		if template.ID == "" || template.URL != "/api/admin/splash/template/"+template.ID {
			t.Fatalf("invalid gallery template: %#v", template)
		}
		path, ok := paths[template.ID]
		if !ok {
			t.Fatalf("missing path for %q", template.ID)
		}
		if resolved, ok := api.splashDesignerTemplatePath(template.ID); !ok || resolved != path {
			t.Fatalf("template path %q: got %q ok=%v, want %q", template.ID, resolved, ok, path)
		}
	}

	config := defaultSplashDesignerConfig()
	config.Background = splashDesignerBackground{Source: "template", TemplateID: templates[0].ID}
	if err := api.saveSplashDesignerConfig(config); err != nil {
		t.Fatalf("save gallery template: %v", err)
	}
}

func TestSplashDesignerFontCatalogIncludesScriptFonts(t *testing.T) {
	for _, id := range []string{"caveat", "dancing-script", "great-vibes", "pacifico", "almendra", "sniglet"} {
		if family, file, ok := splashDesignerFontByID(id); !ok || family == "" || file == "" {
			t.Fatalf("font %q missing from splash designer: family=%q file=%q ok=%v", id, family, file, ok)
		}
	}
	if len(splashDesignerFonts) < 17 {
		t.Fatalf("font catalog=%d, want at least 17 choices", len(splashDesignerFonts))
	}
}
func TestApplicationBackgroundLibraryAndCustomUpload(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
		Theme:   "modern-dark",
	}))
	if err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	assetsDir := t.TempDir()
	backgroundsDir := filepath.Join(assetsDir, "backgrounds")
	if err := os.MkdirAll(backgroundsDir, 0755); err != nil {
		t.Fatal(err)
	}
	galleryPath := filepath.Join(backgroundsDir, "penguin-family.jpg")
	galleryFile, err := os.Create(galleryPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(galleryFile, image.NewRGBA(image.Rect(0, 0, 800, 480)), &jpeg.Options{Quality: 85}); err != nil {
		_ = galleryFile.Close()
		t.Fatal(err)
	}
	if err := galleryFile.Close(); err != nil {
		t.Fatal(err)
	}

	api := &API{
		Store:           db,
		Player:          testPlayer(t),
		SplashStateDir:  stateDir,
		SplashAssetsDir: assetsDir,
	}
	handler := api.Handler()

	list := ttsRequest(t, handler, http.MethodGet, "/api/admin/backgrounds", "")
	if list.Code != http.StatusOK {
		t.Fatalf("background list status=%d body=%s", list.Code, list.Body.String())
	}
	var payload appBackgroundResponse
	if err := json.Unmarshal(list.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Backgrounds) != 1 || payload.Backgrounds[0].Name != "Penguin Family" {
		t.Fatalf("unexpected background payload: %#v", payload)
	}
	backgroundID := payload.Backgrounds[0].ID

	// The WebEngine touch runner needs this same theme wallpaper over HTTP,
	// but no other file in the QML asset tree may be exposed.
	if err := os.MkdirAll(filepath.Join(assetsDir, "backgrounds"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "backgrounds", "piratenbucht.png"), []byte("theme-test"), 0o644); err != nil {
		t.Fatal(err)
	}
	theme := ttsRequest(t, handler, http.MethodGet, "/api/background/theme/piratenbucht.png", "")
	if theme.Code != http.StatusOK || theme.Body.String() != "theme-test" {
		t.Fatalf("theme wallpaper status=%d body=%q", theme.Code, theme.Body.String())
	}
	unapproved := ttsRequest(t, handler, http.MethodGet, "/api/background/theme/private.png", "")
	if unapproved.Code != http.StatusNotFound {
		t.Fatalf("unapproved theme asset status=%d", unapproved.Code)
	}

	public := ttsRequest(t, handler, http.MethodGet, "/api/background/"+backgroundID, "")
	if public.Code != http.StatusOK {
		t.Fatalf("public gallery background status=%d body=%s", public.Code, public.Body.String())
	}

	settings.Display.AppBackgroundSource = "library"
	settings.Display.AppBackgroundID = backgroundID
	settings.Display.AppBackgroundAdjustment = -25
	raw, _ := json.Marshal(settings)
	saveLibrary := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(raw))
	if saveLibrary.Code != http.StatusOK {
		t.Fatalf("save library background status=%d body=%s", saveLibrary.Code, saveLibrary.Body.String())
	}

	img := image.NewRGBA(image.Rect(0, 0, 1000, 600))
	img.Set(0, 0, color.RGBA{R: 40, G: 80, B: 120, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	var uploadBody bytes.Buffer
	writer := multipart.NewWriter(&uploadBody)
	part, err := writer.CreateFormFile("background", "family.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(encoded.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/admin/background/custom", &uploadBody)
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	uploadRec := httptest.NewRecorder()
	handler.ServeHTTP(uploadRec, uploadReq)
	if uploadRec.Code != http.StatusOK {
		t.Fatalf("custom upload status=%d body=%s", uploadRec.Code, uploadRec.Body.String())
	}
	if api.appBackgroundRevision() == "" {
		t.Fatal("custom background revision should be populated")
	}
	customGet := ttsRequest(t, handler, http.MethodGet, "/api/background/custom", "")
	if customGet.Code != http.StatusOK {
		t.Fatalf("custom background GET status=%d body=%s", customGet.Code, customGet.Body.String())
	}

	settings, _, err = db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Display.AppBackgroundSource = "custom"
	settings.Display.AppBackgroundID = ""
	raw, _ = json.Marshal(settings)
	saveCustom := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(raw))
	if saveCustom.Code != http.StatusOK {
		t.Fatalf("save custom background status=%d body=%s", saveCustom.Code, saveCustom.Body.String())
	}

	remove := ttsRequest(t, handler, http.MethodDelete, "/api/admin/background/custom", "")
	if remove.Code != http.StatusOK {
		t.Fatalf("remove custom background status=%d body=%s", remove.Code, remove.Body.String())
	}
	settings, _, err = db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.Display.AppBackgroundSource != "theme" {
		t.Fatalf("removing active custom background should fall back to theme, got %q", settings.Display.AppBackgroundSource)
	}
}

func TestDesignerSplashUploadPersistsDesignerMode(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80, SplashMode: "theme"},
		Theme:   "modern-dark",
	})); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	assetsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(assetsDir, "mupibox-startscreen.jpg"), []byte("fallback"), 0644); err != nil {
		t.Fatal(err)
	}
	api := &API{
		Store:           db,
		Player:          testPlayer(t),
		SplashStateDir:  stateDir,
		SplashAssetsDir: assetsDir,
	}

	img := image.NewRGBA(image.Rect(0, 0, 800, 480))
	img.Set(0, 0, color.RGBA{R: 120, G: 40, B: 80, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("splash", "designer.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(encoded.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("mode", "designer"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/admin/splash/custom", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("designer splash upload status=%d body=%s", rec.Code, rec.Body.String())
	}

	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings: ok=%v err=%v", ok, err)
	}
	if settings.Display.SplashMode != "designer" {
		t.Fatalf("stored splash mode=%q, want designer", settings.Display.SplashMode)
	}
	status, err := api.currentSplashStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Mode != "designer" || status.Effective != "designer" {
		t.Fatalf("designer status=%#v", status)
	}
	if target, err := os.Readlink(filepath.Join(stateDir, "boot-splash.jpg")); err != nil {
		t.Fatalf("boot splash symlink missing: %v", err)
	} else if target != filepath.Join(stateDir, "custom-splash.jpg") {
		t.Fatalf("boot splash target=%q, want custom splash", target)
	}
}
