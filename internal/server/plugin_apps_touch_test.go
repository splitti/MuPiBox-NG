package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestPluginTouchLocalSessionAndSandbox(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	pkg := examplePluginPayload(t)
	app, err := manager.Install(pkg, []string{"storage", "controller"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	call := func(method, url, body, remote, host, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, bytes.NewBufferString(body))
		r.RemoteAddr = remote
		r.Host = host
		if token != "" {
			r.Header.Set("X-MuPiBox-Touch-Session", token)
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
		return recorder
	}
	local, host := "127.0.0.1:12345", "127.0.0.1:8090"
	outside := "192.168.249.51:44444"
	if r := call("GET", "/api/plugin-apps/touch/apps", "", outside, host, ""); r.Code != 403 {
		t.Fatalf("LAN saw native app list: %d", r.Code)
	}
	if r := call("GET", "/plugin-apps/touch?id="+app.ID, "", outside, host, ""); r.Code != 403 {
		t.Fatalf("LAN minted touch token: %d", r.Code)
	}
	if r := call("GET", "/api/plugin-apps/touch/apps", "", local, "mupibox.example.org", ""); r.Code != 403 {
		t.Fatalf("foreign Host bypass: %d", r.Code)
	}
	r := call("GET", "/api/plugin-apps/touch/apps", "", local, host, "")
	if r.Code != 200 || !strings.Contains(r.Body.String(), app.ID) {
		t.Fatalf("local list: %d %s", r.Code, r.Body.String())
	}
	// The local host receives the validated display declaration, without
	// adding a permission or changing the session boundary.
	if !strings.Contains(r.Body.String(), `"display":{`) {
		t.Fatalf("touch list missing display declaration: %s", r.Body.String())
	}
	// Cover metadata is available even for older packages without the optional
	// raster cover field, so the frontend can use its category illustration.
	if !strings.Contains(r.Body.String(), `"cover":""`) {
		t.Fatalf("touch app list lost cover metadata: %s", r.Body.String())
	}
	r = call("GET", "/plugin-apps/touch?id="+app.ID, "", local, host, "")
	if r.Code != 200 {
		t.Fatalf("local touch runner: %d %s", r.Code, r.Body.String())
	}
	// The trusted touch document itself must not cover the theme. Previously
	// only body became transparent; the HTML root kept a #101e36 viewport
	// background so every sandboxed transparent game still looked opaque.
	if !strings.Contains(r.Body.String(), `<html lang="de" data-background="system">`) ||
		!strings.Contains(r.Body.String(), `html[data-background="system"],body[data-background="system"]{background:transparent}`) {
		t.Fatal("system wallpaper covered by trusted runner HTML viewport")
	}
	if !strings.Contains(r.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
		!strings.Contains(r.Body.String(), `sandbox="allow-scripts"`) ||
		strings.Contains(r.Body.String(), "allow-same-origin") {
		t.Fatal("touch page sandbox insufficient")
	}
	// A root background in the browser's sandboxed iframe is necessary:
	// even a transparent HTML/body may still have an opaque Chromium canvas.
	// The trusted runner forwards only an approved local wallpaper asset.
	runnerScript := call("GET", "/plugin-apps/touch/runner.js", "", local, host, "")
	if !strings.Contains(runnerScript.Body.String(), "mupi_wallpaper=") {
		t.Fatal("touch runner does not pass wallpaper to sandboxed child")
	}
	assetURL := "/api/plugin-apps/assets/" + app.ID + "/index.html"
	wallpaperQuery := "?mupi_wallpaper=%2Fapi%2Fbackground%2Ftheme%2Fneon-grid-red.png&mupi_adjust=-25"
	assetResponse := call("GET", assetURL+wallpaperQuery, "", local, host, "")
	if assetResponse.Code != 200 ||
		!strings.Contains(assetResponse.Body.String(), `data-mupibox-system-wallpaper="true"`) ||
		!strings.Contains(assetResponse.Body.String(), `rgba(0,0,0,0.25)`) ||
		!strings.Contains(assetResponse.Body.String(), `background-size:cover!important`) ||
		!strings.Contains(assetResponse.Header().Get("Content-Security-Policy"), "http://127.0.0.1:8090/api/background/theme/neon-grid-red.png") ||
		!strings.Contains(assetResponse.Header().Get("Content-Security-Policy"), "sandbox allow-scripts") ||
		strings.Contains(assetResponse.Header().Get("Content-Security-Policy"), "allow-same-origin") {
		t.Fatalf("sandboxed wallpaper not applied safely: status=%d csp=%s body=%s", assetResponse.Code, assetResponse.Header().Get("Content-Security-Policy"), assetResponse.Body.String())
	}
	for _, invalid := range []string{
		"?mupi_wallpaper=https%3A%2F%2Fevil.example%2Fwallpaper.png",
		"?mupi_wallpaper=%2Fapi%2Fadmin%2Fsettings",
		"?mupi_wallpaper=%2Fapi%2Fbackground%2Ftheme%2F..%2Fadmin.png",
		"?mupi_wallpaper=%2Fapi%2Fthemes%2Fcommunity.demo%2Fassets%2Fassets%2F..%2F..%2F..%2F..%2Fadmin.png",
	} {
		res := call("GET", assetURL+invalid, "", local, host, "")
		if res.Code != 200 || strings.Contains(res.Body.String(), `data-mupibox-system-wallpaper="true"`) {
			t.Fatalf("unsafe wallpaper accepted %s: %d", invalid, res.Code)
		}
	}
	remoteWallpaper := call("GET", assetURL+wallpaperQuery, "", outside, host, "")
	if remoteWallpaper.Code != 200 && remoteWallpaper.Code != 403 {
		t.Fatalf("unexpected remote result: %d", remoteWallpaper.Code)
	}
	if strings.Contains(remoteWallpaper.Body.String(), `data-mupibox-system-wallpaper="true"`) {
		t.Fatal("remote plugin asset request injected local wallpaper")
	}
	// An application explicitly choosing its own background must never be
	// overridden by the system wallpaper, even if a URL is supplied.
	appSettings, err := manager.Settings(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	appSettings.Background = "app"
	if _, err := manager.SetSettings(app.ID, appSettings); err != nil {
		t.Fatal(err)
	}
	appModeAsset := call("GET", assetURL+wallpaperQuery, "", local, host, "")
	if appModeAsset.Code != 200 || strings.Contains(appModeAsset.Body.String(), `data-mupibox-system-wallpaper="true"`) ||
		strings.Contains(appModeAsset.Header().Get("Content-Security-Policy"), "api/background/theme/") {
		t.Fatal("explicit app background overridden by system wallpaper")
	}
	appSettings.Background = "system"
	if _, err := manager.SetSettings(app.ID, appSettings); err != nil {
		t.Fatal(err)
	}
	tokenMatch := regexp.MustCompile(`data-token="([0-9a-f]{64})"`).FindStringSubmatch(r.Body.String())
	if len(tokenMatch) != 2 {
		t.Fatalf("no opaque touch session in %s", r.Body.String())
	}
	token := tokenMatch[1]
	bridgeURL := "/api/plugin-apps/touch/" + app.ID + "/bridge"
	input := `{"method":"storage.set","payload":{"key":"touch-score","value":77}}`
	if rec := call("POST", bridgeURL, input, local, host, ""); rec.Code != 403 {
		t.Fatalf("bridge without token: %d", rec.Code)
	}
	if rec := call("POST", bridgeURL, input, outside, host, token); rec.Code != 403 {
		t.Fatalf("LAN bridge with token: %d", rec.Code)
	}
	if rec := call("POST", bridgeURL, input, local, host, strings.Repeat("a", 64)); rec.Code != 403 {
		t.Fatalf("wrong token accepted: %d", rec.Code)
	}
	if rec := call("POST", bridgeURL, input, local, host, token); rec.Code != 200 {
		t.Fatalf("tokened bridge: %d %s", rec.Code, rec.Body.String())
	}
	stored, err := manager.StorageGet(app.ID, "touch-score")
	if err != nil || string(stored) != "77" {
		t.Fatalf("storage mismatch: %s err %v", stored, err)
	}
	if rec := call("POST", bridgeURL, `{"method":"admin.shutdown","payload":{}}`, local, host, token); rec.Code != 400 {
		t.Fatalf("privileged bridge allowed: %d", rec.Code)
	}
	// The old SDK package requests only storage + controller. Audio MUST be
	// denied until a replacement package explicitly declares the permission.
	if rec := call("POST", bridgeURL, `{"method":"audio.note","payload":{"note":"C4","volume":0}}`, local, host, token); rec.Code != 403 {
		t.Fatalf("audio without permission: %d %s", rec.Code, rec.Body.String())
	}
	original, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		t.Fatal(err)
	}
	var upgraded bytes.Buffer
	archive := zip.NewWriter(&upgraded)
	for _, f := range original.File {
		reader, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if f.Name == "manifest.json" {
			payload = bytes.ReplaceAll(payload, []byte(`"version":"0.1.0"`), []byte(`"version":"0.1.1"`))
			payload = bytes.ReplaceAll(payload, []byte(`"permissions":["storage","controller"]`), []byte(`"permissions":["storage","controller","audio"]`))
		}
		writer, err := archive.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = writer.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Install(upgraded.Bytes(), []string{"storage", "controller", "audio"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"method":"audio.note","payload":{"note":"C4","volume":0}}`, 200},
		{`{"method":"audio.note","payload":{"note":"Z9","volume":0}}`, 400},
		{`{"method":"audio.note","payload":{"note":"E4","instrument":"unsafe","volume":0}}`, 400},
		{`{"method":"audio.note","payload":{"note":"C4","volume":101}}`, 400},
		{`{"method":"audio.chord","payload":{"notes":[{"note":"C4","instrument":"piano"},{"note":"E4","instrument":"marimba"},{"note":"G4","instrument":"harp"}],"volume":0,"relative":true}}`, 200},
		{`{"method":"audio.chord","payload":{"notes":[],"volume":0}}`, 400},
		{`{"method":"audio.chord","payload":{"notes":[{"note":"C4"},{"note":"D4"},{"note":"E4"},{"note":"F4"},{"note":"G4"}],"volume":0}}`, 400},
		{`{"method":"audio.chord","payload":{"notes":[{"note":"Z9"}],"volume":0}}`, 400},
		{`{"method":"audio.chord","payload":{"notes":[{"note":"C4"}],"volume":101}}`, 400},
	} {
		if rec := call("POST", bridgeURL, tc.body, local, host, token); rec.Code != tc.want {
			t.Fatalf("audio bridge expected %d got %d (%s)", tc.want, rec.Code, rec.Body.String())
		}
	}
	if rec := call("POST", bridgeURL, `{"method":"audio.note","payload":{"note":"C4","volume":0}}`, outside, host, token); rec.Code != 403 {
		t.Fatalf("LAN audio bridge exposed: %d", rec.Code)
	}
	if rec := call("GET", "/api/plugin-apps/touch/"+app.ID+"/controller", "", local, host, token); rec.Code != 200 {
		t.Fatalf("allowed controller: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("GET", "/api/plugin-apps/touch/"+app.ID+"/controller", "", outside, host, token); rec.Code != 403 {
		t.Fatalf("LAN controller: %d", rec.Code)
	}
	if rec := call("GET", "/plugin-apps/touch/runner.js", "", local, host, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "X-MuPiBox-Touch-Session") {
		t.Fatalf("touch JS runner: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("GET", "/plugin-apps/touch/runner.js", "", outside, host, ""); rec.Code != 403 {
		t.Fatalf("LAN runner JS: %d", rec.Code)
	}
	if err := manager.SetEnabled(app.ID, false); err != nil {
		t.Fatal(err)
	}
	if rec := call("POST", bridgeURL, input, local, host, token); rec.Code != 403 {
		t.Fatalf("disabled app bridge: %d", rec.Code)
	}
	if rec := call("GET", "/plugin-apps/touch?id="+app.ID, "", local, host, ""); rec.Code != 404 {
		t.Fatalf("disabled app launched: %d", rec.Code)
	}
	if err := manager.SetEnabled(app.ID, true); err != nil {
		t.Fatal(err)
	}
	exitURL := "/api/plugin-apps/touch/" + app.ID + "/exit"
	if rec := call("POST", exitURL, "", local, host, token); rec.Code != 204 {
		t.Fatalf("exit failed: %d", rec.Code)
	}
	if rec := call("POST", bridgeURL, input, local, host, token); rec.Code != 403 {
		t.Fatalf("revoked token still works: %d", rec.Code)
	}
	expired, err := pluginTouchTokens.new(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	pluginTouchTokens.mu.Lock()
	value := pluginTouchTokens.tokens[expired]
	value.expires = time.Now().Add(-time.Second)
	pluginTouchTokens.tokens[expired] = value
	pluginTouchTokens.mu.Unlock()
	if rec := call("POST", bridgeURL, input, local, host, expired); rec.Code != 403 {
		t.Fatalf("expired touch session still works: %d", rec.Code)
	}
	// Child-storage cannot be invoked via a network-created session or a reused
	// token, and no Admin session is ever minted by the touch endpoint.
	// Keep example JSON shape in sync with browser SDK.
	var list struct {
		Apps []map[string]json.RawMessage `json:"apps"`
	}
	if err := json.Unmarshal(call("GET", "/api/plugin-apps/touch/apps", "", local, host, "").Body.Bytes(), &list); err != nil || len(list.Apps) != 1 {
		t.Fatalf("app list malformed: %+v %v", list, err)
	}
}

func TestPluginAudioNoteRateLimit(t *testing.T) {
	limiter := &pluginNoteLimiter{last: map[string]time.Time{}}
	if !limiter.allow("one") {
		t.Fatal("first note rejected")
	}
	if limiter.allow("one") {
		t.Fatal("back-to-back note flood allowed")
	}
	if !limiter.allow("two") {
		t.Fatal("other app blocked")
	}
	limiter.mu.Lock()
	limiter.last["one"] = time.Now().Add(-minPluginNoteInterval - time.Millisecond)
	limiter.mu.Unlock()
	if !limiter.allow("one") {
		t.Fatal("next valid note rejected")
	}
}

func TestPluginNoteEffectiveVolume(t *testing.T) {
	for _, tc := range []struct{ requested, start, max, want int }{
		{30, 30, 100, 30},
		{70, 30, 100, 30},
		{50, 50, 50, 25},
		{100, 90, 50, 45},
		{0, 70, 90, 0},
		{30, 0, 100, 0},
		{40, 80, 10, 4},
	} {
		got := pluginNoteEffectiveVolume(tc.requested, tc.start, tc.max)
		if got != tc.want {
			t.Errorf("requested=%d startup=%d max=%d got=%d want=%d", tc.requested, tc.start, tc.max, got, tc.want)
		}
	}
}

func TestPluginNoteRelativeVolume(t *testing.T) {
	for _, tc := range []struct{ slider, start, max, want int }{
		{100, 30, 100, 30}, {50, 30, 100, 15}, {0, 30, 100, 0},
		{100, 50, 50, 25}, {70, 50, 50, 18}, {100, 0, 100, 0},
		{100, 90, 100, 90}, {10, 90, 100, 9},
	} {
		got := pluginNoteRelativeVolume(tc.slider, tc.start, tc.max)
		if got != tc.want {
			t.Errorf("slider %d startup %d max %d got %d want %d", tc.slider, tc.start, tc.max, got, tc.want)
		}
	}
}

func TestPluginWallpaperForFrameAllowlist(t *testing.T) {
	for _, test := range []struct {
		input string
		want  string
	}{
		{"/api/background/theme/neon-grid-red.png", "/api/background/theme/neon-grid-red.png"},
		{"/api/background/custom?r=rev-123", "/api/background/custom?r=rev-123"},
		{"/api/background/gallery-2dc8", "/api/background/gallery-2dc8"},
		{"https://example.org/a", ""},
		{"//example.org/a", ""},
		{"javascript:alert(1)", ""},
		{"/api/admin/settings", ""},
		{"/api/background/theme/%2e%2e%2fsecret.png", ""},
		{"/api/background/custom?other=1", ""},
		{"/api/background/custom?r=a&r=b", ""},
		{"/api/background/custom#frag", ""},
	} {
		got, ok := pluginWallpaperForFrame(test.input)
		if got != test.want || ok != (test.want != "") {
			t.Errorf("wallpaper %q accepted=%t path=%q want=%q", test.input, ok, got, test.want)
		}
	}
}

func TestPluginWallpaperPathAndHostBoundaries(t *testing.T) {
	for _, host := range []string{"mupibox.local:8090", "example.test", "127.0.0.1:8090", "[::1]:8090"} {
		if !validPluginAssetHost(host) {
			t.Errorf("valid host rejected: %q", host)
		}
	}
	for _, host := range []string{"", "host;default-src", "host'", "host/path", "user@host", "host:99999", "host:0", "host:", "::1", "host#fragment"} {
		if validPluginAssetHost(host) {
			t.Errorf("unsafe host accepted: %q", host)
		}
		if source, style := pluginWallpaperFrameStyle(host, "/api/background/custom", "0"); source != "" || style != "" {
			t.Fatal("unsafe host used in stylesheet")
		}
	}
	for _, value := range []string{"/api/themes/community.demo/assets/assets/../../../../admin.png", "/api/themes/community.demo/assets/assets/./cover.png", "/api/themes/community.demo/assets/assets//cover.png", "/api/themes/community.demo/assets/assets/%2e%2e/cover.png"} {
		if _, ok := pluginWallpaperForFrame(value); ok {
			t.Errorf("unsafe wallpaper accepted: %s", value)
		}
	}
	if _, ok := pluginWallpaperForFrame("/api/themes/community.demo/assets/assets/cover.png?r=rev.1"); !ok {
		t.Fatal("valid theme wallpaper rejected")
	}
}
