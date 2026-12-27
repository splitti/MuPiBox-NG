package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mupibox/internal/classicmigration"
	"mupibox/internal/store"
)

func classicTestArchive(t *testing.T, dataPath string, extra map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	entries := map[string]string{
		"etc/mupibox/mupiboxconfig.json": `{"mupibox":{"host":"old","startVolume":"100"}}`,
		dataPath:                         `[{"type":"spotify","category":"music","id":"4aawyAB9vmqN3uQ7FjRGTy","title":"Album"},{"type":"radio","category":"other","id":"https://radio.example/stream","title":"Radio"},{"type":"rss","category":"other","id":"https://podcast.example/feed","artist":"Podcast"},{"type":"library","category":"audiobook","libraryPath":"audiobook/Story","title":"Story"},{"type":"unsupported","title":"Unknown"}]`,
	}
	for n, v := range extra {
		entries[n] = v
	}
	for n, v := range entries {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func classicUpload(t *testing.T, f *backupFixture, archive []byte, query string) *httptest.ResponseRecorder {
	t.Helper()
	var upload bytes.Buffer
	writer := multipart.NewWriter(&upload)
	part, err := writer.CreateFormFile("backup", "classic.zip")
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
func TestClassicRestorePreviewAndExplicitImport(t *testing.T) {
	for _, libraryPath := range []string{"home/dietpi/.mupibox/Sonos-Kids-Controller-master/server/config/data.json", "home/dietpi/.mupibox/data/library/data.json"} {
		t.Run(libraryPath, func(t *testing.T) {
			f := newBackupFixture(t)
			if err := f.db.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "existing", Labels: map[string]string{"de": "Existing"}}}}); err != nil {
				t.Fatal(err)
			}
			archive := classicTestArchive(t, libraryPath, map[string]string{"home/dietpi/MuPiBox/media/audiobook/Story/01.mp3": "ID3 test", "home/dietpi/MuPiBox/media/audiobook/Story/cover.jpg": "cover", "home/dietpi/MuPiBox/media/audiobook/Story/script.sh": "not media", "home/dietpi/MuPiBox/media/audiobook/Story/list.M3U": "not imported", "home/dietpi/MuPiBox/media/cover/random.jpg": "legacy cache"})
			rec := classicUpload(t, f, archive, "include_media=true")
			var response struct {
				Preview bool `json:"classic_preview"`
				Report  struct {
					Converted, Entries int
					Media              int `json:"media_files"`
				} `json:"report"`
			}
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &response) != nil || !response.Preview || response.Report.Converted != 4 || response.Report.Media != 2 {
				t.Fatalf("preview %d %s", rec.Code, rec.Body.String())
			}
			nav, err := f.db.LoadNavigation()
			if err != nil || len(nav.Categories) != 1 || nav.Categories[0].ID != "existing" {
				t.Fatal("preview changed database")
			}
			if _, err = os.Stat(filepath.Join(f.api.MusicDir, "audiobook", "Story", "01.mp3")); !os.IsNotExist(err) {
				t.Fatal("preview wrote media")
			}
			rec = classicUpload(t, f, archive, "include_media=true&classic_import=true")
			if rec.Code != 200 {
				t.Fatalf("restore %d %s", rec.Code, rec.Body.String())
			}
			nav, err = f.db.LoadNavigation()
			if err != nil || len(nav.Categories) != 3 {
				t.Fatalf("navigation %+v %v", nav, err)
			}
			settings, _, err := f.db.LoadBoxSettings()
			if err != nil || settings.Audio.MaxVolume != 60 {
				t.Fatalf("settings changed: %+v %v", settings.Audio, err)
			}
			sp, err := f.db.ListAllSpotifyContentItems()
			if err != nil || len(sp) != 1 || sp[0].ProviderID != "4aawyAB9vmqN3uQ7FjRGTy" {
				t.Fatalf("Spotify %+v %v", sp, err)
			}
			radios, err := f.db.ListAllRadioStations()
			if err != nil || len(radios) != 1 {
				t.Fatalf("radio %+v %v", radios, err)
			}
			audio, err := os.ReadFile(filepath.Join(f.api.MusicDir, "audiobook", "Story", "01.mp3"))
			if err != nil || string(audio) != "ID3 test" {
				t.Fatalf("media %q %v", audio, err)
			}
			for _, name := range []string{"script.sh", "list.M3U"} {
				if _, err = os.Stat(filepath.Join(f.api.MusicDir, "audiobook", "Story", name)); !os.IsNotExist(err) {
					t.Fatal("unexpected file imported")
				}
			}
		})
	}
}
func TestClassicRestoreRejectsUnsafeArchive(t *testing.T) {
	f := newBackupFixture(t)
	archive := classicTestArchive(t, "home/dietpi/.mupibox/data/library/data.json", map[string]string{"../outside": "bad"})
	rec := classicUpload(t, f, archive, "classic_import=true")
	if rec.Code != 400 {
		t.Fatalf("expected rejection, got %d: %s", rec.Code, rec.Body.String())
	}
}

