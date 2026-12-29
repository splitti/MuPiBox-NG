package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func removalSettings(action string, doubleScan bool) store.BoxSettings {
	return store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 25, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		RFID: store.RFIDSettings{Enabled: true, RemoveAction: action, DoubleScanRestart: doubleScan}}
}

func removalTestAPI(t *testing.T, action string, doubleScan bool) (*API, string) {
	t.Helper()
	a, folderID := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.EnsureBoxSettings(removalSettings(action, doubleScan)); err != nil {
		t.Fatal(err)
	}
	a.Store = db
	a.Player.SetProgressRepository(db)
	if _, err := db.CreateRFIDBinding("", "AA11", "local-folder", folderID); err != nil {
		t.Fatal(err)
	}
	return a, folderID
}

func placeCard(a *API, uid string) { a.handleRFIDTag(rfid.TagEvent{TagUID: uid, At: time.Now()}) }
func liftCard(a *API, uid string) {
	a.handleRFIDTag(rfid.TagEvent{TagUID: uid, At: time.Now(), Removed: true})
}

func wantPlayer(t *testing.T, a *API, state string, session uint64) {
	t.Helper()
	status := a.Player.Status()
	if status.State != state || status.PlaybackSession != session {
		t.Fatalf("player = %s session %d, want %s session %d", status.State, status.PlaybackSession, state, session)
	}
}

func TestRFIDRemovalDoesNothingByDefault(t *testing.T) {
	a, _ := removalTestAPI(t, "", false)
	placeCard(a, "AA11")
	liftCard(a, "AA11")
	wantPlayer(t, a, "playing", 1)
}

func TestRFIDRemovalPausesAndTheCardContinues(t *testing.T) {
	for _, doubleScan := range []bool{false, true} {
		a, _ := removalTestAPI(t, "pause", doubleScan)
		placeCard(a, "AA11")
		liftCard(a, "AA11")
		wantPlayer(t, a, "paused", 1)
		// Right back: neither swallowed by the scan guard nor a restart.
		placeCard(a, "AA11")
		wantPlayer(t, a, "playing", 1)
		liftCard(a, "AA11")
		wantPlayer(t, a, "paused", 1)
	}
}

func TestRFIDRemovalKeepsAHandResumedTitle(t *testing.T) {
	a, _ := removalTestAPI(t, "pause", false)
	placeCard(a, "AA11")
	liftCard(a, "AA11")
	if err := a.Player.Execute(core.Command{Action: "play"}); err != nil {
		t.Fatal(err)
	}
	placeCard(a, "AA11")
	wantPlayer(t, a, "playing", 1)
}

func TestRFIDRemovalStops(t *testing.T) {
	a, _ := removalTestAPI(t, "stop", false)
	placeCard(a, "AA11")
	liftCard(a, "AA11")
	wantPlayer(t, a, "stopped", 1)
	placeCard(a, "AA11")
	wantPlayer(t, a, "playing", 2)
}

func TestRFIDRemovalLeavesOtherPlaybackAlone(t *testing.T) {
	for _, action := range []string{"pause", "stop"} {
		a, folderID := removalTestAPI(t, action, false)
		liftCard(a, "AA11") // no card has started anything
		placeCard(a, "AA11")
		// Someone picks something on the screen while the card lies there.
		if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
			t.Fatal(err)
		}
		liftCard(a, "AA11")
		wantPlayer(t, a, "playing", 2)
	}
}

func TestRFIDRemovalAfterUnknownCardSwap(t *testing.T) {
	a, _ := removalTestAPI(t, "pause", false)
	placeCard(a, "AA11")
	placeCard(a, "FFFF") // unknown card swapped in without a gap
	wantPlayer(t, a, "playing", 1)
	liftCard(a, "FFFF") // the reader is empty, so the owner is gone too
	wantPlayer(t, a, "paused", 1)
	placeCard(a, "AA11")
	wantPlayer(t, a, "playing", 1)
}

func TestRFIDCardBackStaysPausedWhenLocked(t *testing.T) {
	a, _ := removalTestAPI(t, "pause", false)
	placeCard(a, "AA11")
	liftCard(a, "AA11")
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.BlockedProviders = []string{"local-library"}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	placeCard(a, "AA11")
	wantPlayer(t, a, "paused", 1)
}

type resumeCountingSpotify struct {
	*fakeSpotifyClient
	plays, resumes int
}

