package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

type updateFixture struct {
	t        *testing.T
	api      *API
	manager  *pluginapps.Manager
	handler  http.Handler
	cookie   *http.Cookie
	entries  []pluginapps.CatalogEntry
	packages map[string][]byte
	// download runs before a package is delivered.
	download func(id string) error
}

func updatePackage(t *testing.T, id, version string, permissions []string, admin ...string) []byte {
	t.Helper()
	m := pluginapps.Manifest{APIVersion: "1", ID: id, Name: id, Version: version, Runtime: "web", Entry: "index.html", Permissions: permissions}
	if len(admin) != 0 {
		m.Admin = &pluginapps.AdminSurface{Entry: "admin/index.html", Capabilities: admin}
	}
	return manifestPackage(t, m)
}

func manifestPackage(t *testing.T, m pluginapps.Manifest) []byte {
	t.Helper()
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range map[string]string{"manifest.json": string(manifest), "index.html": "<!doctype html>", "admin/index.html": "<!doctype html>"} {
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err == nil {
			_, err = f.Write([]byte(body))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newUpdateFixture(t *testing.T) *updateFixture {
	t.Helper()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	dir := t.TempDir()
	for target, value := range map[*string]string{&updateStatusPath: filepath.Join(dir, "status.json"), &releasePendingPath: filepath.Join(dir, "pending.json"),
		&osPackageStateDirectory: dir + "/os", &dietPiUpdateStateDirectory: dir + "/dietpi"} {
		old := *target
		*target = value
		t.Cleanup(func() { *target = old })
	}
	f := &updateFixture{t: t, packages: map[string][]byte{}}
	old := newPluginAppCatalogService
	t.Cleanup(func() { newPluginAppCatalogService = old })
	newPluginAppCatalogService = func() *pluginapps.CatalogService {
		service := pluginapps.NewCatalogService()
		service.Client.Transport = catalogTestTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == pluginapps.StoreFeedURL {
				feed, err := json.Marshal(map[string]any{"schema": 2, "apps": f.entries})
				return pluginCatalogResponse(200, feed), err
			}
			if r.URL.Hostname() == "github.com" {
				id := strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], ".mupiapp")
				if f.download != nil {
					if err := f.download("community." + id); err != nil {
						return nil, err
					}
				}
				return pluginCatalogResponse(200, f.packages["community."+id]), nil
			}
			return nil, errors.New("unexpected request")
		})
		return service
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	f.manager = pluginAppManager()
	f.api = &API{Store: db, Version: "1.2.0"}
	f.handler = f.api.Handler()
	f.call("PUT", "/api/admin/password", `{"current_password":"","new_password":"secure-admin-pass1"}`, 200)
	f.call("POST", "/api/admin/login", `{"password":"secure-admin-pass1"}`, 200)
	return f
}

