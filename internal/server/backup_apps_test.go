package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

const testBackupPhoto = "20260102T030405.000000000Z-0123456789abcdef.png"

func appWithVersion(t *testing.T, id, version string, permissions ...string) []byte {
	t.Helper()
	manifest := integrationManifest(id, "storage")
	manifest.Version, manifest.Permissions = version, append([]string{"storage"}, permissions...)
	return manifestPackage(t, manifest)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func installTestApp(t *testing.T, id, version string, permissions ...string) {
	t.Helper()
	_, err := pluginAppManager().Install(appWithVersion(t, id, version, permissions...), append([]string{"storage"}, permissions...))
	must(t, err)
}

func testPhoto(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	must(t, png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	return out.Bytes()
}

// otherBox points the fixture to empty app and theme folders, as on a new device.
func (f *backupFixture) otherBox(t *testing.T) *pluginapps.Manager {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", filepath.Join(dir, "plugin-apps"))
	t.Setenv("MUPIBOX_THEMES_DIR", filepath.Join(dir, "themes"))
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", filepath.Join(dir, "shared"))
	f.login(t)
	return pluginAppManager()
}

// login replaces the session a restore ended.
func (f *backupFixture) login(t *testing.T) {
	t.Helper()
	f.handler = f.api.Handler()
	rec := ttsRequest(t, f.handler, http.MethodPost, "/api/admin/login", `{"password":"a-safe-admin-password1"}`)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == adminSessionCookie && cookie.MaxAge > 0 {
			f.session = cookie
			return
		}
	}
	t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
}

func (f *backupFixture) restoreReport(t *testing.T, archive []byte, media bool) appRestoreReport {
	t.Helper()
	rec := f.restore(t, archive, media)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Apps *appRestoreReport `json:"apps"`
	}
	must(t, json.Unmarshal(rec.Body.Bytes(), &body))
	if body.Apps == nil {
		t.Fatalf("no report about the apps: %s", rec.Body.String())
	}
	return *body.Apps
}

func reportIDs(items []restoredItem) string {
	out := []string{}
	for _, item := range items {
		out = append(out, strings.TrimSuffix(item.ID+":"+item.Reason, ":"))
	}
	return strings.Join(out, " ")
}

// rewriteBackup changes a backup the way a stranger could.
func rewriteBackup(t *testing.T, archive []byte, change map[string][]byte) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	must(t, err)
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	put := func(name string, content []byte) {
		target, err := writer.Create(name)
		must(t, err)
		_, err = target.Write(content)
		must(t, err)
	}
	done := map[string]bool{}
	for _, entry := range reader.File {
		content, replaced := change[entry.Name]
		if !replaced {
			source, err := entry.Open()
			must(t, err)
			content, err = io.ReadAll(source)
			must(t, err)
		}
		done[entry.Name] = true
		if !replaced || content != nil {
			put(entry.Name, content)
		}
	}
	for name, content := range change {
		if !done[name] && content != nil {
			put(name, content)
		}
	}
	must(t, writer.Close())
	return out.Bytes()
}

func backupEntry(t *testing.T, archive []byte, name string) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	must(t, err)
	file, err := reader.Open(name)
	must(t, err)
	defer file.Close()
	content, err := io.ReadAll(file)
	must(t, err)
	return content
}

