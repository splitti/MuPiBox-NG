package server

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"mupibox/internal/artwork"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

type backupFixture struct {
	api     *API
	db      *store.Store
	handler http.Handler
	session *http.Cookie
	dir     string
	files   map[string]string // path on disk -> content
}

func writeFixtureFile(t *testing.T, files map[string]string, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if files != nil {
		files[path] = content
	}
}

// newBackupFixture builds a box with user files in every backup section
// plus files that must stay out of the backup (built-in sounds, caches in
// progress, derived links). All paths live below t.TempDir().
func newBackupFixture(t *testing.T) *backupFixture {
	t.Helper()
	dir := t.TempDir()
	originalSounds := systemSoundDir
	systemSoundDir = filepath.Join(dir, "sounds")
	t.Cleanup(func() { systemSoundDir = originalSounds })
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", filepath.Join(dir, "plugin-apps"))
	t.Setenv("MUPIBOX_THEMES_DIR", filepath.Join(dir, "themes"))
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", filepath.Join(dir, "shared"))
	state := filepath.Join(dir, "state")
	music := filepath.Join(dir, "music")
	offline := filepath.Join(dir, "offline")
	cache := artwork.New(filepath.Join(state, "artwork-cache"))
	files := map[string]string{}
	for name := range userStateFiles {
		writeFixtureFile(t, files, filepath.Join(state, name), "state "+name)
	}
	writeFixtureFile(t, nil, filepath.Join(state, "boot-splash.jpg"), "derived")
	writeFixtureFile(t, nil, filepath.Join(state, "tts", "cache.wav"), "regenerable")
	writeFixtureFile(t, files, filepath.Join(systemSoundDir, "custom_ab12.mp3"), "ID3 custom sound")
	writeFixtureFile(t, files, filepath.Join(systemSoundDir, "custom_ab12.json"), `{"name":"Mein Sound","event":"startup"}`)
	writeFixtureFile(t, nil, filepath.Join(systemSoundDir, "startup_chime.mp3"), "built-in, reinstalled by the installer")
	writeFixtureFile(t, files, filepath.Join(cache.Dir, "0123abcd.jpg"), "uploaded cover")
	writeFixtureFile(t, nil, filepath.Join(cache.Dir, "0123abcd.tmp-77"), "download in progress")
	writeFixtureFile(t, files, filepath.Join(music, "Hörspiele", "Folge 1.mp3"), "audio one")
	writeFixtureFile(t, files, filepath.Join(music, "Lieder", "Ännchen.ogg"), "audio two")
	writeFixtureFile(t, files, filepath.Join(offline, "ep1.mp3"), "offline episode")
	writeFixtureFile(t, files, filepath.Join(offline, "ep1.json"), `{"file_name":"ep1.mp3"}`)
	writeFixtureFile(t, nil, filepath.Join(offline, "ep2.part"), "partial download")

	db, err := store.Open(filepath.Join(state, "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}
	if err = db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(music)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: lib, MusicDir: music, BackupDir: filepath.Join(state, "backups"), SplashStateDir: state,
		ArtworkCache: cache, PodcastOfflineDir: offline, Version: "test"}
	handler := api.Handler()
	return &backupFixture{api: api, db: db, handler: handler, session: adminSessionForTest(t, handler), dir: dir, files: files}
}

func (f *backupFixture) download(t *testing.T, media bool) []byte {
	t.Helper()
	return f.downloadQuery(t, "include_media="+strconv.FormatBool(media))
}

func (f *backupFixture) downloadQuery(t *testing.T, query string) []byte {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/admin/backup?"+query, nil)
	request.AddCookie(f.session)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, request)
	if rec.Code != http.StatusOK {
		t.Fatalf("backup status=%d body=%s", rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func (f *backupFixture) restore(t *testing.T, archive []byte, media bool) *httptest.ResponseRecorder {
	t.Helper()
	return f.restoreQuery(t, archive, "include_media="+strconv.FormatBool(media))
}

func (f *backupFixture) restoreQuery(t *testing.T, archive []byte, query string) *httptest.ResponseRecorder {
	t.Helper()
	var upload bytes.Buffer
	writer := multipart.NewWriter(&upload)
	part, err := writer.CreateFormFile("backup", "backup.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(archive); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/restore?"+query, &upload)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.AddCookie(f.session)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, request)
	return rec
}

func zipNames(t *testing.T, archive []byte) []string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range reader.File {
		names = append(names, entry.Name)
	}
	sort.Strings(names)
	return names
}

// The backup used to hold only the database and the music folder; uploaded
// covers, splash images, custom sounds and offline podcasts were lost on a
// device change.
func TestBackupRestoresUserFilesOutsideTheDatabase(t *testing.T) {
	f := newBackupFixture(t)
	full := f.download(t, true)
	want := []string{
		"database/mupibox.db", "files/apps/index.json",
		"files/artwork/0123abcd.jpg",
		"files/offline-podcasts/ep1.json", "files/offline-podcasts/ep1.mp3",
		"files/sounds/custom_ab12.json", "files/sounds/custom_ab12.mp3",
		"files/state/app-background-custom.jpg", "files/state/app-icon.png", "files/state/custom-splash.jpg",
		"files/state/oled-boot.png", "files/state/oled-idle.png", "files/state/oled-rest.png", "files/state/oled-update.png",
		"files/state/own-battery.jpg", "files/state/own-goodbye.jpg", "files/state/own-update.jpg",
		"files/state/splash-designer-background.jpg", "files/state/splash-designer.json",
		"manifest.json",
		"media/Hörspiele/Folge 1.mp3", "media/Lieder/Ännchen.ogg",
	}
	if got := zipNames(t, full); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("backup entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, name := range zipNames(t, f.download(t, false)) {
		if strings.HasPrefix(name, "media/") || strings.HasPrefix(name, "files/offline-podcasts/") {
			t.Fatalf("settings-only backup contains %s", name)
		}
	}

	for path := range f.files {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	rec := f.restore(t, full, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	for path, content := range f.files {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Errorf("%s not restored: %q %v", path, got, err)
		}
	}
	if !strings.Contains(rec.Body.String(), `"media_files":2`) {
		t.Errorf("restore response: %s", rec.Body.String())
	}
}

// A file that disappears while the archive is streamed is simply absent;
// the walk must continue (it used to stop and still finish the ZIP).
func TestBackupSkipsFilesDeletedWhileStreaming(t *testing.T) {
	f := newBackupFixture(t)
	vanished := filepath.Join(f.api.MusicDir, "Hörspiele", "Folge 1.mp3")
	original := openBackupFile
	openBackupFile = func(name string) (*os.File, error) {
		if name == vanished {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
		return original(name)
	}
	t.Cleanup(func() { openBackupFile = original })
	names := strings.Join(zipNames(t, f.download(t, true)), "\n")
	if strings.Contains(names, "Folge 1.mp3") || !strings.Contains(names, "media/Lieder/Ännchen.ogg") || !strings.Contains(names, "files/offline-podcasts/ep1.mp3") {
		t.Fatalf("backup entries after a concurrent delete:\n%s", names)
	}
}

// Any other read error must fail the download visibly instead of sending a
// complete-looking ZIP that lacks files.
func TestBackupAbortsDownloadOnReadError(t *testing.T) {
	f := newBackupFixture(t)
	broken := filepath.Join(f.api.MusicDir, "Hörspiele", "Folge 1.mp3")
	original := openBackupFile
	openBackupFile = func(name string) (*os.File, error) {
		if name == broken {
			return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("input/output error")}
		}
		return original(name)
	}
	t.Cleanup(func() { openBackupFile = original })
	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("handler did not abort the response: %v", recovered)
			}
		}()
		request := httptest.NewRequest(http.MethodGet, "/api/admin/backup?include_media=true", nil)
		request.AddCookie(f.session)
		f.handler.ServeHTTP(rec, request)
	}()
	if _, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len())); err == nil {
		t.Fatal("aborted backup is still a readable ZIP")
	}
}

