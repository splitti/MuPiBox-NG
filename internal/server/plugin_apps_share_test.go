package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestPluginWebShareAuthorization(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	app, err := manager.Install(examplePluginPayload(t, "[\"storage\"]"), []string{"storage"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:    store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:  store.DisplaySettings{Brightness: 90},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}},
	})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	const password = "synthetic-admin-password7"
	hash, err := hashAdminPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	const origin = "https://mupibox.local"
	h := (&API{Store: db}).Handler()
	call := func(method, path, body, requestOrigin string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:40000"
		if requestOrigin != "" {
			req.Header.Set("Origin", requestOrigin)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	adminRoute := "/api/admin/plugin-apps/" + app.ID + "/web-share"
	view := pluginSharePath(app.ID)
	call("POST", adminRoute, "", origin, nil, 401)
	call("GET", view, "", "", nil, 403)
	call("GET", view+"/join", "", "", nil, 200)
	admin := call("POST", "/api/admin/login", "{\"password\":\""+password+"\"}", origin, nil, 200).Result().Cookies()[0]
	call("POST", adminRoute, "", "https://foreign.example", admin, 403)

	first := call("POST", adminRoute, "", origin, admin, 200)
	var qr struct {
		URL string
		PNG []byte
	}
	if err := json.Unmarshal(first.Body.Bytes(), &qr); err != nil || len(qr.PNG) == 0 {
		t.Fatal("pairing response did not contain a QR image", err)
	}
	link, err := url.Parse(qr.URL)
	if err != nil || link.Scheme != "https" || link.Host != "mupibox.local" || link.Path != view+"/join" || link.RawQuery != "" || len(link.Fragment) != 64 {
		t.Fatal("pairing URL did not bind the invitation to the app path and fragment", err)
	}
	join := "{\"code\":\"" + link.Fragment + "\"}"
	call("POST", view+"/join", join, "https://foreign.example", nil, 403)
	paired := call("POST", view+"/join", join, origin, nil, 204).Result().Cookies()[0]
	if paired.Name != pluginShareCookie || !paired.HttpOnly || !paired.Secure || paired.Path != view || paired.SameSite != http.SameSiteStrictMode || paired.Value == link.Fragment {
		t.Fatal("paired session cookie lacks required isolation")
	}
	call("POST", view+"/join", join, origin, nil, 403)
	page := call("GET", view, "", "", paired, 200)
	if !strings.Contains(page.Body.String(), "data-shared=\"true\"") || !strings.Contains(page.Body.String(), "sandbox=\"allow-scripts\"") || strings.Contains(page.Body.String(), paired.Value) {
		t.Fatal("shared runner was not isolated from app code")
	}
	call("GET", pluginSharePath("community.other"), "", "", paired, 403)
	call("GET", "/plugin-apps/play?id="+app.ID, "", "", paired, 403)
	call("GET", "/api/admin/plugin-apps", "", "", paired, 401)
	call("POST", adminRoute, "", origin, paired, 401)
	pairBridge := view + "/bridge"
	call("POST", pairBridge, "{\"method\":\"host.context\"}", origin, nil, 403)
	call("POST", pairBridge, "{\"method\":\"host.context\"}", "https://foreign.example", paired, 403)
	call("POST", pairBridge, "{\"method\":\"device.system\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"homeassistant.command\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"shared.list\"}", origin, paired, 403)
	call("POST", pairBridge, "{\"method\":\"storage.set\",\"payload\":{\"key\":\"progress\",\"value\":4}}", origin, paired, 200)
	stored := call("POST", pairBridge, "{\"method\":\"storage.get\",\"payload\":{\"key\":\"progress\"}}", origin, paired, 200)
	if !strings.Contains(stored.Body.String(), "\"value\":4") {
		t.Fatal("app storage did not survive the round trip")
	}
	call("DELETE", adminRoute, "", origin, paired, 401)
	call("DELETE", adminRoute, "", origin, admin, 204)
	call("POST", pairBridge, "{\"method\":\"host.context\"}", origin, paired, 403)
}

func TestPluginWebShareGrantExpiryAndScope(t *testing.T) {
	shares := &pluginWebShares{grants: make(map[[32]byte]pluginShareGrant)}
	now := time.Now()
	invite := strings.Repeat("a", 64)
	session := strings.Repeat("b", 64)
	if !shares.addInvite("community.first", invite, now) {
		t.Fatal("failed to issue invite")
	}
	if shares.redeem("community.second", invite, session, now) ||
		shares.redeem("community.first", invite, session, now.Add(pluginShareInviteTTL)) {
		t.Fatal("different app or expired code was accepted")
	}
	if !shares.redeem("community.first", invite, session, now) ||
		shares.redeem("community.first", invite, session, now) {
		t.Fatal("code did not redeem exactly once")
	}
	if !shares.sessionValid("community.first", session, now) ||
		shares.sessionValid("community.second", session, now) ||
		shares.sessionValid("community.first", session, now.Add(pluginShareSessionTTL)) {
		t.Fatal("session scope or expiration was not enforced")
	}
	shares.closeSession("community.first", session)
	if shares.sessionValid("community.first", session, now) {
		t.Fatal("closed session was accepted")
	}
}
