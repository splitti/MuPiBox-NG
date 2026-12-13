package store

import "testing"

func TestPodcastOfflineNavigationSettingsRoundTrip(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	input := Navigation{Categories: []Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []Row{{
			ID: "show", Labels: map[string]string{"de": "Show"},
			Provider: "podcast", SourceType: "feed", SourceRef: "https://example.com/feed.xml",
			OfflineCacheMode: "5", ChildOfflineDownloads: true,
		}},
	}}}
	if err := db.SaveNavigation(input); err != nil {
		t.Fatal(err)
	}
	got, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	row := got.Categories[0].Rows[0]
	if row.OfflineCacheMode != "5" || !row.ChildOfflineDownloads {
		t.Fatalf("offline podcast settings did not round-trip: %#v", row)
	}
}

func TestPodcastOfflineNavigationRejectsInvalidMode(t *testing.T) {
	err := ValidateNavigation(Navigation{Categories: []Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []Row{{
			ID: "show", Labels: map[string]string{"de": "Show"},
			Provider: "podcast", SourceType: "feed", SourceRef: "https://example.com/feed.xml",
			OfflineCacheMode: "42",
		}},
	}}})
	if err == nil {
		t.Fatal("expected invalid offline cache mode to be rejected")
	}
}