func TestBackupBringsAppsToAnotherBox(t *testing.T) {
	f := newBackupFixture(t)
	manager := pluginAppManager()
	installTestApp(t, "community.game", "1.2.0", "audio")
	installTestApp(t, "community.off", "1.0.0")
	lamp := integrationManifest("community.lamp", "homeassistant")
	lamp.Integrations = []pluginapps.Integration{{Point: "smart-home", Use: "homeassistant"}}
	_, err := manager.Install(manifestPackage(t, lamp), lamp.Permissions)
	must(t, err)
	must(t, manager.SetEnabled("community.off", false))
	must(t, manager.StorageSet("community.game", "progress", json.RawMessage(`{"level":7}`)))
	_, err = manager.AppPermissionGrantsSet("community.game", "audio", false)
	must(t, err)
	settings, err := manager.Settings("community.game")
	must(t, err)
	settings.Category = "learning"
	_, err = manager.SetSettings("community.game", settings)
	must(t, err)
	must(t, manager.SetAutostart("community.game"))
	badge := integrationManifest("community.badge", "storage")
	badge.StatusBar = &pluginapps.StatusBar{Icons: []pluginapps.StatusBarIcon{{ID: "on", Symbol: "light", Label: "On"}}}
	_, err = manager.Install(manifestPackage(t, badge), badge.Permissions)
	must(t, err)
	must(t, manager.SetStatusBarGrant("community.badge", badge.StatusBar.Fingerprint(), true, []string{"mia"}))
	shared := func() string { return filepath.Join(pluginSharedRoot(), "community.game") }
	writeFixtureFile(t, nil, filepath.Join(shared(), "recordings", "Oma liest.ogg"), "voice")
	writeFixtureFile(t, nil, filepath.Join(shared(), ".admin-trash", "old.ogg"), "deleted")
	writeFixtureFile(t, nil, filepath.Join(pluginSharedRoot(), "notes.txt"), "no app")
	photo := filepath.Join(manager.Root, "data", "community.game", "photos", testBackupPhoto)
	writeFixtureFile(t, nil, photo, string(testPhoto(t)))
	// None of these may travel.
	writeFixtureFile(t, nil, filepath.Join(manager.Root, "data", "community.game", ".admin", "qt-runtime-approval.json"), `{"approved":true}`)
	writeFixtureFile(t, nil, filepath.Join(manager.Root, "security", "qt-runtime-consent.json"), `{"enabled":true}`)
	writeFixtureFile(t, nil, filepath.Join(manager.Root, "web-devices.json"), `[]`)
	writeFixtureFile(t, nil, filepath.Join(manager.Root, "backup-community.game-old", "manifest.json"), `{}`)
	must(t, os.Symlink(f.api.BackupDir, filepath.Join(manager.Root, "data", "community.game", "link.json")))
	theme, err := os.ReadFile("../themepacks/testdata-sternenreise.mupitheme")
	must(t, err)
	pack, err := themePackManager().Install(theme)
	must(t, err)
	const token = "secret-long-lived-token"
	must(t, saveChildHAConfig(childHAConfig{Enabled: true, URL: "http://192.168.7.9:8123", Token: token, Entities: []childHAEntity{{ID: "light.bed", Name: "Bed", Actions: []string{"turn_on"}}}}))

	archive := f.download(t, true)
	names := zipNames(t, archive)
	for _, name := range names {
		for _, forbidden := range []string{"qt-runtime", "web-devices", "backup-community", "link.json", "admin-trash", "notes.txt"} {
			if strings.Contains(name, forbidden) {
				t.Errorf("backup contains %s", name)
			}
		}
		if strings.HasPrefix(name, backupAppsPrefix) || strings.HasPrefix(name, backupIntegrations) {
			if bytes.Contains(backupEntry(t, archive, name), []byte(token)) {
				t.Errorf("%s contains the token", name)
			}
		}
	}
	if joined := strings.Join(names, "\n"); !strings.Contains(joined, "photos/"+testBackupPhoto) {
		t.Fatalf("the photo is missing:\n%s", joined)
	}
	if small := strings.Join(zipNames(t, f.download(t, false)), "\n"); strings.Contains(small, testBackupPhoto) || strings.Contains(small, "Oma liest") {
		t.Error("a backup without media contains photos or recordings")
	}

	manager = f.otherBox(t)
	report := f.restoreReport(t, archive, true)
	if got := reportIDs(report.Installed); got != "community.badge community.game community.lamp community.off" {
		t.Errorf("installed: %s", got)
	}
	if got := reportIDs(report.Off); got != "community.lamp:setup" {
		t.Errorf("waiting: %s", got)
	}
	if len(report.Skipped)+len(report.Problems)+len(report.Kept) != 0 || !report.HomeAssistantToken {
		t.Errorf("report: %+v", report)
	}
	enabled := map[string]bool{}
	apps, err := manager.List()
	must(t, err)
	for _, app := range apps {
		enabled[app.ID] = app.Enabled
	}
	if len(enabled) != 4 || !enabled["community.game"] || enabled["community.off"] || enabled["community.lamp"] {
		t.Errorf("apps after the restore: %v", enabled)
	}
	if permissions, err := manager.EffectivePermissions("community.game"); err != nil || strings.Join(permissions, " ") != "storage" {
		t.Errorf("a revoked permission came back: %v %v", permissions, err)
	}
	if raw, err := manager.StorageGet("community.game", "progress"); err != nil || string(raw) != `{"level":7}` {
		t.Errorf("progress: %s %v", raw, err)
	}
	if settings, err := manager.Settings("community.game"); err != nil || settings.Category != "learning" {
		t.Errorf("settings: %+v %v", settings, err)
	}
	if id, err := manager.Autostart(); err != nil || id != "community.game" {
		t.Errorf("autostart: %q %v", id, err)
	}
	if photos, err := manager.PhotosList("community.game"); err != nil || len(photos) != 1 {
		t.Errorf("photos: %v %v", photos, err)
	}
	if raw, err := os.ReadFile(filepath.Join(shared(), "recordings", "Oma liest.ogg")); err != nil || string(raw) != "voice" {
		t.Errorf("recording: %q %v", raw, err)
	}
	app, err := manager.Lookup("community.badge")
	must(t, err)
	if grant, ok := manager.StatusBarGrantFor(app); !ok || strings.Join(grant.Profiles, " ") != "mia" {
		t.Errorf("status bar: %+v %v", grant, ok)
	}
	if _, err := themePackManager().Lookup(pack.ID); err != nil {
		t.Errorf("theme: %v", err)
	}
	if cfg, err := loadChildHAConfig(); err != nil || cfg.Enabled || cfg.Token != "" || cfg.URL != "http://192.168.7.9:8123" || len(cfg.Entities) != 1 {
		t.Errorf("Home Assistant: %+v %v", cfg, err)
	}
}

