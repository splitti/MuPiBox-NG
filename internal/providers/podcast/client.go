package podcast

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/artwork"
)

const (
	defaultTTL   = 15 * time.Minute
	maxFeedBytes = 16 << 20
	maxEpisodes  = 500
)

type Episode struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	AudioURL    string    `json:"audio_url"`
	ArtworkURL  string    `json:"artwork_url,omitempty"`
	Published   time.Time `json:"published,omitempty"`
	DurationSec int64     `json:"duration_seconds,omitempty"`
}

type Feed struct {
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	ArtworkURL  string    `json:"artwork_url,omitempty"`
	Episodes    []Episode `json:"episodes"`
	FetchedAt   time.Time `json:"fetched_at"`
}

type cacheEntry struct {
	feed Feed
	at   time.Time
}

type Client struct {
	HTTP *http.Client
	TTL  time.Duration

	mu    sync.RWMutex
	cache map[string]cacheEntry
}

func NewClient() *Client {
	return &Client{
		HTTP:  artwork.NewSafeClient(artwork.DisallowLocalAndPrivate, 8*time.Second),
		TTL:   defaultTTL,
		cache: map[string]cacheEntry{},
	}
}

func NewClientWithHTTP(client *http.Client, ttl time.Duration) *Client {
	if ttl <= 0 {
		ttl = defaultTTL
	}
	return &Client{HTTP: client, TTL: ttl, cache: map[string]cacheEntry{}}
}

func ValidateFeedURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid podcast feed url: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("podcast feed url must use http or https, not %q", u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" || u.User != nil || u.Opaque != "" || strings.Contains(u.Hostname(), "%") {
		return errors.New("podcast feed url must have a valid host and no credentials")
	}
	return nil
}

func ValidateAudioURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid podcast audio url: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("podcast audio url must use http or https, not %q", u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" || u.User != nil || u.Opaque != "" || strings.Contains(u.Hostname(), "%") {
		return errors.New("podcast audio url must have a valid host and no credentials")
	}
	return nil
}

func FeedID(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:12])
}

func (c *Client) Peek(raw string) (Feed, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.cache[strings.TrimSpace(raw)]
	return entry.feed, ok
}

func (c *Client) Fetch(ctx context.Context, raw string) (Feed, error) {
	return c.fetch(ctx, raw, false)
}

// FetchFresh is used when the user explicitly opens a podcast. Phase 16
// requires that opening a feed refreshes it, while still allowing the last
// successfully parsed local cache entry to act as a stale fallback if the
// network/feed is temporarily unavailable. No background refresh job exists.
func (c *Client) FetchFresh(ctx context.Context, raw string) (Feed, error) {
	return c.fetch(ctx, raw, true)
}

