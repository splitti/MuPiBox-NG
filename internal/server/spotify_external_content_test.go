package server

import (
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"testing"
	"time"
)

func TestExternalSpotifyOnlySelectedContentPersists(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db, Spotify: spotify.NewManager("http://127.0.0.1:1")}
	add := func(kind, id string) {
		t.Helper()
		_, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify-row", ProviderType: kind, ProviderID: id, ProviderURI: "spotify:" + kind + ":" + id, ProviderName: id})
		if err != nil {
			t.Fatal(err)
		}
	}
	cache := func(kind, id, raw string) {
		t.Helper()
		if err := db.SetSpotifyCache(kind, id, raw, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	add("album", "selected")
	add("playlist", "mix")
	add("show", "pod")
	add("artist", "series")
	add("track", "single")
	cache("album-tracks", "selected", `[{"uri":"spotify:track:chapter"}]`)
	cache("album-tracks", "unselected", `[{"uri":"spotify:track:unknown"}]`)
	cache("playlist-tracks", "mix", `{"tracks":[{"uri":"spotify:track:mixsong"}],"complete":true}`)
	cache("show-episodes", "pod", `[{"uri":"spotify:episode:e1"}]`)
	cache("artist-crawl", "series", `{"albums":[{"id":"visible"},{"id":"hidden"}],"complete":true}`)
	if err := db.ReplaceHiddenSpotifyArtistAlbums("series", []string{"hidden"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ media, parent, want string }{
		{"spotify:track:chapter", "", "spotify:album:selected"},
		{"spotify:track:nocache", "spotify:album:selected", "spotify:album:selected"},
		{"spotify:track:unknown", "", ""},
		{"spotify:track:mixsong", "", "spotify:playlist:mix"},
		{"spotify:episode:e1", "", "spotify:show:pod"},
		{"spotify:track:artist-song", "spotify:album:visible", "spotify:album:visible"},
		{"spotify:track:excluded", "spotify:album:hidden", ""},
		{"spotify:track:single", "", "spotify:track:single"},
		{"spotify:track:random", "", ""},
	} {
		st := spotify.Status{Connected: true, Username: "kid", PlayOrigin: "connect", Track: &spotify.Track{URI: tc.media, AlbumURI: tc.parent, PositionMS: 18000, DurationMS: 180000}}
		if got := a.spotifyStatusResponse(st).KnownContentURI; got != tc.want {
			t.Fatalf("%s: context %q, want %q", tc.media, got, tc.want)
		}
		a.observeSpotifyProgress(st, true)
		st.Track.PositionMS = 29000
		a.observeSpotifyProgress(st, true)
		p, found, err := db.LoadProgress("spotify", "kid", tc.media)
		if err != nil || found != (tc.want != "") {
			t.Fatalf("%s: found=%v err=%v", tc.media, found, err)
		}
		if found && (p.ContextID != tc.want || p.PositionMS != 29000) {
			t.Fatalf("%s: bad progress %#v", tc.media, p)
		}
	}
	// No delayed flush when switching away from an unregistered track.
	a.observeSpotifyProgress(spotify.Status{}, true)
	history, err := db.ListListeningHistory()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range history {
		if p.MediaID == "spotify:track:unknown" || p.MediaID == "spotify:track:random" || p.MediaID == "spotify:track:excluded" {
			t.Fatalf("unregistered listening history: %#v", p)
		}
	}
	for _, p := range a.buildResumeItems(30) {
		if p.ResumeTarget != nil && (p.ResumeTarget.MediaID == "spotify:track:unknown" || p.ResumeTarget.MediaID == "spotify:track:random" || p.ResumeTarget.MediaID == "spotify:track:excluded") {
			t.Fatalf("unregistered Recent: %#v", p)
		}
	}
}

func TestExternalSpotifyAmbiguousPlaylistDoesNotInventQueue(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	for _, id := range []string{"a", "b"} {
		if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify-row", ProviderType: "playlist", ProviderID: id, ProviderURI: "spotify:playlist:" + id, ProviderName: id}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetSpotifyCache("playlist-tracks", id, `[{"uri":"spotify:track:t"}]`, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	st := spotify.Status{Connected: true, PlayOrigin: "connect", Track: &spotify.Track{URI: "spotify:track:t"}}
	if got := a.spotifyExternalContent(st); got != "spotify:track:t" {
		t.Fatal(got)
	}
	st.ContextURI = "spotify:playlist:b"
	if got := a.spotifyExternalContent(st); got != st.ContextURI {
		t.Fatal(got)
	}
	if err := db.DeleteSpotifyContentItem("spotify-playlist-b"); err != nil {
		t.Fatal(err)
	}
	if got := a.spotifyExternalContent(st); got != "spotify:playlist:a" {
		t.Fatal(got)
	}
}
