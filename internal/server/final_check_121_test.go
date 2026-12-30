package server

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

// adminRoutesInSource lists every admin route of this package, so a route
// added later is checked without anybody remembering it.
func adminRoutesInSource(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`"((?:GET|POST|PUT|PATCH|DELETE) /api/admin/[^"]*)"`)
	wildcard := regexp.MustCompile(`\{[^}]*\}`)
	seen := map[string]bool{}
	var routes []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range pattern.FindAllStringSubmatch(string(raw), -1) {
			route := wildcard.ReplaceAllString(m[1], "x")
			if !seen[route] {
				seen[route] = true
				routes = append(routes, route)
			}
		}
	}
	return routes
}

func TestEveryAdminRouteNeedsALogin(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	if err := db.SaveAdminPasswordHash("synthetic-hash"); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	routes := adminRoutesInSource(t)
	if len(routes) < 200 {
		t.Fatalf("only %d routes found: the search no longer fits the source", len(routes))
	}
	open := map[string]bool{"GET /api/admin/auth": true, "POST /api/admin/login": true}
	for _, route := range routes {
		if open[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		// The display on the box itself has no special right here.
		for _, remote := range []string{"192.0.2.50:41000", "127.0.0.1:41000"} {
			for _, session := range []string{"", "forged"} {
				r := httptest.NewRequest(method, path, strings.NewReader("{}"))
				r.RemoteAddr = remote
				r.Header.Set("Content-Type", "application/json")
				if session != "" {
					r.AddCookie(&http.Cookie{Name: adminSessionCookieName(r), Value: session})
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != http.StatusUnauthorized {
					t.Errorf("%s from %s (session %q): %d", route, remote, session, w.Code)
				}
			}
		}
	}
}

func TestOwnPicturesNeedALoginFromTheLAN(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	if err := db.SaveAdminPasswordHash("synthetic-hash"); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	for remote, refused := range map[string]bool{"192.0.2.50:41000": true, "127.0.0.1:41000": false} {
		r := httptest.NewRequest("GET", "/api/own-screens/boot", nil)
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if (w.Code == http.StatusUnauthorized) != refused {
			t.Errorf("from %s: %d", remote, w.Code)
		}
	}
}

// While a title may finish the box stays locked: no command may start or
// change to anything else, whichever way it comes.
func TestNothingStartsWhileATitleFinishes(t *testing.T) {
	a, b, _ := finishAPI(t, dailyLimit("track"))
	ctx := context.Background()
	seen(a)
	useUp(a)
	a.enforceParentalControl(ctx)
	before := a.Player.Status()
	if before.State != "playing" {
		t.Fatalf("state %s", before.State)
	}
	folder := before.FolderID
	for _, cmd := range []core.Command{
		{Action: "folder", FolderID: folder}, {Action: "single", FolderID: folder, ItemIndex: 1},
		{Action: "resume", FolderID: folder, ItemIndex: 1}, {Action: "select_track", FolderID: folder, ItemIndex: 1},
		{Action: "play"}, {Action: "next"}, {Action: "previous"}, {Action: "radio", StreamURL: "https://radio.example/x"},
		{Action: "shuffle", Value: 1}, {Action: "repeat", Mode: "all"}, {Action: "optical"}, {Action: "optical_next"}, {Action: "optical_previous"}, {Action: "something_new"},
	} {
		if a.parentalCommandAllowed(cmd) == nil {
			t.Errorf("%s is allowed", cmd.Action)
		}
	}
	for _, cmd := range []TransportCommand{CommandNext, CommandPrevious, CommandRestart, CommandRepeat, CommandShuffle} {
		if a.ExecuteTransport(ctx, cmd) == nil {
			t.Errorf("button %s is allowed", cmd)
		}
	}
	for _, target := range []PlaybackTarget{{Type: "local-folder", ID: folder}, {Type: "spotify-album", URI: "spotify:album:x"},
		{Type: "radio-station", ID: "x"}, {Type: "resume", Resume: &ResumeTarget{Provider: "local", ContextID: folder}}} {
		if a.ExecutePlaybackTarget(ctx, target) == nil {
			t.Errorf("card %s is allowed", target.Type)
		}
	}
	if (phoneHost{a}).Claim(ctx) == nil {
		t.Error("a phone may play")
	}
	if now := a.Player.Status(); now.PlaybackSession != before.PlaybackSession || now.Index != before.Index || now.State != "playing" {
		t.Fatalf("the title changed: %+v", now)
	}
	// Repeat and double speed, set by any other way, do not extend it.
	if err := a.Player.Execute(core.Command{Action: "repeat", Mode: core.RepeatOne}); err != nil {
		t.Fatal(err)
	}
	a.enforceParentalControl(ctx)
	b.snapshot.Ended = true
	a.Player.Tick()
	if st := a.Player.Status(); st.State != "stopped" {
		t.Fatalf("repeated during the lock: %+v", st)
	}
	// Pausing always works, and nothing brings it back.
	for _, action := range []string{"pause", "stop", "volume", "seek"} {
		if err := a.parentalCommandAllowed(core.Command{Action: action}); err != nil {
			t.Errorf("%s: %v", action, err)
		}
	}
	if a.parentalCommandAllowed(core.Command{Action: "toggle"}) == nil {
		t.Error("toggle starts a stopped title")
	}
}

// The last title of an album that may finish is the end: no new order, no
// repeat and no jump back may add titles, neither at the limit of the day nor
// at the limit of a tile.
func TestAnAlbumThatMayFinishDoesNotGrow(t *testing.T) {
	for _, tile := range []bool{false, true} {
		limits := dailyLimit("queue")
		if tile {
			limits = store.ParentalControlSettings{LimitEnd: "queue"}
		}
		a, b, _ := finishAPI(t, limits)
		ctx, now := context.Background(), time.Now()
		for range 2 {
			if err := a.Player.Execute(core.Command{Action: "next"}); err != nil {
				t.Fatal(err)
			}
		}
		enforce := func() { a.enforceParentalControl(ctx) }
		if tile {
			folder := a.Player.Status().FolderID
			a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
				r.Tiles[tileQuotaKey("folder", folder)] = store.TileBudget{Kind: "folder", Ref: folder, Title: "Album", Minutes: 1, Day: parentalDayKey(now), Used: 57}
			})
			a.accountAndEnforceTiles(ctx, now, 2)
			enforce = func() { a.accountAndEnforceTiles(ctx, now.Add(2*time.Second), 2) }
		} else {
			seen(a)
			useUp(a)
		}
		enforce()
		before := a.Player.Status()
		if before.State != "playing" || before.Index != 2 || a.limitEnd.current()+a.tileEnd.current() != "queue" {
			t.Fatalf("tile %v: not finishing: %+v", tile, before)
		}
		handler := http.NewServeMux()
		handler.HandleFunc("POST /api/command", func(w http.ResponseWriter, r *http.Request) {
			var cmd core.Command
			if err := decode(w, r, &cmd); err != nil {
				t.Error(err)
			}
			cmd.ExpectedSession = &before.PlaybackSession
			a.execute(w, cmd)
		})
		for _, body := range []string{`{"action":"shuffle","value":1}`, `{"action":"repeat","mode":"all"}`, `{"action":"previous"}`,
			`{"action":"select_track","item_index":0,"folder_id":"` + before.FolderID + `"}`} {
			r := httptest.NewRequest("POST", "/api/command", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Errorf("tile %v: %s: %d", tile, body, w.Code)
			}
		}
		for _, cmd := range []TransportCommand{CommandShuffle, CommandRepeat, CommandPrevious, CommandNext, CommandRestart} {
			if a.ExecuteTransport(ctx, cmd) == nil {
				t.Errorf("tile %v: button %s is allowed", tile, cmd)
			}
		}
		enforce()
		b.snapshot.Ended = true
		a.Player.Tick()
		if st := a.Player.Status(); st.State != "stopped" || st.Index != 2 || st.Shuffle || st.Repeat != "" {
			t.Fatalf("tile %v: the album goes on: %+v", tile, st)
		}
	}
}