func TestRestoreNeverPutsAnOlderAppInPlace(t *testing.T) {
	f := newBackupFixture(t)
	manager := pluginAppManager()
	installTestApp(t, "community.newer", "1.0.0")
	installTestApp(t, "community.older", "2.0.0", "camera")
	installTestApp(t, "community.same", "1.0.0")
	settings, _, err := f.db.LoadBoxSettings()
	must(t, err)
	settings.ParentalControl.CameraApprovedApps = []string{"community.newer", "community.older", "community.same"}
	must(t, f.db.SaveBoxSettings(settings))
	must(t, saveChildHAConfig(childHAConfig{Enabled: true, URL: "http://192.168.7.9:8123", Token: "old", Entities: []childHAEntity{}}))
	archive := f.download(t, false)

	manager = f.otherBox(t)
	installTestApp(t, "community.newer", "1.5.0")
	installTestApp(t, "community.older", "1.0.0")
	installTestApp(t, "community.same", "1.0.0")
	installTestApp(t, "community.unknown", "1.0.0")
	must(t, manager.SetEnabled("community.newer", false))
	must(t, manager.SetEnabled("community.same", false))
	must(t, saveChildHAConfig(childHAConfig{Enabled: false, URL: "http://192.168.7.9:8123", Token: "current", Entities: []childHAEntity{}}))
	report := f.restoreReport(t, archive, false)
	if got := reportIDs(report.Kept) + "|" + reportIDs(report.Installed); got != "community.newer community.same|community.older" {
		t.Errorf("report: %s", got)
	}
	want := map[string]string{"community.newer": "1.5.0 false", "community.older": "2.0.0 true", "community.same": "1.0.0 true", "community.unknown": "1.0.0 true"}
	apps, err := manager.List()
	must(t, err)
	for _, app := range apps {
		if got := app.Version + map[bool]string{true: " true", false: " false"}[app.Enabled]; got != want[app.ID] {
			t.Errorf("%s: %s, want %s", app.ID, got, want[app.ID])
		}
	}
	if len(apps) != len(want) {
		t.Errorf("%d apps", len(apps))
	}
	// The approval was given for the version in the backup, and an app that
	// was installed anew asks again.
	settings, _, err = f.db.LoadBoxSettings()
	must(t, err)
	if got := strings.Join(settings.ParentalControl.CameraApprovedApps, " "); got != "community.same" {
		t.Errorf("camera approvals: %s", got)
	}
	// Same server: the box keeps its own token.
	if cfg, err := loadChildHAConfig(); err != nil || cfg.Token != "current" || !cfg.Enabled || report.HomeAssistantToken {
		t.Errorf("Home Assistant: %+v %v", cfg, err)
	}
}

