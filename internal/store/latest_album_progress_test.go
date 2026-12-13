package store

import (
	"testing"
	"time"
)

func TestLatestUnfinishedProgressInContextRespectsAccountAndPosition(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	cases := []Progress{
		{Provider: "spotify", AccountID: "kid", ContextID: "spotify:album:book", MediaID: "spotify:track:chapter1", PositionMS: 120000, DurationMS: 300000, UpdatedAt: now.Add(-4 * time.Minute)},
		{Provider: "spotify", AccountID: "kid", ContextID: "spotify:album:book", MediaID: "spotify:track:chapter2", PositionMS: 150000, DurationMS: 300000, UpdatedAt: now.Add(-3 * time.Minute)},
		{Provider: "spotify", AccountID: "kid", ContextID: "spotify:album:other", MediaID: "spotify:track:other", PositionMS: 160000, DurationMS: 300000, UpdatedAt: now.Add(-2 * time.Minute)},
		{Provider: "spotify", AccountID: "other", ContextID: "spotify:album:book", MediaID: "spotify:track:foreign", PositionMS: 170000, DurationMS: 300000, UpdatedAt: now.Add(-time.Minute)},
		{Provider: "spotify", AccountID: "kid", ContextID: "spotify:album:book", MediaID: "spotify:track:finished", PositionMS: 300000, DurationMS: 300000, Completed: true, UpdatedAt: now},
	}
	for _, p := range cases {
		if err := db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	result, found, err := db.LatestUnfinishedProgressInContext("spotify", "kid", "spotify:album:book")
	if err != nil || !found || result.MediaID != "spotify:track:chapter2" || result.PositionMS != 150000 {
		t.Fatalf("wrong latest album checkpoint: %+v found=%t err=%v", result, found, err)
	}
	for _, tc := range []struct{ provider, account, context string }{
		{"spotify", "kid", "spotify:album:unknown"},
		{"spotify", "", "spotify:album:book"},
		{"audible", "kid", "spotify:album:book"},
	} {
		_, found, err := db.LatestUnfinishedProgressInContext(tc.provider, tc.account, tc.context)
		if err != nil || found {
			t.Fatalf("unexpected progress for %+v: %t %v", tc, found, err)
		}
	}
}

func TestLatestUnfinishedProgressInContextIgnoresTooShortAndAlmostComplete(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, p := range []Progress{
		{Provider: "spotify", AccountID: "kid", ContextID: "spotify:album:book", MediaID: "spotify:track:too-short", PositionMS: 1500, DurationMS: 300000},
		{Provider: "spotify", AccountID: "kid", ContextID: "spotify:album:book", MediaID: "spotify:track:almost-done", PositionMS: 299000, DurationMS: 300000},
	} {
		if err := db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	_, found, err := db.LatestUnfinishedProgressInContext("spotify", "kid", "spotify:album:book")
	if err != nil || found {
		t.Fatalf("no viable checkpoint expected: found=%t err=%v", found, err)
	}
}