func TestSecretsOfNewServicesStayInside(t *testing.T) {
	f := newBackupFixture(t)
	player, err := core.New(f.api.Library, &endingAudio{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { player.Close() })
	f.api.Player = player
	const password, bleKey, address = "Geheim-Foto-7731", "00112233445566778899aabbccddeeff", "AA:BB:CC:DD:EE:01"
	if err := f.db.SaveGalleryPhotoprism(store.GalleryPhotoprism{URL: "https://photos.example", Password: password}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SaveGallerySynology(store.GallerySynology{URL: "https://nas.example:5001", Account: "box", Password: password}); err != nil {
		t.Fatal(err)
	}
	const icloudAlbumKey = "0Geheimer-Link_99"
	if err := f.db.SaveGalleryICloud(store.GalleryICloud{Albums: []store.GalleryICloudAlbum{{Key: icloudAlbumKey, Title: "Urlaub"}}}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SaveBLEReader(store.BLEReaderSettings{Key: bleKey}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.AddPhone(store.PhoneDevice{Address: address, Name: "Testhandy"}); err != nil {
		t.Fatal(err)
	}
	get := func(path string, login bool) (int, []byte) {
		r := httptest.NewRequest("GET", path, nil)
		if login {
			r.AddCookie(f.session)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes()
	}
	leaks := func(where string, raw []byte, secrets ...string) {
		t.Helper()
		for _, s := range secrets {
			if bytes.Contains(bytes.ToLower(raw), []byte(strings.ToLower(s))) {
				t.Errorf("%s shows %s", where, s)
			}
		}
	}
	for _, path := range []string{"/api/admin/gallery/photoprism", "/api/admin/gallery/synology", "/api/admin/gallery/icloud", "/api/admin/rfid/ble", "/api/admin/settings", "/api/admin/rfid/export"} {
		code, raw := get(path, true)
		if code != 200 {
			t.Errorf("%s: %d", path, code)
		}
		leaks(path, raw, password, bleKey, icloudAlbumKey)
	}
	for _, path := range []string{"/api/phone", "/api/status", "/api/settings", "/api/now-playing"} {
		_, raw := get(path, false)
		leaks(path, raw, password, bleKey, address, icloudAlbumKey)
	}
	code, raw := get("/api/admin/diagnostics/export?minutes=15", true)
	if code != 200 {
		t.Fatalf("diagnostics: %d", code)
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range archive.File {
		in, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		leaks(file.Name, text, password, bleKey, address, "Testhandy", icloudAlbumKey)
	}
	// What a failing phone or photo server could put into the journal.
	now := time.Now()
	leaks("log", []byte(redactDiagnosticText("phone stream: org.bluez.Error.Failed dev_AA_BB_CC_DD_EE_01 "+address)), address, "AA_BB_CC_DD_EE_01")
	leaks("log", []byte(redactDiagnosticText(now.Format(time.RFC3339)+` Get "https://photos.example/api/v1/t/hash/tok3n4711/fit_1280": refused`)), "tok3n4711")
}
