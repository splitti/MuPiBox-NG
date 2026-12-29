package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/timers"
)

// What the box keeps in memory must not overwrite a restored backup, whether
// it writes at the next flush, at shutdown or because parents change something.
func TestRestoreReplacesWhatIsKeptInMemory(t *testing.T) {
	type rig struct {
		api     *API
		db      *store.Store
		handler http.Handler
		session *http.Cookie
	}
	originalSounds := systemSoundDir
	systemSoundDir = t.TempDir()
	defer func() { systemSoundDir = originalSounds }()
	box := func(profile string) rig {
		dir := t.TempDir()
		t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", filepath.Join(dir, "plugin-apps"))
		t.Setenv("MUPIBOX_THEMES_DIR", filepath.Join(dir, "themes"))
		db, err := store.Open(filepath.Join(dir, "mupibox.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if err := db.SaveBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}); err != nil {
			t.Fatal(err)
		}
		api := &API{Store: db, Library: &library.Library{}, MusicDir: filepath.Join(dir, "music"), BackupDir: filepath.Join(dir, "backups"), PodcastOfflineDir: filepath.Join(dir, "offline"), Version: "test", SpotifyAuth: spotify.NewAuthManager(db)}
		if err := os.MkdirAll(api.MusicDir, 0o755); err != nil {
			t.Fatal(err)
		}
		r := rig{api: api, db: db, handler: api.Handler()}
		r.session = adminSessionForTest(t, r.handler)
		api.mutateParentalRuntime(true, func(v *store.ParentalRuntimeState) {
			v.Profiles = map[string]store.ParentalProfile{profile: {Name: profile}}
		})
		api.alarms.mu.Lock()
		if err := api.loadAlarmsLocked(); err != nil {
			t.Fatal(err)
		}
		api.commitAlarmsLocked([]timers.Alarm{{ID: profile, Time: "07:00", Enabled: true}}, timers.AlarmState{})
		api.alarms.mu.Unlock()
		if err := api.pluginTimers.set(pluginTimerKey{"community.countdown", profile, 1}, "1.0.0", time.Hour, time.Now()); err != nil {
			t.Fatal(err)
		}
		return r
	}
	check := func(name string, r rig, want string) {
		t.Helper()
		if _, ok := r.api.parentalRuntimeSnapshot().Profiles[want]; !ok {
			t.Errorf("%s: profile %s is not active", name, want)
		}
		// A change after the restore writes the whole state back.
		r.api.mutateParentalRuntime(true, func(v *store.ParentalRuntimeState) { v.DailyExtensionMinutes["2026-01-01"]++ })
		r.api.flushParentalRuntime()
		stored, err := r.db.LoadParentalRuntime()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := stored.Profiles[want]; !ok || len(stored.Profiles) != 1 {
			t.Errorf("%s: stored profiles %v, want %s", name, stored.Profiles, want)
		}
		r.api.alarms.mu.Lock()
		if err := r.api.loadAlarmsLocked(); err != nil || len(r.api.alarms.list) != 1 || r.api.alarms.list[0].ID != want {
			t.Errorf("%s: alarms %v (%v), want %s", name, r.api.alarms.list, err, want)
		}
		r.api.alarms.mu.Unlock()
		pending := r.api.pluginTimers.pending()
		if _, ok := pending[pluginTimerKey{"community.countdown", want, 1}]; !ok || len(pending) != 1 {
			t.Errorf("%s: app timers %v, want %s", name, pending, want)
		}
	}
	old := box("saved")
	if err := old.db.SaveSpotifyRefreshToken("synthetic-token"); err != nil {
		t.Fatal(err)
	}
	if err := old.db.SaveSpotifyClientSecret("synthetic-secret"); err != nil {
		t.Fatal(err)
	}
	download := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/api/admin/backup", nil)
	request.AddCookie(old.session)
	old.handler.ServeHTTP(download, request)
	if download.Code != 200 {
		t.Fatal(download.Code, download.Body.String())
	}
	fresh := box("before")
	check("before the restore", fresh, "before")
	body, contentType := restoreUpload(t, download.Body.Bytes())
	request = httptest.NewRequest("POST", "/api/admin/restore", body)
	request.Header.Set("Content-Type", contentType)
	request.AddCookie(fresh.session)
	restore := httptest.NewRecorder()
	fresh.handler.ServeHTTP(restore, request)
	if restore.Code != 200 {
		t.Fatal(restore.Code, restore.Body.String())
	}
	check("after the restore", fresh, "saved")
	// The child the backup does not know waits in the bin.
	if libs, err := fresh.db.LoadChildLibraries(); err != nil || len(libs.Bin) != 1 || libs.Bin["before"].Profile.Name == "" {
		t.Errorf("bin after the restore: %+v %v", libs.Bin, err)
	}
	if !fresh.api.SpotifyAuth.Connected() || !fresh.api.SpotifyAuth.HasClientSecret() {
		t.Error("the restored Spotify account is not in use")
	}
	// The way back after a failed restore uses the same path.
	safety, err := filepath.Glob(filepath.Join(fresh.api.BackupDir, "pre-restore-*.db"))
	if err != nil || len(safety) != 1 {
		t.Fatal(safety, err)
	}
	if err := fresh.api.swapDatabase(func() error { return fresh.db.RestoreSnapshot(safety[0]) }); err != nil {
		t.Fatal(err)
	}
	check("after the return", fresh, "before")
	if fresh.api.SpotifyAuth.Connected() {
		t.Error("the Spotify account of the backup is still in use")
	}
}

func restoreUpload(t *testing.T, archive []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	const boundary = "restore-test"
	body.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"backup\"; filename=\"backup.zip\"\r\nContent-Type: application/zip\r\n\r\n")
	body.Write(archive)
	body.WriteString("\r\n--" + boundary + "--\r\n")
	return &body, "multipart/form-data; boundary=" + boundary
}
