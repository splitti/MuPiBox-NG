package applepodcasts

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSearchUsesPodcastCatalogAndReturnsRSSFeed(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Query().Get("term") != "Die Maus" ||
			r.URL.Query().Get("media") != "podcast" ||
			r.URL.Query().Get("entity") != "podcast" ||
			r.URL.Query().Get("country") != "DE" ||
			r.URL.Query().Get("limit") != "5" ||
			r.URL.Query().Get("explicit") != "No" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"resultCount":3,"results":[
			{"collectionId":1,"collectionName":"Die Maus zum Hören","artistName":"WDR","feedUrl":"https://example.com/maus.xml","collectionViewUrl":"https://podcasts.apple.com/de/podcast/id1","trackCount":35,"primaryGenreName":"Kids","artworkUrl600":"https://img.example.com/maus.png"},
			{"collectionId":2,"collectionName":"Ohne Feed","artistName":"WDR","trackCount":12},
			{"collectionId":3,"collectionName":"Doppelter Feed","artistName":"WDR","feedUrl":"https://example.com/maus.xml","trackCount":12}
		]}`)
	}))
	defer server.Close()

	client := NewClientWithHTTP(server.Client(), time.Minute)
	client.Endpoint = server.URL
	items, err := client.Search(context.Background(), " Die Maus ", "de", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%#v", items)
	}
	item := items[0]
	if item.Title != "Die Maus zum Hören" || item.Author != "WDR" ||
		item.FeedURL != "https://example.com/maus.xml" || item.EpisodeCount != 35 || item.Cover != "https://img.example.com/maus.png" {
		t.Fatalf("unexpected item: %#v", item)
	}

	items, err = client.Search(context.Background(), "Die Maus", "DE", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || hits != 1 {
		t.Fatalf("cache not used: hits=%d items=%#v", hits, items)
	}
}

func TestSearchValidationAndHTTPFailures(t *testing.T) {
	client := NewClientWithHTTP(http.DefaultClient, time.Minute)
	if _, err := client.Search(context.Background(), "ab", "DE", 5); err == nil {
		t.Fatal("expected short search to fail")
	}
	if _, err := client.Search(context.Background(), "valid", "D3", 5); err == nil {
		t.Fatal("expected invalid country to fail")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "busy", http.StatusTooManyRequests)
	}))
	defer server.Close()
	client.Endpoint = server.URL
	if _, err := client.Search(context.Background(), "valid", "DE", 5); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSearchEncodesTerms(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, _ := url.QueryUnescape(r.URL.Query().Get("term")); got != "Maus & Elefant" {
			t.Fatalf("unexpected term: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"resultCount":0,"results":[]}`)
	}))
	defer server.Close()
	client := NewClientWithHTTP(server.Client(), time.Minute)
	client.Endpoint = server.URL
	if _, err := client.Search(context.Background(), "Maus & Elefant", "DE", 10); err != nil {
		t.Fatal(err)
	}
}