func (f *updateFixture) call(method, uri, body string, want int) string {
	f.t.Helper()
	req := httptest.NewRequest(method, uri, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if f.cookie != nil {
		req.AddCookie(f.cookie)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != want {
		f.t.Fatalf("%s %s: %d, want %d: %s", method, uri, rec.Code, want, rec.Body)
	}
	for _, got := range rec.Result().Cookies() {
		if got.Name == adminSessionCookie && got.MaxAge > 0 {
			f.cookie = got
		}
	}
	return rec.Body.String()
}

// app installs 1.0.0 and offers 1.1.0 with the additional permissions.
func (f *updateFixture) app(name string, added ...string) {
	f.t.Helper()
	id, before := "community."+name, []string{"storage"}
	if _, err := f.manager.Install(updatePackage(f.t, id, "1.0.0", before), before); err != nil {
		f.t.Fatal(err)
	}
	after := append(before, added...)
	pkg := updatePackage(f.t, id, "1.1.0", after)
	digest := sha256.Sum256(pkg)
	f.packages[id] = pkg
	f.entries = append(f.entries, pluginapps.CatalogEntry{ID: id, Name: id, Category: "tools", Author: "A", Version: "1.1.0",
		ReleaseTag: "v1.1.0-preview.1", Asset: name + ".mupiapp", SHA256: hex.EncodeToString(digest[:]), Permissions: after})
}

func (f *updateFixture) request(approved map[string][]string) string {
	apps := []map[string]any{}
	for _, e := range f.entries {
		apps = append(apps, map[string]any{"id": e.ID, "version": e.Version, "sha256": e.SHA256, "approved_new_permissions": approved[e.ID]})
	}
	raw, _ := json.Marshal(map[string]any{"apps": apps})
	return string(raw)
}

func (f *updateFixture) wait() map[string]pluginUpdateItem {
	f.t.Helper()
	for range 500 {
		if job := f.api.pluginUpdates.snapshot(); job != nil && job.State != updateRunning {
			items := map[string]pluginUpdateItem{"": {State: job.State}}
			for _, item := range job.Apps {
				items[strings.TrimPrefix(item.ID, "community.")] = item
			}
			return items
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the job does not end")
	return nil
}

func (f *updateFixture) installed(name string) pluginapps.App {
	app, _ := f.manager.Lookup("community." + name)
	return app
}

func TestUpdateAllGoesOnAfterProblems(t *testing.T) {
	f := newUpdateFixture(t)
	f.app("plain")
	f.app("broken")
	f.app("blocked")
	f.app("asks", "audio")
	f.app("agreed", "audio")
	f.app("opened")
	f.app("removed")
	f.app("future")
	f.entries[len(f.entries)-1].MinNG = "1.3.0"
	if err := f.manager.SetEnabled("community.blocked", false); err != nil {
		t.Fatal(err)
	}
	f.download = func(id string) error {
		switch id {
		case "community.broken":
			return errors.New("connection lost")
		case "community.opened":
			token, err := pluginTouchTokens.new(id)
			t.Cleanup(func() { pluginTouchTokens.revoke(token) })
			return err
		case "community.removed":
			return f.manager.Remove(id)
		case "community.asks", "community.future":
			t.Errorf("%s was downloaded", id)
		}
		return nil
	}
	overview := f.call("GET", "/api/admin/plugin-apps/updates", "", 200)
	if !strings.Contains(overview, `"new_permissions":["audio"]`) || !strings.Contains(overview, `"state":"incompatible","minNg":"1.3.0"`) {
		t.Fatal(overview)
	}
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(map[string][]string{"community.agreed": {"audio"}}), 202)
	got := f.wait()
	if got[""].State != updateFinished {
		t.Fatalf("%+v", got)
	}
	for name, want := range map[string]struct{ state, reason, version string }{
		"plain": {"done", "", "1.1.0"}, "broken": {"failed", "download", "1.0.0"}, "blocked": {"done", "", "1.1.0"},
		"asks": {"skipped", "permissions", "1.0.0"}, "agreed": {"done", "", "1.1.0"}, "opened": {"skipped", "in_use", "1.0.0"},
		"removed": {"skipped", "not_newer", ""}, "future": {"skipped", "incompatible", "1.0.0"},
	} {
		if item := got[name]; item.State != want.state || item.Reason != want.reason || f.installed(name).Version != want.version || item.Step != "" {
			t.Errorf("%s: %+v, installed %q", name, item, f.installed(name).Version)
		}
	}
	if f.installed("blocked").Enabled {
		t.Error("the update enabled a blocked app")
	}
}

func TestUpdateAllRunsOnceAndSurvivesARestart(t *testing.T) {
	f := newUpdateFixture(t)
	f.app("first")
	f.app("second")
	f.app("third")
	started, release := make(chan struct{}), make(chan struct{})
	f.download = func(id string) error {
		if id == "community.second" {
			close(started)
			<-release
			return context.Canceled
		}
		return nil
	}
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(nil), 202)
	<-started
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(nil), 409)
	if job := f.call("GET", "/api/admin/plugin-apps/updates/job", "", 200); !strings.Contains(job, `"step":"download"`) {
		t.Fatal(job)
	}
	w := httptest.NewRecorder()
	if f.api.pluginUpdatesIdle(w) || w.Code != 409 {
		t.Fatal("a system update could start in between")
	}
	// What a core finds that was killed at this moment.
	var killed pluginUpdateRuntime
	killed.load(f.api.Store, func(string) string { return "1.0.0" })
	if job := killed.snapshot(); job.State != updateInterrupted || job.Apps[0].State != "done" || job.Apps[1].Reason != "interrupted" || job.Apps[2].Reason != "interrupted" {
		t.Fatalf("%+v", job)
	}
	// An orderly stop is no failure of the app either.
	f.api.backgroundCancel()
	close(release)
	got := f.wait()
	if got[""].State != updateInterrupted || got["second"].Reason != "interrupted" || got["third"].Reason != "interrupted" || f.installed("third").Version != "1.0.0" {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateAllRefusesUnclearRequests(t *testing.T) {
	f := newUpdateFixture(t)
	f.app("plain")
	valid := f.request(nil)
	f.call("POST", "/api/admin/plugin-apps/updates", `{"apps":[]}`, 400)
	f.call("POST", "/api/admin/plugin-apps/updates", strings.Replace(valid, "1.1.0", "1.0.9", 1), 409)
	f.entries = append(f.entries, f.entries[0])
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(nil), 400)
	f.entries = f.entries[:1]
	if err := os.WriteFile(releasePendingPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/api/admin/plugin-apps/updates", valid, 409)
	cookie := f.cookie
	f.cookie = nil
	f.call("POST", "/api/admin/plugin-apps/updates", valid, 401)
	f.call("GET", "/api/admin/plugin-apps/updates/job", "", 401)
	f.cookie = cookie
	if f.installed("plain").Version != "1.0.0" {
		t.Fatal("updated without a valid request")
	}
}

func TestClosedPageEndsOnlyItsOwnSession(t *testing.T) {
	const id = "community.viewtest"
	first, _ := pluginTouchTokens.issue(id, true)
	second, _ := pluginTouchTokens.issue(id, true)
	defer pluginTouchTokens.revokeApp(id)
	pluginTouchTokens.setView(first, "aaaaaaaa1")
	pluginTouchTokens.setView(second, "aaaaaaaa2")
	handler := (&API{}).Handler()
	closed := func(remote string) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8090/api/plugin-apps/touch/"+id+"/closed?view=aaaaaaaa1", nil)
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	if closed("192.0.2.9:3212") == 204 || !pluginTouchTokens.valid(id, first) {
		t.Fatal("closed from the network")
	}
	if closed("127.0.0.1:3212") != 204 || pluginTouchTokens.valid(id, first) || !pluginTouchTokens.valid(id, second) {
		t.Fatal("wrong session ended")
	}
	if !pluginTouchTokens.inUse(id, time.Now()) || pluginTouchTokens.inUse(id, time.Now().Add(touchTokenTTL)) {
		t.Fatal("wrong idea of an open app")
	}
	pluginTouchTokens.revokeView(id, "") // sessions without a name stay
	if !pluginTouchTokens.valid(id, second) {
		t.Fatal("unnamed close ended a session")
	}
}

// The catalog does not mention Admin functions, so the package decides.
func TestUpdateAllAsksForNewAdminFunctions(t *testing.T) {
	f := newUpdateFixture(t)
	f.app("tool")
	pkg := updatePackage(t, "community.tool", "1.1.0", []string{"storage"}, "settings.read", "settings.write")
	digest := sha256.Sum256(pkg)
	f.packages["community.tool"], f.entries[0].SHA256 = pkg, hex.EncodeToString(digest[:])
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(nil), 202)
	asked := f.wait()["tool"]
	needs := asked.Needs
	if f.installed("tool").Version != "1.0.0" || strings.Join(needs, " ") != "admin.settings.read admin.settings.write" {
		t.Fatalf("new Admin functions without a question: %+v, %s", asked, f.installed("tool").Version)
	}
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(map[string][]string{"community.tool": needs[:1]}), 202)
	if got := f.wait()["tool"]; got.Reason != "permissions" || len(got.Needs) != 1 {
		t.Fatalf("half an approval was enough: %+v", got)
	}
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(map[string][]string{"community.tool": needs}), 202)
	if got := f.wait()["tool"]; got.State != "done" || f.installed("tool").Version != "1.1.0" {
		t.Fatalf("%+v", got)
	}
}

