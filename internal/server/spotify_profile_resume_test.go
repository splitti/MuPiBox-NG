package server

import (
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"testing"
)

func TestSpotifyProfileCheckpointsSeparate(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})}
	for _, id := range []string{"one", "two"} {
		if _, e := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: id, Name: id}); e != nil {
			t.Fatal(e)
		}
	}
	selectProfile := func(id string) {
		if _, e := a.changeParentProfile(parentProfileInput{Action: "select", ID: id}); e != nil {
			t.Fatal(e)
		}
	}
	status := spotify.Status{Connected: true, Username: "test-account", PlayOrigin: "mupibox", Track: &spotify.Track{URI: "spotify:track:track1", PositionMS: 25000, DurationMS: 120000}}
	selectProfile("one")
	a.observeSpotifyProgress(status, true)
	selectProfile("two")
	a.observeSpotifyProgress(status, true) // stale status from previous child
	rows, e := a.Store.ListRecentProgressForProfile("two", 10)
	if e != nil || len(rows) != 0 {
		t.Fatalf("stale playback: %+v %v", rows, e)
	}
	status.Paused = true
	a.observeSpotifyProgress(status, true)
	rows, e = a.Store.ListRecentProgressForProfile("two", 10)
	if e != nil || len(rows) != 0 {
		t.Fatalf("paused playback: %+v %v", rows, e)
	}
	a.beginSpotifyProgressContextSwitch("spotify:album:album1", "", status)
	status.Paused = false
	status.Track.PositionMS = 45000
	a.observeSpotifyProgress(status, true)
	for _, tc := range []struct {
		id  string
		pos int64
	}{{"one", 25000}, {"two", 45000}} {
		rows, e := a.Store.ListRecentProgressForProfile(tc.id, 10)
		if e != nil || len(rows) != 1 || rows[0].PositionMS != tc.pos || rows[0].AccountID != "test-account" {
			t.Fatalf("%s: %+v %v", tc.id, rows, e)
		}
	}
}
