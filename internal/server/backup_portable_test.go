package server

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestPortableContentsBackupPreservesTargetConfiguration(t *testing.T) {
	f := newBackupFixture(t)
	source := store.Navigation{Categories: []store.Category{{ID: "stories", Labels: map[string]string{"de": "Hörspiele"}, Rows: []store.Row{{ID: "artists", Provider: "spotify", Labels: map[string]string{"de": "Artists"}}}}}}
	if err := f.db.SaveNavigation(source); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "artists", ProviderType: "artist", ProviderID: "artist1", ProviderName: "Test Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.ReplaceHiddenSpotifyArtistAlbums("artist1", []string{"album3"}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetSpotifyCache("artist-crawl", "artist1", `{"albums":[{"id":"album1"}],"complete":true}`, time.Hour); err != nil {
		t.Fatal(err)
	}
	// Resume of an imported album needs its track order, which legacy full
	// restores intentionally did not carry into the receiving box's cache.
	if err := f.db.SetSpotifyCache("album-tracks", "album1", `[{"uri":"spotify:track:chapter1"},{"uri":"spotify:track:chapter2"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	// The cache also contains machine-specific rate-limit state and Spotify
	// options; neither may travel in a portable contents archive.
	if err := f.db.SetSpotifyCache("ratelimit", "block", "2027-01-01T00:00:00Z", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetSpotifyCache("settings", "metadata-source", `"api"`, time.Hour); err != nil {
		t.Fatal(err)
	}
	privateProgress := store.Progress{Provider: "local", MediaID: "story/chapter2.mp3", ContextID: "story", PositionMS: 42000, DurationMS: 180000, ItemIndex: 1}
	if err := f.db.SaveProgress(privateProgress); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/admin/backup?contents_only=true", nil)
	request.AddCookie(f.session)
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		t.Fatalf("download=%d %s", recorder.Code, recorder.Body.String())
	}
	archive := recorder.Body.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var snapshot []byte
	for _, z := range zr.File {
		if strings.HasPrefix(z.Name, "files/state/") || strings.HasPrefix(z.Name, "files/sounds/") || strings.HasPrefix(z.Name, "media/") {
			t.Fatalf("portable backup leaked machine-specific file: %s", z.Name)
		}
		if z.Name == "manifest.json" {
			r, _ := z.Open()
			var m backupManifest
			err = json.NewDecoder(r).Decode(&m)
			r.Close()
			if err != nil || !m.ContentsOnly {
				t.Fatalf("manifest: %+v %v", m, err)
			}
		}
		if z.Name == "database/mupibox.db" {
			r, _ := z.Open()
			snapshot, err = io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(snapshot) == 0 {
		t.Fatal("missing portable database")
	}
	dbfile := filepath.Join(t.TempDir(), "export.db")
	if err := os.WriteFile(dbfile, snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	exported, err := sql.Open("sqlite3", dbfile)
	if err != nil {
		t.Fatal(err)
	}
	defer exported.Close()
	for _, table := range []string{"settings", "playback_progress", "admin_sessions", "rfid_bindings", "battery_samples"} {
		var count int
		if err = exported.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("sensitive data in %s: %d (%v)", table, count, err)
		}
	}
	var cached int
	if err = exported.QueryRow("SELECT COUNT(*) FROM spotify_metadata_cache WHERE provider_type='artist-crawl'").Scan(&cached); err != nil || cached != 1 {
		t.Fatalf("album cache not transferred: %d %v", cached, err)
	}
	if err = exported.QueryRow("SELECT COUNT(*) FROM spotify_metadata_cache WHERE provider_type IN ('ratelimit','settings')").Scan(&cached); err != nil || cached != 0 {
		t.Fatalf("device-specific Spotify state leaked: %d %v", cached, err)
	}

	// Configure the receiver differently: never overwrite these settings.
	privateProgress.PositionMS = 65000
	if err := f.db.SaveProgress(privateProgress); err != nil {
		t.Fatal(err)
	}
	receiver := store.BoxSettings{Language: "en", AdminLanguage: "en", Audio: store.AudioSettings{StartupVolume: 12, MaxVolume: 45}, Display: store.DisplaySettings{Brightness: 55, UISize: "normal"}, Theme: "modern-dark"}
	if err = f.db.SaveBoxSettings(receiver); err != nil {
		t.Fatal(err)
	}
	if err = f.db.SetSpotifyCache("ratelimit", "block", "local-limit", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err = f.db.SetSpotifyCache("settings", "metadata-source", `"auto"`, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err = f.db.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "other", Labels: map[string]string{"de": "Andere"}}}}); err != nil {
		t.Fatal(err)
	}
	restored := f.restore(t, archive, false)
	if restored.Code != 200 {
		t.Fatalf("import=%d %s", restored.Code, restored.Body.String())
	}
	if !strings.Contains(restored.Body.String(), `"contents_only":true`) || !strings.Contains(restored.Body.String(), `"login_required":false`) {
		t.Fatal(restored.Body.String())
	}
	got, found, err := f.db.LoadBoxSettings()
	if err != nil || !found || got.Language != "en" || got.Audio.MaxVolume != 45 {
		t.Fatalf("settings changed: %+v %v", got, err)
	}
	nav, err := f.db.LoadNavigation()
	if err != nil || len(nav.Categories) != 1 || nav.Categories[0].ID != "stories" {
		t.Fatalf("library not restored: %+v %v", nav, err)
	}
	hidden, err := f.db.HiddenSpotifyArtistAlbums("artist1")
	if err != nil || !hidden["album3"] {
		t.Fatalf("exclusions missing: %v %v", hidden, err)
	}
	if v, ok, _, err := f.db.GetSpotifyCache("album-tracks", "album1"); err != nil || !ok || !strings.Contains(v, "spotify:track:chapter2") {
		t.Fatalf("resume track ordering missing from imported album: %q, found %t, err %v", v, ok, err)
	}
	if v, ok, _, err := f.db.GetSpotifyCache("ratelimit", "block"); err != nil || !ok || v != "local-limit" {
		t.Fatalf("rate limits replaced by foreign box: %q %v", v, err)
	}
	if v, ok, _, err := f.db.GetSpotifyCache("settings", "metadata-source"); err != nil || !ok || v != `"auto"` {
		t.Fatalf("Spotify source setting changed: %q %v", v, err)
	}
	if got, ok, err := f.db.LoadProgress(privateProgress.Provider, privateProgress.AccountID, privateProgress.MediaID); err != nil || !ok || got.PositionMS != privateProgress.PositionMS {
		t.Fatalf("portable import changed private playback checkpoint: %+v %t %v", got, ok, err)
	}
}

// Old full backups always contained catalog cache bytes in their SQLite
// snapshot, but RestoreSnapshot historically skipped the whole table.
// That broke Soloist Resume and forced unnecessary artist recrawls on Box B.
func TestFullBackupRestoreMergesSpotifyAlbumResumeAndArtistCrawl(t *testing.T) {
	f := newBackupFixture(t)
	const artist, album = "mark-forster", "mark-forster-album"
	tracks := `[{"uri":"spotify:track:chapter1"},{"uri":"spotify:track:chapter2"}]`
	crawl := `{"albums":[{"id":"mark-forster-album","name":"Album"}],"complete":true}`
	if err := f.db.SetSpotifyCache("album-tracks", album, tracks, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetSpotifyCache("artist-crawl", artist, crawl, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	// Device-specific cache must be left behind even for old full backups.
	if err := f.db.SetSpotifyCache("ratelimit", "block", "source-quota", time.Hour); err != nil {
		t.Fatal(err)
	}
	archive := f.download(t, false)
	if err := f.db.SetSpotifyCache("album-tracks", album, `[]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetSpotifyCache("artist-crawl", artist, `{"albums":[],"complete":false}`, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetSpotifyCache("ratelimit", "block", "receiver-quota", time.Hour); err != nil {
		t.Fatal(err)
	}
	rec := f.restore(t, archive, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("full restore status=%d: %s", rec.Code, rec.Body.String())
	}
	if value, ok, _, err := f.db.GetSpotifyCache("album-tracks", album); err != nil || !ok || value != tracks {
		t.Fatalf("imported album Resume chapter order missing: %q %t %v", value, ok, err)
	}
	if value, ok, _, err := f.db.GetSpotifyCache("artist-crawl", artist); err != nil || !ok || value != crawl {
		t.Fatalf("artist crawler missing; pointless weitere laden: %q %t %v", value, ok, err)
	}
	if value, ok, _, err := f.db.GetSpotifyCache("ratelimit", "block"); err != nil || !ok || value != "receiver-quota" {
		t.Fatalf("foreign Spotify rate limit overwritten: %q %t %v", value, ok, err)
	}
	api := &API{Store: f.db}
	idx, err := api.spotifyCachedAlbumResumeIndex("spotify:album:"+album, "spotify:track:chapter2")
	if err != nil || idx != 1 {
		t.Fatalf("imported chapter not resumable: %d %v", idx, err)
	}
}

// A full backup must preserve checkpoints even without profiles or media files.
// A portable contents export intentionally excludes personal listening data.
func TestFullBackupRestoresPlaybackCheckpoints(t *testing.T) {
	f := newBackupFixture(t)
	checkpoints := []store.Progress{
		{Provider: "local", MediaID: "story/chapter2.mp3", ContextID: "story", PositionMS: 42000, DurationMS: 180000, ItemIndex: 1},
		{Provider: "spotify", AccountID: "account-a", MediaID: "spotify:track:chapter2", ContextID: "spotify:album:story", PositionMS: 61000, DurationMS: 180000, ItemIndex: 1},
		{Provider: "spotify", AccountID: "account-b", MediaID: "spotify:track:chapter2", ContextID: "spotify:album:story", PositionMS: 81000, DurationMS: 180000, ItemIndex: 1},
		{Provider: "local", AccountID: store.ProfileProgressAccount("one", "local", ""), MediaID: "story/chapter2.mp3", ContextID: "story", PositionMS: 55000, DurationMS: 180000, ItemIndex: 1},
		{Provider: "local", AccountID: store.ProfileProgressAccount("two", "local", ""), MediaID: "story/chapter2.mp3", ContextID: "story", PositionMS: 73000, DurationMS: 180000, ItemIndex: 1},
		{Provider: "spotify", AccountID: store.ProfileProgressAccount("one", "spotify", "account-a"), MediaID: "spotify:track:chapter2", ContextID: "spotify:album:story", PositionMS: 93000, DurationMS: 180000, ItemIndex: 1},
	}
	for _, p := range checkpoints {
		if err := f.db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	full := f.download(t, false)
	for _, provider := range []string{"local", "spotify"} {
		if err := f.db.DeleteProgressByProvider(provider); err != nil {
			t.Fatal(err)
		}
	}
	if rec := f.restore(t, full, false); rec.Code != http.StatusOK {
		t.Fatalf("restore=%d %s", rec.Code, rec.Body.String())
	}
	for _, p := range checkpoints {
		got, ok, err := f.db.LoadProgress(p.Provider, p.AccountID, p.MediaID)
		if err != nil || !ok || got.PositionMS != p.PositionMS || got.ContextID != p.ContextID || got.ItemIndex != p.ItemIndex {
			t.Fatalf("checkpoint not restored: %+v %t %v", got, ok, err)
		}
	}
}