func flipStoredByte(t *testing.T, archive []byte, member string) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range reader.File {
		if entry.Name != member {
			continue
		}
		offset, err := entry.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		damaged := append([]byte(nil), archive...)
		damaged[offset] ^= 0xff
		return damaged
	}
	t.Fatalf("%s not in archive", member)
	return nil
}

// A damaged archive must be rejected before the database or any file is
// replaced (the old restore swapped the database first and then truncated
// existing media while extracting).
func TestRestoreRejectsDamagedArchiveWithoutChanges(t *testing.T) {
	f := newBackupFixture(t)
	full := f.download(t, true)
	settings, _, _ := f.db.LoadBoxSettings()
	settings.Audio.MaxVolume = 42
	if err := f.db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	track := filepath.Join(f.api.MusicDir, "Lieder", "Ännchen.ogg")
	cases := map[string][]byte{"crc": flipStoredByte(t, full, "media/Lieder/Ännchen.ogg")}
	for _, extra := range []struct{ name, entry string }{
		{"newer format", "manifest.json"},
		{"unknown state file", "files/state/evil.sh"},
		{"built-in sound", "files/sounds/startup_chime.mp3"},
		{"nested flat entry", "files/artwork/sub/x.jpg"},
	} {
		var buf bytes.Buffer
		writer := zip.NewWriter(&buf)
		reader, _ := zip.NewReader(bytes.NewReader(full), int64(len(full)))
		for _, entry := range reader.File {
			if extra.entry == "manifest.json" && entry.Name == "manifest.json" {
				continue
			}
			src, _ := entry.Open()
			dst, _ := writer.Create(entry.Name)
			_, _ = io.Copy(dst, src)
			src.Close()
		}
		dst, _ := writer.Create(extra.entry)
		_, _ = dst.Write([]byte(`{"format":3,"version":"9.9.9"}`))
		_ = writer.Close()
		cases[extra.name] = buf.Bytes()
	}
	for name, archive := range cases {
		rec := f.restore(t, archive, true)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status=%d body=%s", name, rec.Code, rec.Body.String())
		}
		if got, _, _ := f.db.LoadBoxSettings(); got.Audio.MaxVolume != 42 {
			t.Errorf("%s: rejected restore changed the settings", name)
		}
		if content, err := os.ReadFile(track); err != nil || string(content) != "audio two" {
			t.Errorf("%s: rejected restore changed %s: %q %v", name, track, content, err)
		}
	}
}