func TestRestoreNeverGrantsPermissions(t *testing.T) {
	f := newBackupFixture(t)
	manager := pluginAppManager()
	installTestApp(t, "community.game", "1.0.0", "audio", "camera")
	_, err := manager.AppPermissionGrantsSet("community.game", "audio", false)
	must(t, err)
	archive := f.download(t, false)
	grants := backupAppData + "community.game/.admin/permission-grants.json"
	archive = rewriteBackup(t, archive, map[string][]byte{
		grants:              []byte(`{"revoked":["audio"],"approvedRecording":true,"approvedLibrary":true}`),
		backupHomeAssistant: []byte(`{"enabled":true,"url":"http://192.168.7.66:8123","token":"foreign","entities":[]}`),
	})
	_, err = manager.AppPermissionGrantsSet("community.game", "audio", true)
	must(t, err)
	_, err = manager.AppPermissionGrantsSet("community.game", "camera", false)
	must(t, err)
	f.restoreReport(t, archive, false)
	if permissions, err := manager.EffectivePermissions("community.game"); err != nil || strings.Join(permissions, " ") != "storage" {
		t.Errorf("permissions: %v %v", permissions, err)
	}
	raw, err := os.ReadFile(filepath.Join(manager.Root, "data", "community.game", ".admin", "permission-grants.json"))
	if err != nil || strings.Contains(string(raw), "approved") {
		t.Errorf("approvals from the file were taken over: %s %v", raw, err)
	}
	if cfg, err := loadChildHAConfig(); err != nil || cfg.Token != "" || cfg.Enabled {
		t.Errorf("a token from the file was taken over: %+v %v", cfg, err)
	}
}

func TestRestoreRejectsManipulatedApps(t *testing.T) {
	f := newBackupFixture(t)
	installTestApp(t, "community.game", "1.0.0")
	archive := f.download(t, false)
	settings, _, err := f.db.LoadBoxSettings()
	must(t, err)
	settings.Audio.MaxVolume = 41
	must(t, f.db.SaveBoxSettings(settings))
	manager := pluginAppManager()
	data := backupAppData + "community.game/"
	pack := backupAppPackages + "community.game" + backupAppExtension
	index := func(edit func(*backupAppIndex)) []byte {
		var list backupAppIndex
		must(t, json.Unmarshal(backupEntry(t, archive, backupAppsIndex), &list))
		edit(&list)
		raw, err := json.Marshal(list)
		must(t, err)
		return raw
	}
	for name, change := range map[string]map[string][]byte{
		"Qt approval":        {data + ".admin/qt-runtime-approval.json": []byte(`{}`)},
		"path upwards":       {data + "../../security/x.json": []byte(`{}`)},
		"marker file":        {backupAppsPrefix + "installed/community.game/.signed-notes": []byte(`x`)},
		"raw app file":       {backupAppsPrefix + "installed/community.game/index.html": []byte(`x`)},
		"strange data":       {data + "run.sh": []byte(`x`)},
		"data too large":     {data + "big.json": bytes.Repeat([]byte("1"), 65537)},
		"invalid app ID":     {backupAppData + "Community/x.json": []byte(`{}`)},
		"package too large":  {pack: make([]byte, pluginapps.MaxArchiveBytes+1)},
		"another app inside": {pack: appWithVersion(t, "community.evil", "1.0.0")},
		"another version":    {pack: appWithVersion(t, "community.game", "9.0.0")},
		"unlisted package":   {backupAppPackages + "community.evil" + backupAppExtension: appWithVersion(t, "community.evil", "1.0.0")},
		"listed twice":       {backupAppsIndex: index(func(list *backupAppIndex) { list.Apps = append(list.Apps, list.Apps[0]) })},
		"missing package":    {pack: nil},
		"missing index":      {backupAppsIndex: nil},
		"broken index":       {backupAppsIndex: []byte(`[`)},
		"newer index":        {backupAppsIndex: index(func(list *backupAppIndex) { list.Schema = 2 })},
		"wrong theme":        {backupThemesPrefix + "a.b" + backupThemeExtension: mustRead(t, "../themepacks/testdata-sternenreise.mupitheme")},
		"shared top level":   {backupAppShared + "x.txt": []byte(`x`)},
		"shared hidden":      {backupAppShared + "community.game/.admin-trash/x.txt": []byte(`x`)},
		"file for later":     {backupAppsPrefix + "extras.json": []byte(`{}`)},
	} {
		t.Run(name, func(t *testing.T) {
			rec := f.restore(t, rewriteBackup(t, archive, change), true)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if now, _, err := f.db.LoadBoxSettings(); err != nil || now.Audio.MaxVolume != 41 {
				t.Errorf("settings were changed: %d %v", now.Audio.MaxVolume, err)
			}
			if app, err := manager.Lookup("community.game"); err != nil || app.Version != "1.0.0" || !app.Enabled {
				t.Errorf("the installed app was changed: %+v %v", app, err)
			}
			if _, err := manager.Lookup("community.evil"); err == nil {
				t.Error("a foreign app was installed")
			}
		})
	}
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(name)
	must(t, err)
	return raw
}