// A migrated shared box, used through the server: every child sees only their
// own library, is held to their own play time and keeps their own position.
func TestClassicUsersBecomeSeparateProfiles(t *testing.T) {
	const users = "home/dietpi/.mupibox/data/users/"
	limits := func(minutes int) string {
		days := map[string]int{}
		for day := range store.ValidParentalWeekdays {
			days[day] = minutes
		}
		raw, _ := json.Marshal(map[string]any{"enabled": true, "limitsMinutes": days})
		return string(raw)
	}
	archive := classicTestArchive(t, "home/dietpi/.mupibox/data/library/data.json", map[string]string{
		"etc/mupibox/mupiboxconfig.json":                          `{"mupibox":{},"playtimeLimit":` + limits(0) + `}`,
		users + "users.json":                                      `{"version":1,"enabled":true,"current":"small","users":[{"id":"small","name":"Small"},{"id":"big","name":"Big"}]}`,
		"home/dietpi/.mupibox/data/extensions/data/nfc/tags.json": `{"tags":[{"uid":"04a1b2c3","media":{"type":"radio","id":"https://radio.example/stream","title":"Radio"}}]}`,
		users + "big/config.json":                                 `{"sections":{"playtimeLimit":` + limits(90) + `}}`,
		users + "big/library/data.json":                           `[{"type":"spotify","category":"music","id":"1111111111111111111111","title":"Big Album"},{"type":"radio","category":"other","id":"https://radio.example/big","title":"Big Radio"}]`,
	})
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := classicmigration.Read(reader)
	if err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(t.TempDir(), "mupibox.db")
	if err = plan.ApplyOffline(t.TempDir(), database, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db, Player: testPlayer(t)}
	titles := func() string {
		var out []string
		for _, category := range api.Home().Categories {
			for _, row := range category.Rows {
				for _, item := range row.Items {
					if item.Provider == "spotify" || item.Provider == "radio" {
						out = append(out, item.Title)
					}
				}
			}
		}
		sort.Strings(out)
		return strings.Join(out, "|")
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local)
	locked := func(played int64) bool {
		runtime := parentalRuntimeClone(api.parentalRuntimeSnapshot())
		runtime.ListeningSeconds[parentalDayKey(now)] = 5 * 3600 // of all children together
		runtime.Profiles[runtime.ActiveProfile].ListeningSeconds[parentalDayKey(now)] = played
		reason, _ := parentalBaseLockReason(settings.ParentalControl, runtime, now)
		return reason == "daily_limit"
	}
	if got := titles(); got != "Album|Radio" {
		t.Errorf("small sees %q", got)
	}
	if !locked(60) {
		t.Error("a day without play time is open after the migration")
	}
	// The rules live in the profiles: the display must not offer a way out.
	mux := http.NewServeMux()
	api.registerTouchProfileRoutes(mux)
	touch := func(id string) int {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8090/api/parental-control/touch-profile", strings.NewReader(`{"id":"`+id+`"}`))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	for _, id := range []string{"", "box"} {
		if code := touch(id); code == 200 || api.activeProgressProfile() != "small" {
			t.Errorf("left the profile through %q: %d", id, code)
		}
	}
	if code := touch("big"); code != 200 {
		t.Fatalf("switching on the display: %d", code)
	}
	if got := titles(); got != "Big Album|Big Radio" {
		t.Errorf("big sees %q", got)
	}
	if locked(60*60) || !locked(90*60) {
		t.Error("big is not held to 90 minutes of their own")
	}
	// Cards play for everyone, as in Classic: "Radio" is only in small's library.
	binding, found, err := db.GetRFIDBindingByTagUID("04A1B2C3")
	if err != nil || !found {
		t.Fatalf("card %v %v", found, err)
	}
	target, err := api.resolveRFIDTarget(binding)
	if err != nil {
		t.Fatal(err)
	}
	if err = api.ExecutePlaybackTarget(context.Background(), target); err != nil {
		t.Errorf("card of another profile: %v", err)
	}
	if _, _, _, id, _ := api.Player.MediaIdentity(); id != target.ID {
		t.Errorf("the card plays %q", id)
	}
}
