package podcast

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseRSS(t *testing.T) {
	raw := `<?xml version="1.0"?><rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel>
<title>Space Show</title><description><![CDATA[<b>Science</b> in space]]></description><itunes:image href="https://example.com/feed.jpg"/>
<item><title>Episode 1</title><guid>ep-1</guid><pubDate>Fri, 06 Mar 2026 10:00:00 GMT</pubDate><itunes:duration>01:02:03</itunes:duration>
<description><![CDATA[<p>Hello &amp; welcome</p>]]></description><enclosure url="https://example.com/ep1.mp3" type="audio/mpeg"/></item>
</channel></rss>`
	feed, err := Parse("https://example.com/feed.xml", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if feed.Title != "Space Show" || feed.Description != "Science in space" || feed.ArtworkURL != "https://example.com/feed.jpg" {
		t.Fatalf("unexpected feed: %#v", feed)
	}
	if len(feed.Episodes) != 1 {
		t.Fatalf("episodes=%d", len(feed.Episodes))
	}
	ep := feed.Episodes[0]
	if ep.Title != "Episode 1" || ep.AudioURL != "https://example.com/ep1.mp3" || ep.DurationSec != 3723 {
		t.Fatalf("unexpected episode: %#v", ep)
	}
	if ep.Description != "Hello & welcome" || ep.Published.IsZero() {
		t.Fatalf("metadata missing: %#v", ep)
	}
}

func TestParseAtom(t *testing.T) {
	raw := `<feed xmlns="http://www.w3.org/2005/Atom"><title>Atom Cast</title><subtitle>News</subtitle><logo>https://example.com/logo.png</logo>
<entry><title>Atom Episode</title><id>tag:example,1</id><published>2026-09-27T12:00:00Z</published><summary>Summary</summary>
<link rel="enclosure" type="audio/mpeg" href="https://example.com/a.mp3"/></entry></feed>`
	feed, err := Parse("https://example.com/feed.atom", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if feed.Title != "Atom Cast" || feed.ArtworkURL != "https://example.com/logo.png" || len(feed.Episodes) != 1 {
		t.Fatalf("unexpected feed: %#v", feed)
	}
	if feed.Episodes[0].AudioURL != "https://example.com/a.mp3" {
		t.Fatalf("unexpected episode: %#v", feed.Episodes[0])
	}
}

func TestParseSkipsNonHTTPEnclosures(t *testing.T) {
	raw := `<rss><channel><title>X</title><item><title>Bad</title><enclosure url="file:///etc/passwd" type="audio/mpeg"/></item></channel></rss>`
	if _, err := Parse("https://example.com/feed.xml", []byte(raw)); err == nil {
		t.Fatal("feed with no safe playable episodes should fail")
	}
}

func TestClientCachesAndUsesStaleOnFailure(t *testing.T) {
	hits := 0
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if fail {
			http.Error(w, "no", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<rss><channel><title>Test</title><item><title>E</title><enclosure url="https://example.com/e.mp3" type="audio/mpeg"/></item></channel></rss>`))
	}))
	defer srv.Close()
	c := NewClientWithHTTP(srv.Client(), time.Hour)
	feed, err := c.Fetch(context.Background(), srv.URL)
	if err != nil || feed.Title != "Test" {
		t.Fatalf("first fetch: %#v %v", feed, err)
	}
	if _, err = c.Fetch(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("cache miss: hits=%d", hits)
	}

	c.TTL = time.Nanosecond
	time.Sleep(time.Millisecond)
	fail = true
	stale, err := c.Fetch(context.Background(), srv.URL)
	if err != nil || stale.Title != "Test" {
		t.Fatalf("stale fallback: %#v %v", stale, err)
	}
}

// Real-world podcast feeds can exceed 5 MiB because of years of episode
// descriptions. Keep a bounded limit, but accept archives like Lage der Nation.
func TestClientAcceptsLargePodcastArchive(t *testing.T) {
	// An otherwise valid RSS document, slightly larger than the former 5 MiB
	// cap. The padding lives in the description as it does in large feeds.
	description := strings.Repeat("old episode notes ", 400000)
	body := `<rss><channel><title>Lage der Nation</title><item><title>Episode</title><description>` +
		description + `</description><enclosure url="https://example.com/ep.mp3" type="audio/mpeg"/></item></channel></rss>`
	if len(body) <= 5<<20 || len(body) >= maxFeedBytes {
		t.Fatalf("test feed size=%d is outside large-feed window", len(body))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	client := NewClientWithHTTP(srv.Client(), time.Minute)
	feed, err := client.Fetch(context.Background(), srv.URL)
	if err != nil || len(feed.Episodes) != 1 || feed.Episodes[0].AudioURL == "" {
		t.Fatalf("large RSS archive: episodes=%d err=%v", len(feed.Episodes), err)
	}
}

func TestFeedLimit(t *testing.T) {
	body := strings.Repeat("x", maxFeedBytes+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := NewClientWithHTTP(srv.Client(), time.Minute)
	if _, err := c.Fetch(context.Background(), srv.URL); err == nil {
		t.Fatal("oversized feed must be rejected")
	}
}

func TestFetchFreshRefreshesOnExplicitOpenAndKeepsStaleFallback(t *testing.T) {
	hits := 0
	fail := false
	title := "First"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if fail {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`<rss><channel><title>` + title + `</title><item><title>E</title><enclosure url="https://example.com/e.mp3" type="audio/mpeg"/></item></channel></rss>`))
	}))
	defer srv.Close()
	c := NewClientWithHTTP(srv.Client(), time.Hour)
	first, err := c.FetchFresh(context.Background(), srv.URL)
	if err != nil || first.Title != "First" {
		t.Fatalf("first fresh fetch: %#v %v", first, err)
	}
	title = "Second"
	second, err := c.FetchFresh(context.Background(), srv.URL)
	if err != nil || second.Title != "Second" || hits != 2 {
		t.Fatalf("explicit open must refresh: %#v hits=%d err=%v", second, hits, err)
	}
	fail = true
	stale, err := c.FetchFresh(context.Background(), srv.URL)
	if err != nil || stale.Title != "Second" {
		t.Fatalf("fresh fetch failure must use last cache: %#v err=%v", stale, err)
	}
}

func TestPodcastURLRejectsCredentialsAndZones(t *testing.T) {
	for _, raw := range []string{"https://user@example.org/feed", "http://[fe80::1%25eth0]/feed", "https:example.org"} {
		if ValidateFeedURL(raw) == nil || ValidateAudioURL(raw) == nil {
			t.Errorf("accepted unsafe URL: %q", raw)
		}
	}
	for _, raw := range []string{"https://example.org/feed?q=one", "http://example.org/media.mp3"} {
		if ValidateFeedURL(raw) != nil || ValidateAudioURL(raw) != nil {
			t.Errorf("rejected compatible URL: %q", raw)
		}
	}
}
