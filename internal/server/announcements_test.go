package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func TestAnnouncements(t *testing.T) {
	a, _ := rfidTestAPIWithFactory(t)
	spoken := make(chan string, 10)
	a.announcements.speak = func(_ context.Context, key, text string) error {
		spoken <- key + ": " + text
		return nil
	}
	said := func() string {
		select {
		case s := <-spoken:
			return s
		case <-time.After(300 * time.Millisecond):
			return ""
		}
	}
	tap := func(uid string) { a.handleRFIDTag(rfid.TagEvent{TagUID: uid, At: time.Now()}) }

	tap("AA01")
	if s := said(); s != "" {
		t.Fatalf("spoke although off: %q", s)
	}
	if err := a.Store.SaveAnnouncements(map[string]store.Announcement{"unknown_card": {Enabled: true}, "slow": {Enabled: true, Text: "Moment."}}); err != nil {
		t.Fatal(err)
	}
	tap("AA02")
	if s := said(); s != "unknown_card: Diese Karte kenne ich noch nicht." {
		t.Fatalf("unknown card: %q", s)
	}
	tap("AA02") // the reader reports the resting card again
	if s := said(); s != "" {
		t.Fatalf("repeated: %q", s)
	}
	a.handleRFIDTag(rfid.TagEvent{TagUID: "AA02", Removed: true, At: time.Now()})
	tap("AA02")
	if said() == "" {
		t.Fatal("silent after the card was lifted")
	}
	// A refusal of the parents stays silent; a real failure speaks, once.
	a.cardFailed(PlaybackTarget{Type: "local-folder", ID: "x"}, errParentalPlaybackLocked)
	a.cardFailed(PlaybackTarget{Type: "local-folder", ID: "x"}, errOutsideLibrary)
	if s := said(); s != "" {
		t.Fatalf("spoke about a refusal: %q", s)
	}
	a.cardFailed(PlaybackTarget{Type: "local-folder", ID: "x"}, errors.New("broken"))
	if s := said(); s != "slow: Moment." {
		t.Fatalf("failure: %q", s)
	}
	a.cardFailed(PlaybackTarget{Type: "local-folder", ID: "x"}, errors.New("broken"))
	if s := said(); s != "" {
		t.Fatalf("twice within the pause: %q", s)
	}
	if err := a.Store.SaveAnnouncements(map[string]store.Announcement{"nope": {}}); err == nil {
		t.Fatal("unknown key stored")
	}
}

func TestEveryAnnouncementHasSevenSentences(t *testing.T) {
	for _, key := range store.AnnouncementKeys {
		for _, language := range []string{"de", "en", "es", "fr", "it", "nl", "sv", "pl"} {
			if defaultAnnouncement(key, language) == "" {
				t.Errorf("%s %s is empty", key, language)
			}
		}
	}
}

func TestCardStartCheck(t *testing.T) {
	a, _ := rfidTestAPIWithFactory(t)
	spoken := make(chan string, 5)
	a.announcements.speak = func(_ context.Context, key, _ string) error { spoken <- key; return nil }
	if err := a.Store.SaveAnnouncements(map[string]store.Announcement{"slow": {Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	backend := &clockBackend{duration: 200}
	lib := scannedLibrary(t, "a/1.mp3")
	player, err := core.New(lib, backend, 60)
	if err != nil {
		t.Fatal(err)
	}
	a.Library, a.Player = lib, player
	t.Cleanup(a.Shutdown)
	target := PlaybackTarget{Type: "local-folder", ID: lib.Folders[0].ID}
	check := func(ctx context.Context) string {
		a.checkCardStart(ctx, target, a.localPlaybackSession(), 50*time.Millisecond, 5*time.Millisecond)
		select {
		case key := <-spoken:
			return key
		case <-time.After(200 * time.Millisecond):
			return ""
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if key := check(cancelled); key != "" {
		t.Fatal("spoke after the card was lifted:", key)
	}
	if key := check(context.Background()); key != "slow" {
		t.Fatalf("nothing heard: %q", key)
	}
	a.announcements.last = nil
	if err := a.ExecutePlaybackTarget(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if key := check(context.Background()); key != "" {
		t.Fatal("spoke although it plays:", key)
	}
}
