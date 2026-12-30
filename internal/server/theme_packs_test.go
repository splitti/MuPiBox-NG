package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"mupibox/internal/store"
	"mupibox/internal/themepacks"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func exampleThemePack(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	files := map[string]string{
		"manifest.json":      `{"apiVersion":"1","kind":"theme","id":"community.test-theme","name":"Sample Theme","version":"1.0.0","extends":"modern-dark","theme":"theme.json","preview":"assets/preview.png"}`,
		"theme.json":         `{"tokens":{"bg":"#123456","accent":"#ABCDEF"},"assets":{"background":"assets/home.webp"},"decorations":[{"type":"image","x":40,"y":40,"width":80,"height":80,"asset":"assets/glow.png"}],"icons":{"player.play":"assets/play.png"}}`,
		"assets/preview.png": "PNG sample", "assets/home.webp": "WEBP sample", "assets/glow.png": "PNG decoration", "assets/play.png": "play icon",
	}
	for name, s := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestCommunityThemeAdminLifecycle(t *testing.T) {
	t.Setenv("MUPIBOX_THEMES_DIR", t.TempDir())
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark"})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	call := func(method, url string, data []byte, cookie *http.Cookie, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, bytes.NewReader(data))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	pkg := exampleThemePack(t)
	if r := call("POST", "/api/admin/themes/inspect", pkg, nil, "application/octet-stream"); r.Code != 409 {
		t.Fatalf("inspect without password %d", r.Code)
	}
	if r := call("GET", "/api/themes/community.test-theme", nil, nil, ""); r.Code != 404 {
		t.Fatalf("unknown public theme %d", r.Code)
	}
	if r := call("PUT", "/api/admin/password", []byte(`{"current_password":"","new_password":"secure-admin-pass1"}`), nil, "application/json"); r.Code != 200 {
		t.Fatalf("password %d %s", r.Code, r.Body)
	}
	if r := call("GET", "/api/admin/themes", nil, nil, ""); r.Code != 401 {
		t.Fatalf("unauthenticated list %d", r.Code)
	}
	r := call("POST", "/api/admin/login", []byte(`{"password":"secure-admin-pass1"}`), nil, "application/json")
	if r.Code != 200 {
		t.Fatalf("login %d %s", r.Code, r.Body)
	}
	var cookie *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing admin cookie")
	}
	exportCustom := settings.CustomTheme
	exportCustom.Accent = "#44CCEE"
	exportInput, _ := json.Marshal(map[string]any{
		"id": "community.exported", "name": "Exportiertes Theme",
		"custom_theme": exportCustom,
	})
	if r = call("POST", "/api/admin/themes/custom/export", exportInput, cookie, "application/json"); r.Code != 200 {
		t.Fatalf("export: %d %s", r.Code, r.Body)
	}
	if disposition := r.Header().Get("Content-Disposition"); !strings.Contains(disposition, "community.exported.mupitheme") {
		t.Fatalf("export filename missing: %s", disposition)
	}
	exported, exportErr := themepacks.Inspect(r.Body.Bytes())
	if exportErr != nil || exported.Tokens["accent"] != "#44CCEE" {
		t.Fatalf("invalid exported theme: %v, %#v", exportErr, exported.Tokens)
	}
	if r = call("POST", "/api/admin/themes/custom/export", []byte(`{"id":"../evil","name":"x"}`), cookie, "application/json"); r.Code != 400 {
		t.Fatalf("unsafe export accepted: %d %s", r.Code, r.Body)
	}
	// The graphical editor must also support an entire safe theme roundtrip:
	// import the synthetic SDK fixture, change a token, export as a new archive.
	designerInput, readErr := os.ReadFile("../themepacks/testdata-sternenreise.mupitheme")
	if readErr != nil {
		t.Fatal(readErr)
	}
	if r = call("POST", "/api/admin/themes/designer/import", designerInput, nil, "application/octet-stream"); r.Code != 401 {
		t.Fatalf("unauthenticated designer import allowed: %d", r.Code)
	}
	if r = call("POST", "/api/admin/themes/designer/import", designerInput, cookie, "application/octet-stream"); r.Code != 200 {
		t.Fatalf("designer import: %d %s", r.Code, r.Body)
	}
	var draft themepacks.DesignerExportRequest
	if err = json.Unmarshal(r.Body.Bytes(), &draft); err != nil {
		t.Fatal(err)
	}
	if draft.ID != "community.sternenreise" || len(draft.Icons) != 4 || len(draft.Decorations) != 3 ||
		draft.Visuals["home.card"].TopLeft == nil || *draft.Visuals["home.card"].TopLeft != 0 {
		t.Fatalf("designer import lost theme properties: %#v", draft)
	}
	draft.ID = "community.designer-regression"
	draft.Tokens["accent"] = "#55CCEE"
	designerJSON, _ := json.Marshal(draft)
	if r = call("POST", "/api/admin/themes/designer/export", designerJSON, nil, "application/json"); r.Code != 401 {
		t.Fatalf("unauthenticated designer export allowed: %d", r.Code)
	}
	if r = call("POST", "/api/admin/themes/designer/export", designerJSON, cookie, "application/json"); r.Code != 200 {
		t.Fatalf("designer export: %d %s", r.Code, r.Body)
	}
	checked, checkErr := themepacks.Inspect(r.Body.Bytes())
	if checkErr != nil || checked.ID != draft.ID || checked.Tokens["accent"] != "#55CCEE" {
		t.Fatalf("designer re-export corrupted: err %v id %s accent %v", checkErr, checked.ID, checked.Tokens["accent"])
	}
	if r = call("POST", "/api/admin/themes/designer/export", []byte(`{"id":"community.danger","name":"Unsafe","extends":"modern-dark","files":{"assets/payload.png":"AAAA"}}`), cookie, "application/json"); r.Code != 400 {
		t.Fatalf("unsafe designer payload accepted: %d", r.Code)
	}

	if r = call("POST", "/api/admin/themes/inspect", pkg, cookie, "application/octet-stream"); r.Code != 200 {
		t.Fatalf("inspect %d %s", r.Code, r.Body)
	}
	var form bytes.Buffer
	multi := multipart.NewWriter(&form)
	f, err := multi.CreateFormFile("package", "sample.mupitheme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(pkg); err != nil {
		t.Fatal(err)
	}
	if err := multi.Close(); err != nil {
		t.Fatal(err)
	}
	if r = call("POST", "/api/admin/themes/install", form.Bytes(), cookie, multi.FormDataContentType()); r.Code != 201 {
		t.Fatalf("install %d %s", r.Code, r.Body)
	}
	if r = call("GET", "/api/themes/community.test-theme", nil, nil, ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"bg":"#123456"`) {
		t.Fatalf("public theme %d %s", r.Code, r.Body)
	}
	if r = call("GET", "/api/themes/community.test-theme/assets/assets/home.webp", nil, nil, ""); r.Code != 200 {
		t.Fatalf("asset %d", r.Code)
	}
	if r = call("GET", "/api/themes/community.test-theme/assets/assets/glow.png", nil, nil, ""); r.Code != 200 {
		t.Fatalf("decorative image not served: %d", r.Code)
	}
	if r = call("GET", "/api/themes/community.test-theme/assets/assets/play.png", nil, nil, ""); r.Code != 200 {
		t.Fatalf("declared icon not served: %d", r.Code)
	}
	if r = call("GET", "/api/themes/community.test-theme/assets/theme.json", nil, nil, ""); r.Code != 404 {
		t.Fatalf("theme JSON file publicly served %d", r.Code)
	}
	settings.Theme = "community.test-theme"
	payload, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if r = call("PUT", "/api/admin/settings", payload, cookie, "application/json"); r.Code != 200 {
		t.Fatalf("select theme %d %s", r.Code, r.Body)
	}
	if r = call("DELETE", "/api/admin/themes/community.test-theme", nil, cookie, ""); r.Code != 409 {
		t.Fatalf("active theme removed %d %s", r.Code, r.Body)
	}
	settings.Theme = "community.missing"
	payload, _ = json.Marshal(settings)
	if r = call("PUT", "/api/admin/settings", payload, cookie, "application/json"); r.Code != 400 {
		t.Fatalf("missing theme accepted %d %s", r.Code, r.Body)
	}
	settings.Theme = "modern-dark"
	night := store.ThemeNightSettings{Mode: "auto", From: "19:00", Until: "07:00", DuringQuietTime: true}
	used := night
	used.NightTheme = "community.test-theme"
	own := night
	own.NightTheme = "ocean"
	// Built-in themes use a dotted key, which older versions accept too.
	settings.ThemeNightOverrides = map[string]store.ThemeNightSettings{"builtin.modern-dark": used, "community.test-theme": own}
	payload, _ = json.Marshal(settings)
	if r = call("PUT", "/api/admin/settings", payload, cookie, "application/json"); r.Code != 200 {
		t.Fatalf("night theme %d %s", r.Code, r.Body)
	}
	if r = call("DELETE", "/api/admin/themes/community.test-theme", nil, cookie, ""); r.Code != 409 {
		t.Fatalf("night theme of another theme removed %d %s", r.Code, r.Body)
	}
	used.NightTheme = "rainbow"
	settings.ThemeNightOverrides["builtin.modern-dark"] = used
	payload, _ = json.Marshal(settings)
	if r = call("PUT", "/api/admin/settings", payload, cookie, "application/json"); r.Code != 200 {
		t.Fatalf("reset theme %d %s", r.Code, r.Body)
	}
	if r = call("DELETE", "/api/admin/themes/community.test-theme", nil, cookie, ""); r.Code != 204 {
		t.Fatalf("delete %d %s", r.Code, r.Body)
	}
	saved, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := saved.ThemeNightOverrides["community.test-theme"]; kept || saved.ThemeNightOverrides["builtin.modern-dark"].NightTheme != "rainbow" {
		t.Fatalf("day/night rules after removal: %v", saved.ThemeNightOverrides)
	}
}