func TestAppPrivileges(t *testing.T) {
	got := appPrivileges(pluginapps.Manifest{Permissions: []string{"shared-assets"}, SharedDirectories: []string{"Books"},
		Admin: &pluginapps.AdminSurface{Capabilities: []string{"files.write"}, Directories: []string{"Books"}}})
	if want := "shared-assets directory:Books admin.files.write admin.directory:Books"; strings.Join(got, " ") != want {
		t.Fatalf("%v, want %s", got, want)
	}
}

func TestUpdateAllReportsAWithdrawnCamera(t *testing.T) {
	f := newUpdateFixture(t)
	f.app("camera")
	f.app("denied")
	settings, err := f.api.currentSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.CameraApprovedApps = []string{"community.camera", "community.denied"}
	if err := f.api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	// The right checksum, but a file inside is damaged: only unpacking notices.
	pkg := bytes.Replace(f.packages["community.denied"], []byte("<!doctype html>"), []byte("<!doctype htmX>"), 1)
	digest := sha256.Sum256(pkg)
	f.packages["community.denied"], f.entries[1].SHA256 = pkg, hex.EncodeToString(digest[:])
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(nil), 202)
	got := f.wait()
	if item := got["camera"]; item.State != "done" || !item.CameraReset || item.QtReset {
		t.Errorf("%+v", item)
	}
	if item := got["denied"]; item.State != "failed" || item.Reason != "install" || !item.CameraReset || f.installed("denied").Version != "1.0.0" {
		t.Errorf("the page would not tell: %+v", item)
	}
}