func (f *resumeCountingSpotify) Play(context.Context, string, string) error { f.plays++; return nil }
func (f *resumeCountingSpotify) Resume(context.Context) error               { f.resumes++; return nil }

type removalSpotifyManager struct {
	*fakeSpotifyManager
	counting *resumeCountingSpotify
}

func (m removalSpotifyManager) Client() spotify.PlaybackClient { return m.counting }

// The context Spotify reports decides whether it is still the card's.
func TestRFIDRemovalPausesSpotify(t *testing.T) {
	for name, pauses := range map[string]int{"": 1, "spotify:album:album-123": 1, "spotify:album:other": 0} {
		db, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if _, err := db.EnsureBoxSettings(removalSettings("pause", false)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.CreateRFIDBinding("", "F00D", "spotify-album", "album-123"); err != nil {
			t.Fatal(err)
		}
		connected := spotify.Status{Connected: true, Username: "kid", ContextURI: name}
		client := &resumeCountingSpotify{fakeSpotifyClient: &fakeSpotifyClient{fetchStatuses: []spotify.Status{connected}}}
		manager := removalSpotifyManager{&fakeSpotifyManager{client: client.fakeSpotifyClient, status: connected}, client}
		a := &API{Store: db, Spotify: manager}
		placeCard(a, "F00D")
		liftCard(a, "F00D")
		if client.pauseCallCount() != pauses {
			t.Fatalf("context %q: pause=%d, want %d", name, client.pauseCallCount(), pauses)
		}
		if pauses == 0 {
			continue
		}
		paused := connected
		paused.Paused = true
		manager.setStatus(paused)
		placeCard(a, "F00D")
		if client.plays != 1 || client.resumes != 1 {
			t.Fatalf("context %q: play=%d resume=%d", name, client.plays, client.resumes)
		}
	}
}

// A reader that reports removals reads a card again after a missed poll or a
// reconnect; that must neither restart the album nor override a pause.
func TestRFIDReReadOfAStayingCardIsNoNewScan(t *testing.T) {
	for _, reports := range []bool{true, false} {
		a, _ := removalTestAPI(t, "pause", false)
		reader := newFakeReader("chip", "/dev/spidev0.0")
		reader.info.ReportsRemoval = reports
		a.rfidLazyInit().slots[0].reader = reader
		placeCard(a, "AA11")
		placeCard(a, "AA11")
		want := uint64(1)
		if !reports {
			want = 2 // as before
		}
		wantPlayer(t, a, "playing", want)
	}
}

// The card left long ago; lifting some other card must not pause again.
func TestRFIDRemovalActsOnlyOnce(t *testing.T) {
	a, _ := removalTestAPI(t, "pause", false)
	placeCard(a, "AA11")
	liftCard(a, "AA11")
	if err := a.Player.Execute(core.Command{Action: "play"}); err != nil {
		t.Fatal(err)
	}
	placeCard(a, "FFFF")
	liftCard(a, "FFFF")
	wantPlayer(t, a, "playing", 1)
}

func TestRFIDFinishedAlbumStaysStoppedUnderItsCard(t *testing.T) {
	a, _ := removalTestAPI(t, "pause", false)
	reader := newFakeReader("chip", "/dev/spidev0.0")
	reader.info.ReportsRemoval = true
	a.rfidLazyInit().slots[0].reader = reader
	placeCard(a, "AA11")
	if err := a.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	placeCard(a, "AA11") // a missed poll
	wantPlayer(t, a, "stopped", 1)
	liftCard(a, "AA11")
	placeCard(a, "AA11") // a real new scan
	wantPlayer(t, a, "playing", 2)
}

// A removal reader holds its lines until closed, like a PN5180.
func TestRFIDReconnectClosesTheOldReaderFirst(t *testing.T) {
	a := &API{}
	var open *fakeReader
	a.PN5180ReaderFactory = func(id, path, name string, debounce int) (rfid.Reader, error) {
		if open != nil && !open.closed {
			return nil, errors.New("device or resource busy")
		}
		open = newFakeReader(id, path)
		open.info.Type = rfid.ReaderTypePN5180SPI
		return open, nil
	}
	t.Cleanup(a.StopRFIDReader)
	for _, path := range []string{"/dev/spidev0.0", "/dev/spidev0.0", "/dev/spidev0.1"} {
		if _, err := a.StartRFIDReaderWithType(rfid.ReaderTypePN5180SPI, path, "x"); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
}