// Uploads are staged next to the pre-restore backups, not in TMPDIR: on
// DietPi /tmp is a 477 MB RAM disk and every backup with music is larger.
func TestRestoreDoesNotStageInTempDir(t *testing.T) {
	f := newBackupFixture(t)
	full := f.download(t, true)
	t.Setenv("TMPDIR", filepath.Join(f.dir, "does-not-exist"))
	if rec := f.restore(t, full, true); rec.Code != http.StatusOK {
		t.Fatalf("restore with unusable TMPDIR: status=%d body=%s", rec.Code, rec.Body.String())
	}
	entries, err := os.ReadDir(f.api.BackupDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), restoreStagingPrefix) {
			t.Errorf("staging directory %s left behind", entry.Name())
		}
	}
}

// A symlinked folder inside the music directory (for example pointing at a
// mounted share) must not let a restore write outside the music root.
func TestRestoreRefusesSymlinkedTargetDirectory(t *testing.T) {
	f := newBackupFixture(t)
	outside := filepath.Join(f.dir, "outside")
	if err := os.MkdirAll(outside, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.api.MusicDir, "Extern")); err != nil {
		t.Fatal(err)
	}
	full := f.download(t, true)
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	reader, err := zip.NewReader(bytes.NewReader(full), int64(len(full)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range reader.File {
		src, _ := entry.Open()
		dst, _ := writer.Create(entry.Name)
		_, _ = io.Copy(dst, src)
		src.Close()
	}
	dst, _ := writer.Create("media/Extern/evil.mp3")
	_, _ = dst.Write([]byte("written through the link"))
	_ = writer.Close()
	if rec := f.restore(t, buf.Bytes(), true); rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("restore wrote outside the music root: %v", entries)
	}
}

// The archive contains tokens and NAS passwords, so an unprotected
// first-run box must not hand it to any device on the LAN.
func TestBackupDownloadRequiresAdminPassword(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	get := func(cookies ...*http.Cookie) int {
		request := httptest.NewRequest(http.MethodGet, "/api/admin/backup", nil)
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		return rec.Code
	}
	if code := get(); code != http.StatusConflict {
		t.Fatalf("unprotected box: status=%d, want 409", code)
	}
	session := adminSessionForTest(t, handler)
	if code := get(); code != http.StatusUnauthorized {
		t.Fatalf("protected box without session: status=%d, want 401", code)
	}
	if code := get(session); code != http.StatusOK {
		t.Fatalf("protected box with session: status=%d, want 200", code)
	}
}
