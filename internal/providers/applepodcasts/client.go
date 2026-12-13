package applepodcasts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mupibox/internal/artwork"
	podcastprovider "mupibox/internal/providers/podcast"
)

const (
	defaultEndpoint = "https://itunes.apple.com/search"
	maxBodyBytes    = 2 << 20
	defaultTTL      = 10 * time.Minute
)

type SearchResult struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	Cover        string `json:"cover,omitempty"`
	Author       string `json:"author,omitempty"`
	FeedURL      string `json:"feed_url"`
	AppleURL     string `json:"apple_url,omitempty"`
	EpisodeCount int    `json:"episode_count,omitempty"`
	Genre        string `json:"genre,omitempty"`
}

type cacheEntry struct {
	items []SearchResult
	at    time.Time
}

type Client struct {
	HTTP     *http.Client
	Endpoint string
	TTL      time.Duration

	mu    sync.RWMutex
	cache map[string]cacheEntry
}

func NewClient() *Client {
	return &Client{
		HTTP:     artwork.NewSafeClient(artwork.DisallowLocalAndPrivate, 8*time.Second),
		Endpoint: defaultEndpoint,
		TTL:      defaultTTL,
		cache:    map[string]cacheEntry{},
	}
}

func NewClientWithHTTP(client *http.Client, ttl time.Duration) *Client {
	if ttl <= 0 {
		ttl = defaultTTL
	}
	return &Client{HTTP: client, Endpoint: defaultEndpoint, TTL: ttl, cache: map[string]cacheEntry{}}
}

func normalizeCountry(raw string) (string, error) {
	country := strings.ToUpper(strings.TrimSpace(raw))
	if country == "" {
		country = "DE"
	}
	if len(country) != 2 {
		return "", errors.New("Apple Podcasts country must be a two-letter code")
	}
	for _, r := range country {
		if r < 'A' || r > 'Z' {
			return "", errors.New("Apple Podcasts country must be a two-letter code")
		}
	}
	return country, nil
}

// Only return web artwork; it will be fetched through the Admin artwork proxy.
func firstNonEmptyArtwork(values ...string) string {
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		parsed, err := url.Parse(value)
		if err == nil && parsed.Host != "" && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.User == nil {
			return value
		}
	}
	return ""
}

func cloneResults(in []SearchResult) []SearchResult {
	out := make([]SearchResult, len(in))
	copy(out, in)
	return out
}

func (c *Client) Search(ctx context.Context, query, country string, limit int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 3 {
		return nil, errors.New("Apple Podcasts search requires at least 3 characters")
	}
	if len([]rune(query)) > 120 {
		return nil, errors.New("Apple Podcasts search is too long")
	}
	country, err := normalizeCountry(country)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 15
	}
	if limit > 25 {
		limit = 25
	}
	key := country + "\x00" + strings.ToLower(query) + fmt.Sprintf("\x00%d", limit)
	c.mu.RLock()
	cached, ok := c.cache[key]
	c.mu.RUnlock()
	if ok && time.Since(cached.at) < c.TTL {
		return cloneResults(cached.items), nil
	}
	if c.HTTP == nil {
		return nil, errors.New("Apple Podcasts HTTP client is unavailable")
	}

	endpoint := strings.TrimSpace(c.Endpoint)
	if endpoint == "" {
		endpoint = defaultEndpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	params := u.Query()
	params.Set("term", query)
	params.Set("media", "podcast")
	params.Set("entity", "podcast")
	params.Set("country", country)
	params.Set("limit", fmt.Sprint(limit))
	params.Set("explicit", "No")
	u.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MuPiBox-NG/Apple-Podcasts-Discovery")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Apple Podcasts search failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Apple Podcasts returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBodyBytes {
		return nil, errors.New("Apple Podcasts response is too large")
	}
	var payload struct {
		Results []struct {
			CollectionID      int64  `json:"collectionId"`
			CollectionName    string `json:"collectionName"`
			ArtistName        string `json:"artistName"`
			FeedURL           string `json:"feedUrl"`
			CollectionViewURL string `json:"collectionViewUrl"`
			ArtworkURL600     string `json:"artworkUrl600"`
			ArtworkURL100     string `json:"artworkUrl100"`
			TrackCount        int    `json:"trackCount"`
			PrimaryGenreName  string `json:"primaryGenreName"`
		} `json:"results"`
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("decode Apple Podcasts response: %w", err)
	}

	items := make([]SearchResult, 0, len(payload.Results))
	seenFeeds := map[string]bool{}
	for _, result := range payload.Results {
		feedURL := strings.TrimSpace(result.FeedURL)
		if feedURL == "" || podcastprovider.ValidateFeedURL(feedURL) != nil || seenFeeds[feedURL] {
			continue
		}
		title := strings.TrimSpace(result.CollectionName)
		if title == "" {
			continue
		}
		seenFeeds[feedURL] = true
		items = append(items, SearchResult{
			ID: result.CollectionID, Title: title, Author: strings.TrimSpace(result.ArtistName),
			FeedURL: feedURL, AppleURL: strings.TrimSpace(result.CollectionViewURL),
			Cover:        firstNonEmptyArtwork(result.ArtworkURL600, result.ArtworkURL100),
			EpisodeCount: result.TrackCount, Genre: strings.TrimSpace(result.PrimaryGenreName),
		})
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cacheEntry{}
	}
	c.cache[key] = cacheEntry{items: cloneResults(items), at: time.Now()}
	c.mu.Unlock()
	return items, nil
}
