package server

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/store"
)

func TestCoverName(t *testing.T) {
	hits := []onlineCover{{"Alpha (Deluxe)", "One", "a"}, {"Alpha", "Two", "b"}, {"Alphabet", "One", "c"}}
	for parent, want := range map[string]string{"": "", "One": "a", "Two": "b", "Other": ""} {
		if got := clearCover(hits, "alpha", parent); got != want {
			t.Errorf("%q: %q", parent, got)
		}
	}
	for _, name := range []string{"CD1", "01", "Folge 3", "(x)"} {
		if !coverGenericName.MatchString(coverName(name)) {
			t.Errorf("%q asked", name)
		}
	}
}

func TestCoverSearch(t *testing.T) {
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 200, 200)), nil); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	var asked []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/itunes":
			asked = append(asked, r.URL.Query().Get("term"))
			if strings.Contains(r.URL.Query().Get("term"), "Sunrise") {
				w.Write([]byte(`{"results":[{"collectionName":"Sunrise","artistName":"Band","artworkUrl100":"` + server.URL + `/img"}]}`))
				return
			}
			if strings.Contains(r.URL.Query().Get("term"), "Elsewhere") {
				w.Write([]byte(`{"results":[{"collectionName":"Elsewhere","artistName":"Band","artworkUrl100":"http://evil.example/x"}]}`))
				return
			}
			w.Write([]byte(`{"results":[]}`))
		case "/deezer":
			w.Write([]byte(`{"data":[]}`))
		case "/img":
			w.Write(picture.Bytes())
		}
	}))
	defer server.Close()
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	lib := scannedLibrary(t, "Band/Sunrise/1.mp3", "Band/Unknown Songs/1.mp3", "Band/Elsewhere/1.mp3")
	a := &API{Store: db, Library: lib, ArtworkCache: &artwork.Cache{Dir: t.TempDir()}}
	a.coverSearch.itunes, a.coverSearch.deezer = server.URL+"/itunes", server.URL+"/deezer"
	a.coverSearch.imageHost = func(u *url.URL) bool { return "http://"+u.Host == server.URL }

	a.runCoverSearch(context.Background())
	if requests.Load() != 0 {
		t.Fatal("asked while switched off")
	}
	if err := db.SaveCoverSearch(store.CoverSearch{Enabled: true, SaveFile: true}); err != nil {
		t.Fatal(err)
	}
	a.runCoverSearch(context.Background())
	results, err := db.CoverResults()
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	var found string
	for _, f := range lib.Folders {
		if r, ok := results[f.ID]; ok {
			states[f.Name] = r.State
			if f.Name == "Sunrise" {
				found = f.ID
			}
		}
	}
	// The picture on a foreign host is not loaded; the album is asked again later.
	if states["Sunrise"] != "found" || states["Unknown Songs"] != "none" || states["Elsewhere"] != "failed" || results[found].File == "" {
		t.Fatalf("%v %v", states, asked)
	}
	file := filepath.Join(lib.Root, "Band", "Sunrise", "cover.jpg")
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	// A file parents replaced survives discarding; the search's own goes.
	own, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("parents"), 0600); err != nil {
		t.Fatal(err)
	}
	saved := results[found]
	if err := a.discardCover(found); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "parents" {
		t.Fatal("replaced file removed")
	}
	if err := os.WriteFile(file, own, 0600); err != nil {
		t.Fatal(err)
	}
	restored, _ := db.CoverResults()
	restored[found] = saved
	if err := db.SaveCoverResults(restored); err != nil {
		t.Fatal(err)
	}
	if err := a.discardCover(found); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) || a.userMediaArtworkURL("local-folder", found) != "" {
		t.Fatal("discarded cover still there")
	}
	before := len(asked)
	a.runCoverSearch(context.Background())
	for _, term := range asked[before:] {
		if strings.Contains(term, "Sunrise") {
			t.Fatal("asked again for a discarded cover")
		}
	}
	// An existing file is never replaced.
	if err := os.WriteFile(file, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, f := range lib.Folders {
		if f.ID == found {
			if writeCoverFile(lib, f, picture.Bytes()) == nil {
				t.Fatal("overwritten")
			}
		}
	}
}