func TestRestoreLeavesOutWhatDoesNotRun(t *testing.T) {
	f := newBackupFixture(t)
	f.api.Version = "1.2.0"
	for _, id := range []string{"community.future", "community.good", "community.rotten"} {
		installTestApp(t, id, "1.0.0")
		must(t, pluginAppManager().StorageSet(id, "x", json.RawMessage(`1`)))
	}
	notes := filepath.Join(pluginAppManager().Root, "installed", pluginapps.NotesID)
	writeFixtureFile(t, nil, filepath.Join(notes, "manifest.json"), `{"apiVersion":"1","id":"`+pluginapps.NotesID+`","name":"Lost Notes","category":"games","version":"0.1.0","runtime":"qtquick","entry":"MupiNotesCommunity.qml","permissions":["audio","controller","storage"]}`)
	writeFixtureFile(t, nil, filepath.Join(notes, ".signed-notes"), "")
	archive := f.download(t, false)
	if joined := strings.Join(zipNames(t, archive), "\n"); strings.Contains(joined, pluginapps.NotesID+backupAppExtension) {
		t.Fatalf("Lost Notes was packed without its signature:\n%s", joined)
	}
	future := integrationManifest("community.future", "storage")
	future.Requires = &pluginapps.Requires{NG: "9.0.0"}
	archive = rewriteBackup(t, archive, map[string][]byte{
		backupAppPackages + "community.future" + backupAppExtension: manifestPackage(t, future),
		backupAppPackages + "community.rotten" + backupAppExtension: []byte("no archive"),
	})
	manager := f.otherBox(t)
	report := f.restoreReport(t, archive, false)
	if got := reportIDs(report.Skipped); !strings.Contains(got, "community.future:incompatible") || !strings.Contains(got, "community.rotten:invalid") || !strings.Contains(got, pluginapps.NotesID+":store") {
		t.Errorf("skipped: %s", got)
	}
	if got := reportIDs(report.Installed); got != "community.good" {
		t.Errorf("installed: %s", got)
	}
	// Installed later on, the app finds its data.
	if _, err := os.Stat(filepath.Join(manager.Root, "data", "community.future", "x.json")); err != nil {
		t.Error(err)
	}
}

func TestFailedRestoreOfAnAppIsSafe(t *testing.T) {
	f := newBackupFixture(t)
	installTestApp(t, "community.game", "2.0.0", "audio")
	installTestApp(t, "community.strict", "2.0.0", "audio")
	_, err := pluginAppManager().AppPermissionGrantsSet("community.strict", "audio", false)
	must(t, err)
	archive := f.download(t, false)
	manager := f.otherBox(t)
	installTestApp(t, "community.game", "1.0.0", "audio")
	installTestApp(t, "community.strict", "1.0.0", "audio")
	// A file in the way of the old version stops the exchange, and unreadable
	// permissions cannot be merged.
	writeFixtureFile(t, nil, filepath.Join(manager.Root, "data", "community.game", ".admin", "permission-grants.json"), `{"revoked":[],"approvedLibrary":true}`)
	must(t, os.Mkdir(filepath.Join(manager.Root, "data", "community.game", ".admin", ".restore-permission-grants.json.tmp"), 0700))
	writeFixtureFile(t, nil, filepath.Join(manager.Root, "data", "community.game", ".admin", ".restore-permission-grants.json.tmp", "x"), "x")
	writeFixtureFile(t, nil, filepath.Join(manager.Root, "data", "community.strict", ".admin", "permission-grants.json"), `{`)
	report := f.restoreReport(t, archive, false)
	if got := reportIDs(report.Problems) + "|" + reportIDs(report.Kept); got != "community.game:failed community.strict:failed|community.game community.strict" {
		t.Errorf("report: %s", got)
	}
	if app, err := manager.Lookup("community.game"); err != nil || app.Version != "1.0.0" || !app.Enabled {
		t.Errorf("the old version should run on: %+v %v", app, err)
	}
	if app, err := manager.Lookup("community.strict"); err != nil || app.Enabled {
		t.Errorf("without its revoked permissions the app must stay off: %+v %v", app, err)
	}
}

