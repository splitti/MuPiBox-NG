package server

import (
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

// Issue 157: Soloist never reports a context, so the title list on the
// display needs the album the box itself started.
func TestTitleListFollowsWhatTheBoxStarted(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db, Spotify: spotify.NewManager("http://127.0.0.1:1")}
	for id, raw := range map[string]string{
		"six":    `[{"uri":"spotify:track:s1"},{"uri":"spotify:track:s2"}]`,
		"eleven": `[{"uri":"spotify:track:e1"},{"uri":"spotify:track:e2"}]`,
		"twelve": `[{"uri":"spotify:track:t1"}]`,
	} {
		if err := db.SetSpotifyCache("album-tracks", id, raw, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "spotify-row", ProviderType: "album",
		ProviderID: "twelve", ProviderURI: "spotify:album:twelve", ProviderName: "Folge 12"}); err != nil {
		t.Fatal(err)
	}
	playing := func(track, album string) spotify.Status {
		return spotify.Status{Connected: true, Username: "u", PlayOrigin: "mupibox",
			Track: &spotify.Track{URI: "spotify:track:" + track, AlbumURI: album, DurationMS: 60000}}
	}
	expect := func(step string, status spotify.Status, want string) {
		t.Helper()
		if got := a.spotifyStatusResponse(status).ContextURI; got != want {
			t.Fatalf("%s: context %q, want %q", step, got, want)
		}
	}
	start := func(uri, target string, before spotify.Status) {
		a.observeSpotifyProgress(before, true)
		a.beginSpotifyProgressContextSwitch(uri, target, before)
	}

	six := playing("s1", "spotify:album:six")
	start("spotify:album:six", "", spotify.Status{})
	a.observeSpotifyProgress(six, true)
	expect("first album", six, "spotify:album:six")

	start("spotify:album:eleven", "", six)
	expect("card pressed, old title still reported", six, "spotify:album:eleven")
	eleven := playing("e1", "spotify:album:eleven")
	a.observeSpotifyProgress(eleven, true)
	expect("card album", eleven, "spotify:album:eleven")

	// The same recording from another edition stays on the chosen album.
	expect("other edition", playing("e2", "spotify:album:eleven-deluxe"), "spotify:album:eleven")
	// Spotify goes on by itself: listed only if chosen for this box.
	expect("autoplay, chosen", playing("t1", "spotify:album:twelve"), "spotify:album:twelve")
	expect("autoplay, not chosen", playing("x1", "spotify:album:foreign"), "spotify:track:x1")
	expect("autoplay without an album", playing("x2", ""), "spotify:track:x2")

	start("spotify:playlist:mix", "", eleven)
	mixed := playing("s2", "spotify:album:six")
	a.observeSpotifyProgress(mixed, true)
	expect("playlist", mixed, "spotify:playlist:mix")
	start("spotify:album:eleven", "spotify:track:e2", mixed)
	second := playing("e2", "spotify:album:eleven")
	a.observeSpotifyProgress(second, true)
	expect("album after a playlist", second, "spotify:album:eleven")

	// A phone keeps its own, verified path.
	phone := playing("t1", "spotify:album:twelve")
	phone.PlayOrigin = "phone"
	if got := a.spotifyStatusResponse(phone); got.ContextURI != "" || got.KnownContentURI != "spotify:album:twelve" {
		t.Fatalf("phone session: %q %q", got.ContextURI, got.KnownContentURI)
	}
}