// One album that always fails must not stop the others.
func TestCoverSearchGoesOnAfterAFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.RawQuery, "Broken"):
			w.WriteHeader(http.StatusInternalServerError)
		case r.URL.Path == "/itunes":
			w.Write([]byte(`{"results":[]}`))
		case strings.Contains(r.URL.RawQuery, "Refused"):
			w.Write([]byte(`{"error":{"code":4}}`))
		default:
			w.Write([]byte(`{"data":[]}`))
		}
	}))
	defer server.Close()
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	lib := scannedLibrary(t, "Broken Album/1.mp3", "Refused Album/1.mp3", "Zebra Songs/1.mp3")
	a := &API{Store: db, Library: lib, ArtworkCache: &artwork.Cache{Dir: t.TempDir()}}
	a.coverSearch.itunes, a.coverSearch.deezer = server.URL+"/itunes", server.URL+"/deezer"
	a.coverSearch.imageHost = func(*url.URL) bool { return false }
	if err := db.SaveCoverSearch(store.CoverSearch{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	a.runCoverSearch(context.Background())
	results, err := db.CoverResults()
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, f := range lib.Folders {
		states[f.Name] = results[f.ID].State
	}
	if states["Broken Album"] != "failed" || states["Refused Album"] != "failed" || states["Zebra Songs"] != "none" {
		t.Fatal(states)
	}
}

func TestChosenCoverInSearchAndPlayer(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	lib := scannedLibrary(t, "Alpha/1.mp3")
	a := &API{Store: db, Library: lib, ArtworkCache: &artwork.Cache{Dir: t.TempDir()}}
	id := lib.Folders[0].ID
	if _, err := a.ArtworkCache.Put(userMediaArtworkKey("local-folder", id), []byte("\xff\xd8picture"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	chosen := a.ChosenCover(id)
	items := a.withChosenCovers(localLibrarySearch(lib, "alpha", 10, "de"))
	if chosen == "" || len(items) == 0 || items[0].Cover != chosen {
		t.Fatalf("%q %+v", chosen, items)
	}
	player, err := core.New(lib, &audio.Simulated{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	player.SetFolderCover(a.ChosenCover)
	for _, passed := range []string{"", lib.Folders[0].Cover} {
		if err := player.Execute(core.Command{Action: "folder", FolderID: id, Cover: passed}); err != nil {
			t.Fatal(err)
		}
		if got := player.Status().Cover; got != chosen {
			t.Errorf("passed %q: %q", passed, got)
		}
	}
}

func TestCoverChoice(t *testing.T) {
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 200, 200)), nil); err != nil {
		t.Fatal(err)
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/itunes":
			w.Write([]byte(`{"results":[{"collectionName":"A","artworkUrl100":"` + server.URL + `/img"},{"collectionName":"B","artworkUrl100":"http://evil.example/x"}]}`))
		case "/deezer":
			w.WriteHeader(http.StatusBadGateway)
		case "/books":
			w.Write([]byte(`{"docs":[{"title":"Book","author_name":["Ann"],"cover_i":7}]}`))
		default:
			w.Write(picture.Bytes())
		}
	}))
	defer server.Close()
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	lib := scannedLibrary(t, "Alpha/1.mp3")
	a := &API{Store: db, Library: lib, ArtworkCache: &artwork.Cache{Dir: t.TempDir()}}
	a.coverSearch.itunes, a.coverSearch.deezer, a.coverSearch.openlibrary = server.URL+"/itunes", server.URL+"/deezer", server.URL+"/books"
	a.coverSearch.imageHost = func(u *url.URL) bool {
		return "http://"+u.Host == server.URL || u.Host == "covers.openlibrary.org"
	}
	offers, err := a.coverSearchRuntime().offers(context.Background(), "alpha")
	if err != nil || len(offers) != 2 || offers[0].Source != "iTunes" || offers[1].Source != "Open Library" {
		t.Fatal(offers, err)
	}
	id := lib.Folders[0].ID
	if err := a.chooseCover(context.Background(), id, "http://evil.example/x"); err == nil {
		t.Fatal("foreign picture taken")
	}
	for range 2 {
		if err := a.chooseCover(context.Background(), id, offers[0].Image); err != nil {
			t.Fatal(err)
		}
	}
	results, err := db.CoverResults()
	if err != nil || results[id].State != "found" || a.ChosenCover(id) == "" {
		t.Fatal(results, err)
	}
	// The same over the route, with the automatic search switched off.
	if settings, err := db.CoverSearch(); err != nil || settings.Enabled {
		t.Fatal("search should be off", err)
	}
	if err := a.discardCover(id); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerCoverChoiceRoutes(mux)
	r := httptest.NewRequest("PUT", "/api/admin/cover-search/"+id, strings.NewReader(`{"image":"`+offers[0].Image+`"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || a.chosenFolderCover(lib.Folders[0]) != a.ChosenCover(id) || a.ChosenCover(id) == "" {
		t.Fatal(w.Code, w.Body)
	}
}

// A parent rejects the second album while the first is being asked for.
func TestCoverRejectedDuringRunIsNotSearched(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	lib := scannedLibrary(t, "Alpha/1.mp3", "Beta/1.mp3")
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		results, _ := db.CoverResults()
		results[lib.Folders[1].ID] = store.CoverResult{State: "rejected", At: time.Now().Unix()}
		if err := db.SaveCoverResults(results); err != nil {
			t.Error(err)
		}
		w.Write([]byte(`{"results":[],"data":[]}`))
	}))
	defer server.Close()
	a := &API{Store: db, Library: lib, ArtworkCache: &artwork.Cache{Dir: t.TempDir()}}
	a.coverSearch.itunes, a.coverSearch.deezer = server.URL+"/itunes", server.URL+"/deezer"
	if err := db.SaveCoverSearch(store.CoverSearch{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	a.runCoverSearch(context.Background())
	if len(asked) == 0 || strings.Contains(strings.Join(asked, " "), lib.Folders[1].Name) {
		t.Fatal(asked)
	}
	results, _ := db.CoverResults()
	if results[lib.Folders[1].ID].State != "rejected" {
		t.Fatal(results)
	}
}

// Choosing by hand works while the automatic search is off.
func TestCoverOffersWithSearchOff(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"results":[],"data":[],"docs":[]}`))
	}))
	defer server.Close()
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	a := &API{Store: db, ArtworkCache: &artwork.Cache{Dir: t.TempDir()}}
	a.coverSearch.itunes, a.coverSearch.deezer, a.coverSearch.openlibrary = server.URL, server.URL, server.URL
	mux := http.NewServeMux()
	a.registerCoverChoiceRoutes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/admin/cover-search/offers?q=abc", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
}