func TestUpdateAllReportsAChangedSymbol(t *testing.T) {
	f := newUpdateFixture(t)
	for i, name := range []string{"changed", "same", "dropped"} {
		f.app(name)
		id := "community." + name
		m := pluginapps.Manifest{APIVersion: "1", ID: id, Name: id, Version: "1.0.0", Runtime: "web", Entry: "index.html", Permissions: []string{"storage"},
			StatusBar: &pluginapps.StatusBar{Icons: []pluginapps.StatusBarIcon{{ID: "on", Symbol: "light", Label: "On"}}}}
		app, err := f.manager.Install(manifestPackage(t, m), m.Permissions)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.manager.SetStatusBarGrant(id, app.StatusBar.Fingerprint(), true, nil); err != nil {
			t.Fatal(err)
		}
		m.Version = "1.1.0"
		switch name {
		case "changed":
			m.StatusBar.Icons[0].Label = "Something else"
		case "dropped":
			m.StatusBar = nil
		}
		pkg := manifestPackage(t, m)
		digest := sha256.Sum256(pkg)
		f.packages[id], f.entries[i].SHA256 = pkg, hex.EncodeToString(digest[:])
	}
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(nil), 202)
	got := f.wait()
	for name, want := range map[string]bool{"changed": true, "same": false, "dropped": false} {
		if item := got[name]; item.State != "done" || item.SymbolReset != want {
			t.Errorf("%s: %+v", name, item)
		}
	}
}

func TestSystemUpdatesWaitForTheApps(t *testing.T) {
	f := newUpdateFixture(t)
	dietPiTestPaths(t)
	f.api.Connectivity = &connectivity.Manager{}
	f.app("slow")
	started, release := make(chan struct{}), make(chan struct{})
	f.download = func(string) error { close(started); <-release; return nil }
	f.call("POST", "/api/admin/plugin-apps/updates", f.request(nil), 202)
	<-started
	for uri, body := range map[string]string{"/api/admin/system/update/install": `{"version":"1.2.1"}`,
		"/api/admin/system/os-packages/start": `{"mode":"upgrade"}`, "/api/admin/system/dietpi/start": `{"mode":"install"}`} {
		if got := f.call("POST", uri, body, 409); !strings.Contains(got, "community apps are being updated") {
			t.Errorf("%s: %s", uri, got)
		}
	}
	close(release)
	f.wait()
}