func TestContentsBackupContainsNoApps(t *testing.T) {
	f := newBackupFixture(t)
	installTestApp(t, "community.game", "1.0.0")
	writeFixtureFile(t, nil, filepath.Join(pluginAppManager().Root, "data", "community.game", "photos", testBackupPhoto), string(testPhoto(t)))
	writeFixtureFile(t, nil, filepath.Join(pluginSharedRoot(), "community.game", "recordings", "a.ogg"), "voice")
	full := f.download(t, true)
	request := f.downloadQuery(t, "include_media=true&contents_only=true")
	for _, name := range zipNames(t, request) {
		for _, prefix := range []string{backupAppsPrefix, backupThemesPrefix, backupIntegrations} {
			if strings.HasPrefix(name, prefix) {
				t.Errorf("a backup for others contains %s", name)
			}
		}
	}
	manager := f.otherBox(t)
	rec := f.restoreQuery(t, full, "include_media=true&contents_only=true")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "community.game") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if apps, err := manager.List(); err != nil || len(apps) != 0 {
		t.Errorf("apps: %v %v", apps, err)
	}
}

func TestRestoreOfALaterBackup(t *testing.T) {
	f := newBackupFixture(t)
	installTestApp(t, "community.game", "1.0.0")
	archive := rewriteBackup(t, f.download(t, false), map[string][]byte{backupIntegrations + "future.json": []byte(`{}`)})
	f.restoreReport(t, archive, false)
	f.login(t)
	archive = rewriteBackup(t, archive, map[string][]byte{
		backupAppsIndex:                    []byte(`{"schema":2,"apps":[]}`),
		backupAppsPrefix + "extras/a.json": []byte(`{}`),
	})
	if rec := f.restore(t, archive, false); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "update this box first") {
		t.Errorf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSharedFilesThatCannotBeWrittenAreReported(t *testing.T) {
	f := newBackupFixture(t)
	installTestApp(t, "community.game", "1.0.0")
	writeFixtureFile(t, nil, filepath.Join(pluginSharedRoot(), "community.game", "books", "a.txt"), "x")
	archive := f.download(t, true)
	f.otherBox(t)
	outside := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(pluginSharedRoot(), "community.game"), 0755))
	must(t, os.Symlink(outside, filepath.Join(pluginSharedRoot(), "community.game", "books")))
	report := f.restoreReport(t, archive, true)
	if got := reportIDs(report.Installed) + "|" + reportIDs(report.Problems); got != "community.game|community.game:failed" {
		t.Errorf("report: %s", got)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("written through a link: %v %v", entries, err)
	}
}

func TestOldBackupLeavesAppsAlone(t *testing.T) {
	f := newBackupFixture(t)
	installTestApp(t, "community.game", "1.0.0")
	must(t, pluginAppManager().SetAutostart("community.game"))
	archive := rewriteBackup(t, f.download(t, false), map[string][]byte{
		backupAppsIndex: nil, backupAppPackages + "community.game" + backupAppExtension: nil,
	})
	rec := f.restore(t, archive, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"apps":null`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if id, err := pluginAppManager().Autostart(); err != nil || id != "community.game" {
		t.Errorf("autostart: %q %v", id, err)
	}
}

func TestAppsNeedAnAdminPasswordInTheBackup(t *testing.T) {
	f := newBackupFixture(t)
	installTestApp(t, "community.game", "1.0.0")
	archive := f.download(t, false)
	database := filepath.Join(t.TempDir(), "open.db")
	must(t, os.WriteFile(database, backupEntry(t, archive, "database/mupibox.db"), 0600))
	db, err := store.Open(database)
	must(t, err)
	must(t, db.SaveAdminPasswordHash(""))
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	must(t, db.Snapshot(snapshot))
	must(t, db.Close())
	archive = rewriteBackup(t, archive, map[string][]byte{"database/mupibox.db": mustRead(t, snapshot)})
	manager := f.otherBox(t)
	report := f.restoreReport(t, archive, false)
	if got := reportIDs(report.Skipped); got != "community.game:password" {
		t.Errorf("skipped: %s", got)
	}
	if apps, err := manager.List(); err != nil || len(apps) != 0 {
		t.Errorf("apps: %v %v", apps, err)
	}
}

func TestRestoreAndAppUpdateExcludeEachOther(t *testing.T) {
	f := newBackupFixture(t)
	archive := f.download(t, false)
	if !f.api.pluginUpdates.start(nil) {
		t.Fatal("cannot start")
	}
	if rec := f.restore(t, archive, false); rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
