package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

const (
	webDeviceOrigin   = "https://mupibox.local"
	webDevicePassword = "synthetic-admin-password7"
	webDeviceBooks    = "community.buecherkiste"
	webDeviceOther    = "community.fotospass"
)

type webDeviceRig struct {
	t       *testing.T
	manager *pluginapps.Manager
	db      *store.Store
	h       http.Handler
	admin   *http.Cookie
}

// newWebDeviceRig installs two apps that each have one approved folder with
// one file, next to a private file outside of it.
func newWebDeviceRig(t *testing.T) *webDeviceRig {
	t.Helper()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	root := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", root)
	rig := &webDeviceRig{t: t, manager: pluginAppManager()}
	for id, folder := range map[string]string{webDeviceBooks: "books", webDeviceOther: "accessoires"} {
		if _, err := rig.manager.Install(photoFixturePackage(t, id, []string{"shared-assets"}), []string{"shared-assets"}); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, id, folder), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{folder + "/own.json", "private.json"} {
			if err := os.WriteFile(filepath.Join(root, id, name), []byte(`{"title":"Synthetic"}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "box.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:    store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:  store.DisplaySettings{Brightness: 90},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}},
	})); err != nil {
		t.Fatal(err)
	}
	hash, err := hashAdminPassword(webDevicePassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	rig.db = db
	rig.restart()
	rig.admin = rig.call("POST", "/api/admin/login", `{"password":"`+webDevicePassword+`"}`, nil, 200).Result().Cookies()[0]
	return rig
}

// restart is what a new backend process sees: empty memory, the same files.
func (rig *webDeviceRig) restart() { rig.h = (&API{Store: rig.db}).Handler() }

func (rig *webDeviceRig) callFrom(origin, method, path, body string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	rig.t.Helper()
	req := httptest.NewRequest(method, webDeviceOrigin+path, strings.NewReader(body))
	req.RemoteAddr = "192.0.2.10:40000"
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.Contains(path, "/shared/") {
		req.Header.Set("X-MuPiBox-Shared-Read", "1")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	rig.h.ServeHTTP(w, req)
	if w.Code != want {
		rig.t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w
}

func (rig *webDeviceRig) call(method, path, body string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	rig.t.Helper()
	return rig.callFrom(webDeviceOrigin, method, path, body, cookie, want)
}

func (rig *webDeviceRig) invite(id, options string) string {
	rig.t.Helper()
	var q struct{ URL string }
	if err := json.Unmarshal(rig.call("POST", "/api/admin/plugin-apps/"+id+"/web-share", options, rig.admin, 200).Body.Bytes(), &q); err != nil {
		rig.t.Fatal(err)
	}
	u, err := url.Parse(q.URL)
	if err != nil {
		rig.t.Fatal(err)
	}
	return `{"code":"` + u.Fragment + `"}`
}

func (rig *webDeviceRig) pair(id, options string) *http.Cookie {
	rig.t.Helper()
	return rig.call("POST", pluginSharePath(id)+"/join", rig.invite(id, options), nil, 204).Result().Cookies()[0]
}

func (rig *webDeviceRig) devices(id string) []pluginWebDeviceView {
	rig.t.Helper()
	var listed struct {
		Devices    []pluginWebDeviceView
		Registered int
	}
	if err := json.Unmarshal(rig.call("GET", "/api/admin/plugin-apps/"+id+"/web-devices", "", rig.admin, 200).Body.Bytes(), &listed); err != nil {
		rig.t.Fatal(err)
	}
	return listed.Devices
}

func (rig *webDeviceRig) file() string { return filepath.Join(rig.manager.Root, pluginWebDevicesFile) }

const registerWithFolders = `{"includeSharedAssets":true,"permanent":true,"label":"  Kitchen tablet "}`

func TestRegisteredBrowserSurvivesARestartAndStaysInItsApp(t *testing.T) {
	rig := newWebDeviceRig(t)
	view := pluginSharePath(webDeviceBooks)
	code := rig.invite(webDeviceBooks, registerWithFolders)
	if len(rig.devices(webDeviceBooks)) != 0 {
		t.Fatal("registered before the browser used the code")
	}
	device := rig.call("POST", view+"/join", code, nil, 204).Result().Cookies()[0]
	rig.call("POST", view+"/join", code, nil, 403)
	if !device.HttpOnly || !device.Secure || device.SameSite != http.SameSiteStrictMode || device.Path != view || device.MaxAge != int(pluginWebDeviceIdle.Seconds()) {
		t.Fatalf("cookie of the registered browser: %+v", device)
	}
	temporary := rig.pair(webDeviceBooks, `{"includeSharedAssets":true}`)
	if temporary.MaxAge != int(pluginShareSessionTTL.Seconds()) {
		t.Fatal("the time-limited pairing is no longer the default")
	}
	rig.call("POST", view+"/close", "", device, 204) // closing the app keeps the registration
	rig.restart()
	rig.call("GET", view, "", temporary, 403)
	rig.call("GET", view, "", device, 200)
	if got := rig.call("GET", view+"/shared/books/own.json", "", device, 200).Body.String(); !strings.Contains(got, "Synthetic") {
		t.Fatal(got)
	}
	rig.call("POST", view+"/bridge", `{"method":"shared.list","payload":{"path":"books"}}`, device, 200)

	rig.call("GET", view+"/shared/private.json", "", device, 404)
	rig.call("GET", view+"/shared/accessoires/own.json", "", device, 404)
	rig.call("GET", pluginSharePath(webDeviceOther), "", device, 403)
	rig.call("GET", pluginSharePath(webDeviceOther)+"/shared/accessoires/own.json", "", device, 403)
	rig.callFrom("https://foreign.example", "POST", view+"/bridge", `{"method":"host.context"}`, device, 403)
	rig.call("POST", view+"/bridge", `{"method":"device.system"}`, device, 403)
	rig.call("GET", "/api/admin/plugin-apps", "", device, 401)
	rig.call("GET", "/api/admin/plugin-apps/"+webDeviceBooks+"/web-devices", "", device, 401)
	rig.call("DELETE", "/api/admin/plugin-apps/"+webDeviceBooks+"/web-devices/x", "", device, 401)
	rig.call("POST", "/api/admin/plugin-apps/"+webDeviceBooks+"/web-share", registerWithFolders, device, 401)
}

func TestRegisteredBrowserWithoutFoldersCannotReadThem(t *testing.T) {
	rig := newWebDeviceRig(t)
	device := rig.pair(webDeviceBooks, `{"permanent":true}`)
	rig.call("GET", pluginSharePath(webDeviceBooks), "", device, 200)
	rig.call("GET", pluginSharePath(webDeviceBooks)+"/shared/books/own.json", "", device, 403)
	if got := rig.devices(webDeviceBooks); len(got) != 1 || len(got[0].Folders) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestRegisteredBrowsersAreRevokedOneByOne(t *testing.T) {
	rig := newWebDeviceRig(t)
	view, admin := pluginSharePath(webDeviceBooks), "/api/admin/plugin-apps/"+webDeviceBooks
	first, second := rig.pair(webDeviceBooks, registerWithFolders), rig.pair(webDeviceBooks, registerWithFolders)
	other := rig.pair(webDeviceOther, registerWithFolders)
	listed := rig.devices(webDeviceBooks)
	if len(listed) != 2 || listed[0].Label != "Kitchen tablet" || fmt.Sprint(listed[0].Folders) != "[books]" || listed[0].LastUsedOn == "" || listed[0].ExpiresOn <= listed[0].LastUsedOn {
		t.Fatalf("%+v", listed)
	}
	rig.callFrom("https://foreign.example", "DELETE", admin+"/web-devices/"+listed[0].ID, "", rig.admin, 403)
	rig.call("DELETE", "/api/admin/plugin-apps/"+webDeviceOther+"/web-devices/"+listed[0].ID, "", rig.admin, 404) // not of this app
	rig.call("DELETE", admin+"/web-devices/"+listed[0].ID, "", rig.admin, 204)
	rig.call("DELETE", admin+"/web-devices/"+listed[0].ID, "", rig.admin, 404)
	rig.call("GET", view, "", first, 403)
	rig.call("GET", view+"/shared/books/own.json", "", first, 403)
	rig.call("GET", view, "", second, 200)
	rig.restart()
	rig.call("GET", view, "", first, 403)

	rig.call("DELETE", admin+"/web-share", "", rig.admin, 204) // all of this app
	rig.call("GET", view, "", second, 403)
	rig.call("GET", pluginSharePath(webDeviceOther), "", other, 200)
	rig.call("DELETE", "/api/admin/plugin-apps/"+webDeviceOther, "", rig.admin, 204)
	if _, err := rig.manager.Install(photoFixturePackage(t, webDeviceOther, []string{"shared-assets"}), []string{"shared-assets"}); err != nil {
		t.Fatal(err)
	}
	rig.call("GET", pluginSharePath(webDeviceOther), "", other, 403) // removed and installed again
}

// A pending code must not register a browser after the admin revoked access.
func TestRevokingWebAccessAlsoCancelsPendingRegistrations(t *testing.T) {
	rig := newWebDeviceRig(t)
	code := rig.invite(webDeviceBooks, registerWithFolders)
	rig.call("DELETE", "/api/admin/plugin-apps/"+webDeviceBooks+"/web-share", "", rig.admin, 204)
	rig.call("POST", pluginSharePath(webDeviceBooks)+"/join", code, nil, 403)
	if len(rig.devices(webDeviceBooks)) != 0 {
		t.Fatal("registered after the revocation")
	}
}

// Redeeming a code and revoking all access must not overlap: a browser that
// was let in just then would outlive the revocation.
func TestRevocationWaitsForAPairingInProgress(t *testing.T) {
	for _, permanent := range []bool{false, true} {
		for i := 0; i < 200; i++ {
			shares := &pluginWebShares{grants: make(map[[32]byte]pluginShareGrant), devices: &pluginWebDevices{path: filepath.Join(t.TempDir(), "devices.json")}}
			code, session, now := strings.Repeat("a", 64), strings.Repeat("b", 64), time.Now()
			shares.addGrant(code, now, pluginShareGrant{appID: "community.first", device: permanent})
			joined := make(chan error)
			go func() {
				_, err := shares.redeem("community.first", code, session, true, now)
				joined <- err
			}()
			if i%2 == 1 {
				time.Sleep(time.Duration(i) * time.Microsecond)
			}
			if err := shares.revokeAll("community.first"); err != nil {
				t.Fatal(err)
			}
			<-joined
			if shares.sessionValid("community.first", session, now) {
				t.Fatalf("permanent=%v: the browser kept its access", permanent)
			}
		}
	}
}

func TestRegisteredBrowserFollowsTheAppsApprovals(t *testing.T) {
	rig := newWebDeviceRig(t)
	view := pluginSharePath(webDeviceBooks)
	device := rig.pair(webDeviceBooks, registerWithFolders)
	if _, err := rig.manager.AppPermissionGrantsSet(webDeviceBooks, "shared-assets", false); err != nil {
		t.Fatal(err)
	}
	rig.call("GET", view+"/shared/books/own.json", "", device, 403)
	if _, err := rig.manager.AppPermissionGrantsSet(webDeviceBooks, "shared-assets", true); err != nil {
		t.Fatal(err)
	}
	rig.call("GET", view+"/shared/books/own.json", "", device, 200)
	rig.call("PUT", "/api/admin/plugin-apps/"+webDeviceBooks+"/enabled", `{"enabled":false}`, rig.admin, 200)
	rig.call("GET", view, "", device, 404)
	rig.call("GET", view+"/shared/books/own.json", "", device, 404)

	// A later version of the app with another folder needs a new approval.
	devices := &pluginWebDevices{path: rig.file()}
	shares := &pluginWebShares{devices: devices}
	if got := shares.assetsAllowed(webDeviceBooks, device.Value, `["books"]`, time.Now()); len(got) != 1 {
		t.Fatal("approved folder denied")
	}
	for _, scope := range []string{"", `["books","private"]`, `["private"]`} {
		if len(shares.assetsAllowed(webDeviceBooks, device.Value, scope, time.Now())) != 0 {
			t.Fatalf("accepted the changed folders %s", scope)
		}
	}
}

func TestRegisteredBrowserExpiresWithoutUse(t *testing.T) {
	s := &pluginWebDevices{path: filepath.Join(t.TempDir(), "devices.json")}
	start := time.Date(2030, 1, 1, 22, 0, 0, 0, time.UTC)
	token := strings.Repeat("a", 64)
	if err := s.register("community.first", "", "", token, true, start); err != nil {
		t.Fatal(err)
	}
	device, ok := s.find("community.first", token, start)
	if !ok {
		t.Fatal("not registered")
	}
	written := func() time.Time {
		info, err := os.Stat(s.path)
		if err != nil {
			t.Fatal(err)
		}
		return info.ModTime()
	}
	old := time.Unix(1, 0)
	if err := os.Chtimes(s.path, old, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if s.used(device.ID, start.Add(time.Duration(i)*time.Minute)) {
			t.Fatal("a second use on the same day was written")
		}
	}
	if !written().Equal(old) {
		t.Fatal("the file was written without need")
	}
	if !s.used(device.ID, start.Add(100*24*time.Hour)) || written().Equal(old) {
		t.Fatal("the first use of a new day was not stored")
	}
	reloaded := &pluginWebDevices{path: s.path}
	if _, ok := reloaded.find("community.first", token, start.Add(279*24*time.Hour)); !ok {
		t.Fatal("the last use does not extend the registration")
	}
	if _, ok := reloaded.find("community.first", token, start.Add(281*24*time.Hour)); ok {
		t.Fatal("accepted after 180 days without use")
	}
	if _, ok := reloaded.find("community.first", token, time.Unix(0, 0)); !ok {
		t.Fatal("a clock that is not set yet ended the registration")
	}
	for _, bad := range []string{"", strings.Repeat("a", 63), strings.Repeat("b", 64)} {
		if _, ok := reloaded.find("community.first", bad, start); ok {
			t.Fatal("accepted a wrong key")
		}
	}
}

func TestRegisteredBrowserLimit(t *testing.T) {
	rig := newWebDeviceRig(t)
	past := time.Now().Add(-pluginWebDeviceIdle - 48*time.Hour)
	if err := (&pluginWebDevices{path: rig.file()}).register(webDeviceOther, "", "", strings.Repeat("e", 64), true, past); err != nil {
		t.Fatal(err)
	}
	rig.restart()
	open := rig.invite(webDeviceBooks, registerWithFolders) // shown before the limit was reached
	for i := 0; i < pluginWebDeviceLimit; i++ {             // the expired one makes room
		rig.pair(webDeviceOther, `{"permanent":true}`)
	}
	rig.call("POST", pluginSharePath(webDeviceBooks)+"/join", open, nil, 409)
	rig.call("POST", "/api/admin/plugin-apps/"+webDeviceBooks+"/web-share", registerWithFolders, rig.admin, 409)
	rig.pair(webDeviceBooks, "") // a time-limited pairing needs no place
	rig.call("DELETE", "/api/admin/plugin-apps/"+webDeviceOther+"/web-devices/"+rig.devices(webDeviceOther)[0].ID, "", rig.admin, 204)
	rig.pair(webDeviceBooks, registerWithFolders)
}

func TestRegisteredBrowserNames(t *testing.T) {
	rig := newWebDeviceRig(t)
	for _, label := range []string{strings.Repeat("x", 61), `a\nb`, `a\u0000b`} {
		rig.call("POST", "/api/admin/plugin-apps/"+webDeviceBooks+"/web-share", `{"permanent":true,"label":"`+label+`"}`, rig.admin, 400)
	}
	rig.pair(webDeviceBooks, `{"permanent":true,"label":"`+strings.Repeat("ü", 60)+`"}`)
}

// The key is only in the browser, and neither the key nor its hash travels
// with a backup: restoring one must not bring a revoked browser back.
func TestRegisteredBrowsersAreNotInBackups(t *testing.T) {
	rig := newWebDeviceRig(t)
	device := rig.pair(webDeviceBooks, registerWithFolders)
	raw, err := os.ReadFile(rig.file())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(rig.file())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode(), err)
	}
	var stored []pluginWebDevice
	if err := json.Unmarshal(raw, &stored); err != nil || len(stored) != 1 || bytes.Contains(raw, []byte(device.Value)) {
		t.Fatal("the file holds the key itself", err)
	}
	if body := rig.call("GET", "/api/admin/plugin-apps/"+webDeviceBooks+"/web-devices", "", rig.admin, 200).Body.String(); strings.Contains(body, stored[0].KeyHash) {
		t.Fatal("the hash left the box")
	}
	backup := rig.call("GET", "/api/admin/backup?include_media=1", "", rig.admin, 200).Body.Bytes()
	archive, err := zip.NewReader(bytes.NewReader(backup), int64(len(backup)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range archive.File {
		in, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(in)
		in.Close()
		if err != nil || bytes.Contains(content, []byte(stored[0].KeyHash)) || strings.Contains(entry.Name, "web-devices") {
			t.Fatal("registration found in the backup file", entry.Name, err)
		}
	}
}

// Neither an unreadable file nor a failed write may look like a success.
func TestRegisteredBrowserFileErrors(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blocked")
	if err := os.MkdirAll(filepath.Join(dir, "devices.json"), 0700); err != nil { // a folder cannot be read as a file
		t.Fatal(err)
	}
	s := &pluginWebDevices{path: filepath.Join(dir, "devices.json")}
	if _, err := s.remove("community.first", ""); err == nil {
		t.Fatal("an unreadable list looked like a successful revocation")
	}
	if err := s.register("community.first", "", "", strings.Repeat("a", 64), true, time.Now()); err == nil {
		t.Fatal("registered without reading the list")
	}

	s = &pluginWebDevices{path: filepath.Join(t.TempDir(), "devices.json")}
	if err := s.register("community.first", "", "", strings.Repeat("a", 64), true, time.Now()); err != nil {
		t.Fatal(err)
	}
	good := s.path
	s.path = filepath.Join(good, "below", "a-file.json")
	if _, err := s.remove("community.first", ""); err == nil {
		t.Fatal("a failed write looked like a successful revocation")
	}

	if err := os.WriteFile(good, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := (&pluginWebDevices{path: good}).find("community.first", strings.Repeat("a", 64), time.Now()); ok {
		t.Fatal("a damaged file granted access")
	}
}

// The cookie is renewed with the first use of a day, so it never ends before
// the registration. It stays Secure if the browser was paired over HTTPS.
func TestRegisteredBrowserCookieIsRenewed(t *testing.T) {
	rig := newWebDeviceRig(t)
	device := rig.pair(webDeviceBooks, registerWithFolders)
	if got := rig.call("GET", pluginSharePath(webDeviceBooks), "", device, 200).Result().Cookies(); len(got) != 0 {
		t.Fatal("renewed on the day of the registration")
	}
	raw, err := os.ReadFile(rig.file())
	if err != nil {
		t.Fatal(err)
	}
	yesterday := time.Now().UTC().Add(-24 * time.Hour).Format(pluginWebDeviceDay)
	raw = bytes.ReplaceAll(raw, []byte(time.Now().UTC().Format(pluginWebDeviceDay)), []byte(yesterday))
	if err := os.WriteFile(rig.file(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	rig.restart()
	got := rig.call("GET", pluginSharePath(webDeviceBooks), "", device, 200).Result().Cookies()
	if len(got) != 1 || got[0].Value != device.Value || !got[0].Secure || !got[0].HttpOnly || got[0].MaxAge != device.MaxAge || got[0].Path != device.Path || got[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("%+v", got)
	}
}
