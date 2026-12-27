package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

func statusBarBox(t *testing.T, block string) (*sleepBox, *pluginapps.Manager, pluginapps.App, func(method, path, body string) (int, string)) {
	t.Helper()
	box := newSleepBox(t, func(s *store.BoxSettings) {
		s.ParentalControl.Enabled = false
		s.Services.CommunityApps = &store.CommunityAppsServiceSettings{Enabled: true}
	})
	manager := &pluginapps.Manager{Root: t.TempDir()}
	dir := filepath.Join(manager.Root, "installed", "community.lamp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `{"apiVersion":"1","id":"community.lamp","name":"Lamp","version":"1.0.0","runtime":"web","entry":"index.html","permissions":[],"statusBar":` + block + `}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	app, err := manager.Lookup("community.lamp")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	box.registerStatusBarRoutes(mux, manager)
	call := func(method, path, body string) (int, string) {
		r := httptest.NewRequest(method, "http://127.0.0.1:8090"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	return box, manager, app, call
}

const lampBar = `{"icons":[{"id":"off","symbol":"light","label":"Lamp"},{"id":"on","symbol":"star","label":"Lamp on"}],"tap":{"type":"open"},"longPress":{"type":"info"}}`

func TestStatusBarShowsOnlyApprovedApps(t *testing.T) {
	box, manager, app, call := statusBarBox(t, lampBar)
	if _, body := call(http.MethodGet, "/api/statusbar", ""); !strings.Contains(body, `"items":[]`) {
		t.Fatalf("shown without approval: %s", body)
	}
	if code, _ := call(http.MethodPost, "/api/statusbar/community.lamp", `{"press":"tap"}`); code != 403 {
		t.Fatalf("tap without approval: %d", code)
	}
	if err := manager.SetStatusBarGrant(app.ID, app.StatusBar.Fingerprint(), true, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	before := box.statusBarRevisionAt(now)
	if err := box.statusBarSet(app, "on", "<b>7</b>", time.Minute, now); err != nil {
		t.Fatal(err)
	}
	if box.statusBarRevisionAt(now) == before {
		t.Fatal("the display is not told")
	}
	_, body := call(http.MethodGet, "/api/statusbar", "")
	var view struct{ Items []statusBarItem }
	if err := json.Unmarshal([]byte(body), &view); err != nil || len(view.Items) != 1 || view.Items[0].Symbol != "star" || view.Items[0].Text != "<b>7</b>" {
		t.Fatalf("item: %s", body)
	}
	if code, body := call(http.MethodPost, "/api/statusbar/community.lamp", `{"press":"tap"}`); code != 200 || !strings.Contains(body, `"do":"open"`) {
		t.Fatalf("tap: %d %s", code, body)
	}
	if code, body := call(http.MethodPost, "/api/statusbar/community.lamp", `{"press":"long"}`); code != 200 || !strings.Contains(body, `"do":"info"`) {
		t.Fatalf("long: %d %s", code, body)
	}
	if err := manager.SetStatusBarGrant(app.ID, "", false, nil); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(http.MethodPost, "/api/statusbar/community.lamp", `{"press":"tap"}`); code != 403 {
		t.Fatalf("tap after withdrawal: %d", code)
	}
	if err := manager.SetStatusBarGrant(app.ID, app.StatusBar.Fingerprint(), true, []string{"kid-2"}); err != nil {
		t.Fatal(err)
	}
	if _, body := call(http.MethodGet, "/api/statusbar", ""); !strings.Contains(body, `"items":[]`) {
		t.Fatalf("shown to the wrong profile: %s", body)
	}
}

func TestStatusBarOpenRespectsParentalLock(t *testing.T) {
	box, manager, app, call := statusBarBox(t, lampBar)
	if err := manager.SetStatusBarGrant(app.ID, app.StatusBar.Fingerprint(), true, nil); err != nil {
		t.Fatal(err)
	}
	settings := box.parentalSettings()
	settings.Enabled = true
	saved, err := box.currentSettings()
	if err != nil {
		t.Fatal(err)
	}
	saved.ParentalControl = settings
	if err := box.Store.SaveBoxSettings(saved); err != nil {
		t.Fatal(err)
	}
	box.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true })
	if code, _ := call(http.MethodPost, "/api/statusbar/community.lamp", `{"press":"tap"}`); code != 403 {
		t.Fatalf("opened during quiet time: %d", code)
	}
}

func TestStatusBarLimitsUpdatesAndExpires(t *testing.T) {
	box, _, app, _ := statusBarBox(t, lampBar)
	now := time.Now()
	if err := box.statusBarSet(app, "on", "1", time.Minute, now); err != nil {
		t.Fatal(err)
	}
	first := box.statusBarRevisionAt(now)
	for range 100 {
		if err := box.statusBarSet(app, "on", "1", time.Minute, now); err != nil {
			t.Fatal(err)
		}
	}
	if box.statusBarRevisionAt(now) != first {
		t.Fatal("repeating a value changed the revision")
	}
	if err := box.statusBarSet(app, "on", "2", time.Minute, now); !errors.Is(err, errStatusBarTooFast) {
		t.Fatalf("flood: %v", err)
	}
	for _, bad := range []struct{ icon, text string }{{"nope", ""}, {"on", "123456789"}, {"on", "a\nb"}} {
		if box.statusBarSet(app, bad.icon, bad.text, 0, now.Add(time.Minute)) == nil {
			t.Fatalf("accepted %q %q", bad.icon, bad.text)
		}
	}
	later := now.Add(2 * time.Minute)
	expired := box.statusBarRevisionAt(later)
	if expired == first || box.statusBar.apps[app.ID].text != "" {
		t.Fatal("the value did not expire")
	}
}

func TestStatusBarHomeAssistantNeedsThePermissionStillGranted(t *testing.T) {
	_, manager, app, call := statusBarBox(t, `{"icons":[{"id":"a","symbol":"light","label":"Lamp"}],"tap":{"type":"homeassistant","target":"light.a","command":"toggle"}}`)
	path := filepath.Join(manager.Root, "installed", app.ID, "manifest.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), `"permissions":[]`, `"permissions":["homeassistant"]`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	app, err = manager.Lookup(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SetStatusBarGrant(app.ID, app.StatusBar.Fingerprint(), true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.AppPermissionGrantsSet(app.ID, "homeassistant", false); err != nil {
		t.Fatal(err)
	}
	if code, body := call(http.MethodPost, "/api/statusbar/"+app.ID, `{"press":"tap"}`); code != 403 || !strings.Contains(body, "not granted") {
		t.Fatalf("withdrawn permission: %d %s", code, body)
	}
}
