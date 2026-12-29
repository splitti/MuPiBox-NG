package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func TestJellyfinCardTarget(t *testing.T) {
	for _, good := range []string{"album:0a1b-2c", "playlist:x1", "track:ABC"} {
		if _, _, err := jellyfinCardTarget(good); err != nil {
			t.Errorf("%q refused: %v", good, err)
		}
	}
	for _, bad := range []string{"", "album:", "artist:1", "album:../x", "album:1?x=2", "album:a/b", "1234"} {
		if _, _, err := jellyfinCardTarget(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPickPodcastEpisodeWithoutHistoryIsNewest(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	feed := podcastprovider.Feed{Episodes: []podcastprovider.Episode{{ID: "old", Published: day(1)}, {ID: "new", Published: day(3)}, {ID: "mid", Published: day(2)}}}
	got, err := (&API{}).pickPodcastEpisode(feed)
	if err != nil || got.ID != "new" {
		t.Fatalf("got %q, %v", got.ID, err)
	}
}

func TestJellyfinAlbumCardPlaysTheQueueAndGoesOn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Users/Me":
			_, _ = w.Write([]byte(`{"Id":"u1","Name":"box"}`))
		case "/Items":
			_, _ = w.Write([]byte(`{"Items":[{"Id":"t1","Name":"Eins","Type":"Audio"},{"Id":"t2","Name":"Zwei","Type":"Audio"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	setExternalSettings(t, db, "jellyfin", srv.URL, "token")
	player, err := core.New(&library.Library{}, &clockBackend{duration: 200}, 60)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Player: player}
	t.Cleanup(a.Shutdown)
	saveCollectionTestRow(t, db, store.Row{ID: "jf-row", Labels: map[string]string{"de": "Jellyfin"}, Provider: "jellyfin", SortMode: "manual"})
	if _, err := db.InsertExternalContentItem(store.ExternalContentItem{RowID: "jf-row", Provider: "jellyfin", MediaType: "album",
		ProviderID: "al1", ProviderURI: "jellyfin://album/al1", Name: "Album"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateRFIDBinding("", "AABBCCDD", jellyfinTargetType, "album:al1"); err != nil {
		t.Fatal(err)
	}
	binding, found, err := db.GetRFIDBindingByTagUID("AABBCCDD")
	if err != nil || !found {
		t.Fatalf("binding: %v %v", found, err)
	}
	if label, ok := a.resolveRFIDBindingLabel(binding); !ok || label != "Jellyfin · Album" {
		t.Fatalf("label %q %v", label, ok)
	}
	play := func() core.Status {
		t.Helper()
		target, err := a.resolveRFIDTarget(binding)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.ExecutePlaybackTarget(context.Background(), target); err != nil {
			t.Fatal(err)
		}
		return player.Status()
	}
	status := play()
	if len(status.Queue) != 2 || status.Index != 0 || status.FolderID != "jellyfin:al1" || status.Folder != "Album" {
		t.Fatalf("queue: %d at %d in %q %q", len(status.Queue), status.Index, status.FolderID, status.Folder)
	}
	// A finished title is followed by the next one.
	finished := a.activeProgressPolicy()
	if err := db.SaveProgress(store.Progress{Provider: "jellyfin", AccountID: finished.Account("jellyfin", ""),
		MediaID: "jellyfin:t1", ContextID: "jellyfin:al1", Completed: true, PositionMS: 200000, DurationMS: 200000}); err != nil {
		t.Fatal(err)
	}
	if status = play(); status.Index != 1 {
		t.Fatalf("after a finished title: %d", status.Index)
	}
	time.Sleep(5 * time.Millisecond)
	// The second title was heard last.
	policy := a.activeProgressPolicy()
	if err := db.SaveProgress(store.Progress{Provider: "jellyfin", AccountID: policy.Account("jellyfin", ""),
		MediaID: "jellyfin:t2", ContextID: "jellyfin:al1", PositionMS: 20000, DurationMS: 200000}); err != nil {
		t.Fatal(err)
	}
	if status = play(); status.Index != 1 {
		t.Fatalf("went on at %d", status.Index)
	}
	// Parents who block Jellyfin block its cards.
	setParental(t, a, "jellyfin")
	player.Execute(core.Command{Action: "stop"})
	target, err := a.resolveRFIDTarget(binding)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ExecutePlaybackTarget(context.Background(), target); err == nil {
		t.Fatal("a blocked provider played")
	}
}

func TestRFIDCardTableFlexAndPicture(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	a := &API{Store: db}
	mux := http.NewServeMux()
	a.registerRFIDMediaRoutes(mux)
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if strings.HasPrefix(body, "{") {
			r.Header.Set("Content-Type", "application/json")
		} else if body != "" {
			r.Header.Set("Content-Type", "text/csv")
		}
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	a.Library = &library.Library{Folders: []library.Folder{{ID: "=cmd|x"}, {ID: "other"}, {ID: "new"}}}
	card, err := db.CreateRFIDBinding("", "12E4AB", "local-folder", "=cmd|x")
	if err != nil {
		t.Fatal(err)
	}
	_, table := call("GET", "/api/admin/rfid/export", "")
	if !strings.Contains(table, "12:E4:AB;") || !strings.Contains(table, ";'=cmd|x") {
		t.Fatalf("table:\n%s", table)
	}
	// What the box wrote changes nothing when read again.
	if code, out := call("POST", "/api/admin/rfid/import?apply=1", table); code != 200 || !strings.Contains(out, `"unchanged":1`) {
		t.Fatal(code, out)
	}
	if err := db.SetRFIDImage(card.ID, "image/png", []byte("png")); err != nil {
		t.Fatal(err)
	}
	edited := "UID,Art,Adresse\n12:E4:AB,local-folder,other\nAA:BB,audiobookshelf-book,book\nCC,reward-daily-time,daily-time\nDD,nonsense,x\nzz,local-folder,x\nEE:FF,local-folder,gone\n"
	code, out := call("POST", "/api/admin/rfid/import", edited)
	if code != 200 || !strings.Contains(out, `"added":1`) || !strings.Contains(out, `"changed":1`) || !strings.Contains(out, `["4","5","6","7"]`) {
		t.Fatal(code, out)
	}
	if all, _ := db.ListRFIDBindings(); len(all) != 1 {
		t.Fatal("the preview wrote")
	}
	if code, out = call("POST", "/api/admin/rfid/import?apply=1", edited); code != 200 {
		t.Fatal(code, out)
	}
	if all, _ := db.ListRFIDBindings(); len(all) != 2 {
		t.Fatalf("cards: %v", all)
	}
	// The new medium starts without the old picture.
	if _, _, err := db.RFIDImage("rfid-12E4AB"); err == nil {
		t.Fatal("picture of the old medium stayed")
	}
	if code, out := call("POST", "/api/admin/rfid/flex/assign", `{"target_type":"local-folder","target_id":"new"}`); code != 409 {
		t.Fatal("assigned without a flex card", code, out)
	}
	if code, out := call("PUT", "/api/admin/rfid/flex", `{"id":"rfid-12E4AB"}`); code != 200 {
		t.Fatal(code, out)
	}
	if code, out := call("POST", "/api/admin/rfid/flex/assign", `{"target_type":"local-folder","target_id":"new"}`); code != 200 {
		t.Fatal(code, out)
	}
	if b, _, _ := db.GetRFIDBindingByTagUID("12E4AB"); b.TargetID != "new" {
		t.Fatalf("flex card plays %q", b.TargetID)
	}
}

func TestArtistCardAndAlbumDial(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	folder := func(id, rel string) library.Folder {
		return library.Folder{ID: id, Name: id, Relative: rel, Tracks: []library.Track{{ID: id + "-1"}}}
	}
	a := &API{Store: db, Library: &library.Library{Folders: []library.Folder{
		folder("zwei", "TKKG/zwei"), folder("eins", "TKKG/eins"), folder("tief", "TKKG/eins/tief"), folder("other", "Bibi/x")}}}
	albums := a.artistAlbums("|TKKG")
	if len(albums) != 2 || albums[0].ID != "eins" || albums[1].ID != "zwei" {
		t.Fatalf("albums %v", albums)
	}
	if err := a.validateRFIDCardAssignmentTarget(artistTargetType, "|Bibi"); err == nil {
		t.Fatal("a folder with one album got a card")
	}
	card, err := db.CreateRFIDBinding("", "ABCD", artistTargetType, "|TKKG")
	if err != nil {
		t.Fatal(err)
	}
	if target, err := a.resolveRFIDTarget(card); err != nil || target.ID != "eins" {
		t.Fatal(target.ID, err)
	}
	if err := db.SetRFIDAlbumChoice("ABCD", "zwei"); err != nil {
		t.Fatal(err)
	}
	if target, _ := a.resolveRFIDTarget(card); target.ID != "zwei" {
		t.Fatal("choice ignored:", target.ID)
	}
	a.armAlbumDial(card, rfid.TagEvent{TagUID: "ABCD"}, PlaybackTarget{Type: "local-folder", ID: "zwei"})
	db.SetRFIDAlbumChoice("ABCD", "eins")
	a.armAlbumDial(card, rfid.TagEvent{TagUID: "ABCD"}, PlaybackTarget{Type: "local-folder", ID: "eins"})
	// A press before turning does nothing; turning wraps around.
	if err := a.turnAlbumDial(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if err := a.runInputAction(store.InputAction{Do: "album_next"}, "dial"); err != nil || a.albumDial.index != 1 {
		t.Fatal("index", a.albumDial.index, err)
	}
	a.albumDial.index = 0
	a.albumDial.until = time.Now().Add(-time.Second)
	a.turnAlbumDial(context.Background(), 1)
	if a.albumDial.index != 0 {
		t.Fatal("turned after the time was over")
	}
	a.armAlbumDial(store.RFIDBinding{TargetType: "local-folder", TargetID: "eins"}, rfid.TagEvent{}, PlaybackTarget{})
	a.turnAlbumDial(context.Background(), 1)
	if len(a.albumDial.albums) != 0 {
		t.Fatal("another card left the dial armed")
	}
	// The flex card and the album choice move with the card and end with it.
	if err := db.SetRFIDFlexTag(card.ID); err != nil {
		t.Fatal(err)
	}
	moved, err := db.RebindRFIDBinding(card.ID, "EE11", artistTargetType, "|TKKG")
	if err != nil {
		t.Fatal(err)
	}
	if flex, _ := db.RFIDFlexTag(); flex != "EE11" || db.RFIDAlbumChoices()["EE11"] != "eins" {
		t.Fatal("did not follow:", flex, db.RFIDAlbumChoices())
	}
	if err := db.DeleteRFIDBinding(moved.ID); err != nil {
		t.Fatal(err)
	}
	if flex, _ := db.RFIDFlexTag(); flex != "" || len(db.RFIDAlbumChoices()) != 0 {
		t.Fatal("stayed after removal:", flex, db.RFIDAlbumChoices())
	}
}

func TestDialPickStaysTheCardsPlayback(t *testing.T) {
	a, reader := rfidTestAPIWithFactory(t)
	lib := scannedLibrary(t, "TKKG/eins/1.mp3", "TKKG/zwei/1.mp3")
	albums := map[string]string{}
	for _, f := range lib.Folders {
		albums[f.Name] = f.ID
	}
	player, err := core.New(lib, &clockBackend{duration: 200}, 60)
	if err != nil {
		t.Fatal(err)
	}
	a.Library, a.Player = lib, player
	t.Cleanup(a.Shutdown)
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.RFID.RemoveAction = "pause"
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.CreateRFIDBinding("", "ABCD", artistTargetType, "|TKKG"); err != nil {
		t.Fatal(err)
	}
	info := reader.info
	info.ReportsRemoval = true
	reader.info = info
	tap := rfid.TagEvent{TagUID: "ABCD", At: time.Now()}
	a.handleRFIDTag(tap)
	if player.Status().FolderID != albums["eins"] {
		t.Fatal("card played", player.Status().FolderID)
	}
	for _, step := range []int{1, 0} {
		if err := a.turnAlbumDial(context.Background(), step); err != nil {
			t.Fatal(err)
		}
	}
	a.handleRFIDTag(tap) // the resting card is read again
	if player.Status().FolderID != albums["zwei"] {
		t.Fatal("went back to", player.Status().FolderID)
	}
	a.handleRFIDTag(rfid.TagEvent{TagUID: "ABCD", Removed: true, At: time.Now()})
	if state := player.Status().State; state != "paused" {
		t.Fatal("after lifting:", state)
	}
}

// scannedLibrary writes empty files and reads them as the box would.
func scannedLibrary(t *testing.T, files ...string) *library.Library {
	t.Helper()
	root := t.TempDir()
	for _, file := range files {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	return lib
}
