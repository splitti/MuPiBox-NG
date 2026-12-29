package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/store"
)

func TestSelectEpisodes(t *testing.T) {
	feed := podcastprovider.Feed{}
	for _, day := range []int{3, 1, 5, 2, 4} {
		feed.Episodes = append(feed.Episodes, podcastprovider.Episode{ID: string(rune('0' + day)), Published: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC)})
	}
	for _, c := range []struct {
		sel  store.PodcastSelection
		want string
	}{
		{store.PodcastSelection{}, "31524"},
		{store.PodcastSelection{Mode: "newest", Count: 2}, "54"},
		{store.PodcastSelection{Mode: "newest", Count: 9}, "54321"},
		{store.PodcastSelection{Mode: "oldest", Count: 2}, "21"},
		{store.PodcastSelection{Mode: "range", From: 1, To: 2}, "43"},
		{store.PodcastSelection{Mode: "range", From: 7, To: 9}, ""},
	} {
		var got strings.Builder
		for _, ep := range selectEpisodes(feed, c.sel).Episodes {
			got.WriteString(ep.ID)
		}
		if got.String() != c.want {
			t.Errorf("%+v: %q, want %q", c.sel, got.String(), c.want)
		}
	}
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	for _, bad := range []store.PodcastSelection{{Mode: "newest"}, {Mode: "range", From: 3, To: 1}, {Mode: "other"}} {
		if err := db.SetPodcastSelection("https://example.org/f", bad); err == nil {
			t.Errorf("%+v stored", bad)
		}
	}
}

func TestPodcastMarksAndExpiry(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	a := &API{Store: db}
	on := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	marks, err := db.SavePodcastMarks(7, 3, on)
	if err != nil {
		t.Fatal(err)
	}
	now := on.AddDate(0, 0, 10)
	for name, c := range map[string]struct {
		published time.Time
		want      bool
	}{"recent": {now.AddDate(0, 0, -1), true}, "too old": {now.AddDate(0, 0, -8), false}, "before": {on.AddDate(0, 0, -1), false}, "undated": {time.Time{}, false}} {
		if got := a.freshEpisode(marks, "https://pod.example/f", podcastprovider.Episode{ID: name, Published: c.published}, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A podcast added later: what was published before is not new.
	if err := db.NotePodcastSeen("https://pod.example/late", now); err != nil {
		t.Fatal(err)
	}
	if a.freshEpisode(marks, "https://pod.example/late", podcastprovider.Episode{ID: "back", Published: now.AddDate(0, 0, -3)}, now) {
		t.Fatal("back catalogue marked as new")
	}
	// A later change keeps the day it was switched on.
	if again, err := db.SavePodcastMarks(14, 3, now); err != nil || !again.NewSince.Equal(on) {
		t.Fatalf("%+v %v", again, err)
	}
	if _, err := db.SavePodcastMarks(5, 0, now); err == nil {
		t.Fatal("unsupported value stored")
	}
	old := store.Progress{UpdatedAt: now.AddDate(0, -4, 0)}
	if !positionExpired(marks, old, now) || positionExpired(store.PodcastMarks{}, old, now) {
		t.Fatal("expiry")
	}
	old.Completed = true
	if positionExpired(marks, old, now) || positionExpired(marks, store.Progress{UpdatedAt: now}, time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("finished or unset clock expired")
	}
}

// Range 5-9 with exactly those episodes downloaded: without internet and with
// an empty feed cache, list and card still have them.
func TestSelectionKeepsDownloadsOffline(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	feedURL := "https://pod.example/f"
	if err := db.SetPodcastSelection(feedURL, store.PodcastSelection{Mode: "range", From: 5, To: 9}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Podcast: podcastprovider.NewClientWithHTTP(&http.Client{Timeout: 200 * time.Millisecond}, time.Hour)}
	var cached []podcastOfflineMeta
	for i := 5; i <= 9; i++ {
		cached = append(cached, podcastOfflineMeta{MediaID: fmt.Sprint("e", i), ContextID: feedURL, PublishedAt: time.Date(2026, 12, 20-i, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)})
	}
	if got := a.chosenCached(feedURL, cached); len(got) != 5 {
		t.Fatal(got)
	}
	if id := a.pickCachedEpisode(cached); id == "" {
		t.Fatal("card has no episode")
	}
}

func TestMarkerRefreshShowsTheDot(t *testing.T) {
	now := time.Now().UTC()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<rss version="2.0"><channel><title>Show</title><item><title>New</title><guid>n1</guid><pubDate>%s</pubDate><enclosure url="http://%s/a.mp3" type="audio/mpeg" length="1"/></item></channel></rss>`, now.Format(time.RFC1123Z), r.Host)
	}))
	defer upstream.Close()
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	row := store.Row{ID: "pod", Provider: "podcast", SourceType: "feed", SourceRef: upstream.URL + "/feed", OfflineCacheMode: "off", Labels: map[string]string{"de": "Podcast"}}
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{ID: "c", Labels: map[string]string{"de": "C"}, Rows: []store.Row{row}}}}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Podcast: podcastprovider.NewClientWithHTTP(upstream.Client(), time.Hour)}
	tile := func() HomeItem {
		return a.podcastItemsForRow(HomeRowConfig{ID: "pod", Provider: "podcast", SourceRef: row.SourceRef})[0]
	}
	a.refreshMarkedPodcasts(context.Background())
	if tile().Fresh {
		t.Fatal("dot while the marker is off")
	}
	if _, err := db.SavePodcastMarks(7, 0, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	a.refreshMarkedPodcasts(context.Background())
	if !tile().Fresh {
		t.Fatal("no dot after the refresh")
	}
}

func TestCollectionCardCarriesTheDot(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	row := HomeRowConfig{ID: "set", Provider: "mixed-collection", Labels: map[string]string{"de": "Sammlung"}}
	if a.collectionHomeItem(row, []HomeItem{{ID: "a"}}).Fresh || !a.collectionHomeItem(row, []HomeItem{{ID: "a"}, {ID: "b", Fresh: true}}).Fresh {
		t.Fatal("dot of the card does not follow its contents")
	}
}