func (c *Client) fetch(ctx context.Context, raw string, forceFresh bool) (Feed, error) {
	raw = strings.TrimSpace(raw)
	if err := ValidateFeedURL(raw); err != nil {
		return Feed{}, err
	}
	if c.HTTP == nil {
		return Feed{}, errors.New("podcast http client is unavailable")
	}
	now := time.Now()
	c.mu.RLock()
	entry, cached := c.cache[raw]
	c.mu.RUnlock()
	if !forceFresh && cached && now.Sub(entry.at) < c.TTL {
		return entry.feed, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return Feed{}, err
	}
	req.Header.Set("User-Agent", "MuPiBox-NG/Podcast")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if cached {
			return entry.feed, nil
		}
		return Feed{}, fmt.Errorf("fetch podcast feed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if cached {
			return entry.feed, nil
		}
		return Feed{}, fmt.Errorf("podcast feed returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes+1))
	if err != nil {
		if cached {
			return entry.feed, nil
		}
		return Feed{}, fmt.Errorf("read podcast feed: %w", err)
	}
	if len(data) > maxFeedBytes {
		if cached {
			return entry.feed, nil
		}
		return Feed{}, fmt.Errorf("podcast feed exceeds %d bytes", maxFeedBytes)
	}
	feed, err := Parse(raw, data)
	if err != nil {
		if cached {
			return entry.feed, nil
		}
		return Feed{}, err
	}
	feed.FetchedAt = now.UTC()
	c.mu.Lock()
	c.cache[raw] = cacheEntry{feed: feed, at: now}
	c.mu.Unlock()
	return feed, nil
}

type feedImage struct {
	Href string `xml:"href,attr"`
	URL  string `xml:"url"`
}

type rssEnclosure struct {
	URL  string `xml:"url,attr"`
	Type string `xml:"type,attr"`
}

type rssItem struct {
	Title       string         `xml:"title"`
	GUID        string         `xml:"guid"`
	Link        string         `xml:"link"`
	Description string         `xml:"description"`
	Summary     string         `xml:"summary"`
	PubDate     string         `xml:"pubDate"`
	Published   string         `xml:"published"`
	Duration    string         `xml:"duration"`
	Images      []feedImage    `xml:"image"`
	Thumbnails  []feedImage    `xml:"thumbnail"`
	Enclosures  []rssEnclosure `xml:"enclosure"`
}

type rssChannel struct {
	Title       string      `xml:"title"`
	Description string      `xml:"description"`
	Summary     string      `xml:"summary"`
	Images      []feedImage `xml:"image"`
	Items       []rssItem   `xml:"item"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
	Type string `xml:"type,attr"`
}

type atomEntry struct {
	Title     string      `xml:"title"`
	ID        string      `xml:"id"`
	Summary   string      `xml:"summary"`
	Content   string      `xml:"content"`
	Published string      `xml:"published"`
	Updated   string      `xml:"updated"`
	Duration  string      `xml:"duration"`
	Images    []feedImage `xml:"image"`
	Links     []atomLink  `xml:"link"`
}

type document struct {
	XMLName xml.Name
	Channel rssChannel `xml:"channel"`

	Title    string      `xml:"title"`
	Subtitle string      `xml:"subtitle"`
	Logo     string      `xml:"logo"`
	Icon     string      `xml:"icon"`
	Images   []feedImage `xml:"image"`
	Entries  []atomEntry `xml:"entry"`
}

var tagRE = regexp.MustCompile(`(?s)<[^>]+>`)

func cleanText(v string) string {
	v = html.UnescapeString(tagRE.ReplaceAllString(v, " "))
	return strings.Join(strings.Fields(v), " ")
}

func firstImage(images []feedImage) string {
	for _, image := range images {
		if v := strings.TrimSpace(image.Href); v != "" {
			return v
		}
		if v := strings.TrimSpace(image.URL); v != "" {
			return v
		}
	}
	return ""
}

func parseDate(v string) time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822,
		time.RFC3339, time.RFC3339Nano,
		"Mon, 02 Jan 2006 15:04:05 MST",
	} {
		if parsed, err := time.Parse(layout, v); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}

func parseDuration(v string) int64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(v, 10, 64); err == nil && seconds >= 0 {
		return seconds
	}
	parts := strings.Split(v, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	var total int64
	for _, part := range parts {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n < 0 {
			return 0
		}
		total = total*60 + n
	}
	return total
}

func stableEpisodeID(primary, audioURL, title, date string) string {
	key := strings.TrimSpace(primary)
	if key == "" {
		key = strings.TrimSpace(audioURL)
	}
	if key == "" {
		key = strings.TrimSpace(title) + "|" + strings.TrimSpace(date)
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16])
}

func Parse(feedURL string, data []byte) (Feed, error) {
	var doc document
	if err := xml.Unmarshal(data, &doc); err != nil {
		return Feed{}, fmt.Errorf("parse podcast feed: %w", err)
	}
	out := Feed{URL: feedURL, Episodes: []Episode{}}
	switch strings.ToLower(doc.XMLName.Local) {
	case "rss", "rdf":
		out.Title = cleanText(doc.Channel.Title)
		out.Description = cleanText(firstNonEmpty(doc.Channel.Description, doc.Channel.Summary))
		out.ArtworkURL = firstImage(doc.Channel.Images)
		for _, item := range doc.Channel.Items {
			audioURL := ""
			for _, enc := range item.Enclosures {
				if strings.TrimSpace(enc.URL) == "" {
					continue
				}
				if strings.HasPrefix(strings.ToLower(enc.Type), "audio/") || audioURL == "" {
					audioURL = strings.TrimSpace(enc.URL)
					if strings.HasPrefix(strings.ToLower(enc.Type), "audio/") {
						break
					}
				}
			}
			if ValidateAudioURL(audioURL) != nil {
				continue
			}
			art := firstImage(item.Images)
			if art == "" {
				art = firstImage(item.Thumbnails)
			}
			if art == "" {
				art = out.ArtworkURL
			}
			title := cleanText(item.Title)
			if title == "" {
				title = "Episode"
			}
			out.Episodes = append(out.Episodes, Episode{
				ID:          stableEpisodeID(item.GUID, audioURL, title, item.PubDate),
				Title:       title,
				Description: cleanText(firstNonEmpty(item.Description, item.Summary)),
				AudioURL:    audioURL,
				ArtworkURL:  art,
				Published:   parseDate(firstNonEmpty(item.PubDate, item.Published)),
				DurationSec: parseDuration(item.Duration),
			})
			if len(out.Episodes) >= maxEpisodes {
				break
			}
		}
	case "feed":
		out.Title = cleanText(doc.Title)
		out.Description = cleanText(doc.Subtitle)
		out.ArtworkURL = firstNonEmpty(firstImage(doc.Images), strings.TrimSpace(doc.Logo), strings.TrimSpace(doc.Icon))
		for _, entry := range doc.Entries {
			audioURL := ""
			for _, link := range entry.Links {
				if strings.EqualFold(strings.TrimSpace(link.Rel), "enclosure") && strings.TrimSpace(link.Href) != "" {
					if strings.HasPrefix(strings.ToLower(link.Type), "audio/") || audioURL == "" {
						audioURL = strings.TrimSpace(link.Href)
						if strings.HasPrefix(strings.ToLower(link.Type), "audio/") {
							break
						}
					}
				}
			}
			if ValidateAudioURL(audioURL) != nil {
				continue
			}
			art := firstImage(entry.Images)
			if art == "" {
				art = out.ArtworkURL
			}
			title := cleanText(entry.Title)
			if title == "" {
				title = "Episode"
			}
			date := firstNonEmpty(entry.Published, entry.Updated)
			out.Episodes = append(out.Episodes, Episode{
				ID:          stableEpisodeID(entry.ID, audioURL, title, date),
				Title:       title,
				Description: cleanText(firstNonEmpty(entry.Summary, entry.Content)),
				AudioURL:    audioURL,
				ArtworkURL:  art,
				Published:   parseDate(date),
				DurationSec: parseDuration(entry.Duration),
			})
			if len(out.Episodes) >= maxEpisodes {
				break
			}
		}
	default:
		return Feed{}, fmt.Errorf("unsupported podcast feed root %q", doc.XMLName.Local)
	}
	if strings.TrimSpace(out.Title) == "" {
		out.Title = "Podcast"
	}
	if len(out.Episodes) == 0 {
		return Feed{}, errors.New("podcast feed contains no playable audio episodes")
	}
	return out, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
