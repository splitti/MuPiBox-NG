package lyrics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	SyncNone = "none"
	SyncLine = "line"
	SyncWord = "word"
)

type Word struct {
	Text    string `json:"text"`
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
}

type Line struct {
	Text    string `json:"text"`
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
	Words   []Word `json:"words,omitempty"`
}

type Result struct {
	Available    bool   `json:"available"`
	Provider     string `json:"provider,omitempty"`
	SyncType     string `json:"sync_type"`
	Instrumental bool   `json:"instrumental,omitempty"`
	PlainLyrics  string `json:"plain_lyrics,omitempty"`
	Lines        []Line `json:"lines,omitempty"`
	Cached       bool   `json:"cached,omitempty"`
}

type Query struct {
	TrackID         string
	Title           string
	Artist          string
	Album           string
	DurationSeconds int
	LocalPath       string
	Source          string
	Cache           bool
}

type Resolver struct {
	HTTP     *http.Client
	CacheDir string

	mu     sync.Mutex
	memory map[string]cacheEntry
}

type cacheEntry struct {
	FetchedAt time.Time `json:"fetched_at"`
	Result    Result    `json:"result"`
}

func NewResolver(cacheDir string) *Resolver {
	return &Resolver{
		HTTP:     &http.Client{Timeout: 6 * time.Second},
		CacheDir: cacheDir,
		memory:   map[string]cacheEntry{},
	}
}

func (r *Resolver) Resolve(ctx context.Context, q Query) (Result, error) {
	q.Source = normalizeSource(q.Source)
	if strings.TrimSpace(q.Title) == "" {
		return Result{SyncType: SyncNone}, nil
	}
	if q.Source == "auto" || q.Source == "local" {
		if local, ok, err := resolveLocal(q.LocalPath, q.DurationSeconds); err != nil {
			return Result{}, err
		} else if ok {
			local.Provider = "local"
			local.Available = len(local.Lines) > 0
			return local, nil
		}
		if q.Source == "local" {
			return Result{SyncType: SyncNone}, nil
		}
	}

	if q.Source != "auto" && q.Source != "lrclib" {
		return Result{SyncType: SyncNone}, nil
	}
	// Never search by a title alone. Generic audiobook chapter names can
	// otherwise match unrelated (including explicit) songs.
	if strings.TrimSpace(q.Artist) == "" {
		return Result{SyncType: SyncNone}, nil
	}
	key := cacheKey(q)
	if q.Cache {
		if cached, ok := r.getCache(key); ok {
			cached.Cached = true
			return cached, nil
		}
	}
	out, err := r.resolveLRCLIB(ctx, q)
	if err != nil {
		return Result{}, err
	}
	if out.Available && q.Cache {
		r.putCache(key, out)
	}
	return out, nil
}

func normalizeSource(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "local", "lrclib":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "auto"
	}
}

func cacheKey(q Query) string {
	raw := strings.ToLower("strict-artist-duration-v2|" + strings.TrimSpace(q.TrackID) + "|" + strings.TrimSpace(q.Title) + "|" +
		strings.TrimSpace(q.Artist) + "|" + strings.TrimSpace(q.Album) + "|" +
		strconv.Itoa(q.DurationSeconds) + "|" + normalizeSource(q.Source))
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

// lyricsCacheTTL bounds how long a resolved lyric is reused. The disk cache
// keeps every entry; memory only holds the most recently used ones, so a
// long-running box does not keep each track it ever played in RAM.
const (
	lyricsCacheTTL        = 30 * 24 * time.Hour
	lyricsMemoryCacheSize = 256
)

func (r *Resolver) getCache(key string) (Result, bool) {
	ttl := lyricsCacheTTL
	r.mu.Lock()
	entry, ok := r.memory[key]
	r.mu.Unlock()
	if ok && time.Since(entry.FetchedAt) <= ttl {
		return entry.Result, true
	}
	if strings.TrimSpace(r.CacheDir) == "" {
		return Result{}, false
	}
	data, err := os.ReadFile(filepath.Join(r.CacheDir, key+".json"))
	if err != nil {
		return Result{}, false
	}
	if json.Unmarshal(data, &entry) != nil || time.Since(entry.FetchedAt) > ttl {
		return Result{}, false
	}
	r.remember(key, entry)
	return entry.Result, true
}

// remember stores entry in the bounded memory cache: expired entries go
// first, then the oldest fetched ones.
func (r *Resolver) remember(key string, entry cacheEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.memory[key]; !ok && len(r.memory) >= lyricsMemoryCacheSize {
		for k, e := range r.memory {
			if time.Since(e.FetchedAt) > lyricsCacheTTL {
				delete(r.memory, k)
			}
		}
		for len(r.memory) >= lyricsMemoryCacheSize {
			oldestKey, oldest := "", time.Time{}
			for k, e := range r.memory {
				if oldestKey == "" || e.FetchedAt.Before(oldest) {
					oldestKey, oldest = k, e.FetchedAt
				}
			}
			delete(r.memory, oldestKey)
		}
	}
	r.memory[key] = entry
}

func (r *Resolver) putCache(key string, result Result) {
	entry := cacheEntry{FetchedAt: time.Now().UTC(), Result: result}
	r.remember(key, entry)
	if strings.TrimSpace(r.CacheDir) == "" {
		return
	}
	if err := os.MkdirAll(r.CacheDir, 0o750); err != nil {
		return
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(r.CacheDir, key+".json"), data, 0o640)
}

type lrclibItem struct {
	ID           int64   `json:"id"`
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	PlainLyrics  string  `json:"plainLyrics"`
	SyncedLyrics string  `json:"syncedLyrics"`
}

func (r *Resolver) resolveLRCLIB(ctx context.Context, q Query) (Result, error) {
	client := r.HTTP
	if client == nil {
		client = &http.Client{Timeout: 6 * time.Second}
	}
	values := url.Values{}
	values.Set("track_name", q.Title)
	values.Set("artist_name", q.Artist)
	endpoint := "https://lrclib.net/api/search?" + values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("User-Agent", "MuPiBox-NG/0.1 (+https://mupibox.de)")
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("lrclib request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Result{SyncType: SyncNone}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, fmt.Errorf("lrclib returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return Result{}, err
	}
	var items []lrclibItem
	if err = json.Unmarshal(body, &items); err != nil {
		return Result{}, fmt.Errorf("decode lrclib response: %w", err)
	}
	item, ok := bestLRCLIBMatch(items, q)
	if !ok {
		return Result{SyncType: SyncNone}, nil
	}
	if item.Instrumental {
		return Result{Available: false, Provider: "lrclib", SyncType: SyncNone, Instrumental: true}, nil
	}
	lines, syncType := ParseLRC(item.SyncedLyrics, q.DurationSeconds)
	if len(lines) == 0 {
		return Result{Available: false, Provider: "lrclib", SyncType: SyncNone, PlainLyrics: item.PlainLyrics}, nil
	}
	return Result{
		Available: true, Provider: "lrclib", SyncType: syncType,
		PlainLyrics: item.PlainLyrics, Lines: lines,
	}, nil
}

// bestLRCLIBMatch deliberately fails closed. A matching chapter title is
// not evidence that a lyric belongs to a local audiobook or another artist.
func bestLRCLIBMatch(items []lrclibItem, q Query) (lrclibItem, bool) {
	title := normalizeText(q.Title)
	if title == "" || normalizeText(q.Artist) == "" {
		return lrclibItem{}, false
	}
	type scored struct {
		item  lrclibItem
		score int
	}
	var ranked []scored
	for _, item := range items {
		if normalizeText(item.TrackName) != title || !artistMatches(q.Artist, item.ArtistName) {
			continue
		}
		// Do not use a short pop song's lyrics for a long audiobook chapter.
		// Tolerate minor encoder/metadata duration rounding differences.
		if q.DurationSeconds > 0 && item.Duration > 0 {
			diff := item.Duration - float64(q.DurationSeconds)
			if diff < 0 {
				diff = -diff
			}
			limit := float64(q.DurationSeconds) * 0.05
			if limit < 5 {
				limit = 5
			} else if limit > 15 {
				limit = 15
			}
			if diff > limit {
				continue
			}
		}
		score := 100
		if album := normalizeText(q.Album); album != "" && normalizeText(item.AlbumName) == album {
			score += 30
		}
		if q.DurationSeconds > 0 && item.Duration > 0 {
			score += 30
		}
		if strings.TrimSpace(item.SyncedLyrics) != "" {
			score += 20
		}
		ranked = append(ranked, scored{item: item, score: score})
	}
	if len(ranked) == 0 {
		return lrclibItem{}, false
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	return ranked[0].item, true
}

// Multiple contributors can appear in Spotify's artist list. Match complete
// artist names, never substrings ("A" must not match "Adele").
func artistMatches(requested, candidate string) bool {
	got := normalizeText(candidate)
	if got == "" {
		return false
	}
	if normalizeText(requested) == got {
		return true
	}
	for _, artist := range strings.FieldsFunc(requested, func(r rune) bool { return r == ',' || r == ';' }) {
		if normalizeText(artist) == got {
			return true
		}
	}
	return false
}

func normalizeText(v string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(v))), " ")
}

func resolveLocal(audioPath string, durationSeconds int) (Result, bool, error) {
	audioPath = strings.TrimSpace(audioPath)
	if audioPath == "" {
		return Result{}, false, nil
	}
	ext := filepath.Ext(audioPath)
	stem := strings.TrimSuffix(audioPath, ext)
	candidates := []string{
		stem + ".elrc",
		stem + ".enhanced.lrc",
		stem + ".lrc",
		audioPath + ".lrc",
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Result{}, false, fmt.Errorf("read lyrics %s: %w", filepath.Base(path), err)
		}
		lines, syncType := ParseLRC(string(data), durationSeconds)
		if len(lines) == 0 {
			continue
		}
		return Result{Available: true, SyncType: syncType, Lines: lines}, true, nil
	}
	return Result{}, false, nil
}

var (
	lineTimestampRE = regexp.MustCompile(`^\s*\[(\d{1,3}):(\d{2}(?:\.\d{1,3})?)\]\s*(.*)$`)
	wordTimestampRE = regexp.MustCompile(`<(?:(\d{1,3}):)?(\d{1,2})(?:\.(\d{1,3}))?>`)
)

func ParseLRC(raw string, durationSeconds int) ([]Line, string) {
	var lines []Line
	for _, sourceLine := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		match := lineTimestampRE.FindStringSubmatch(sourceLine)
		if len(match) == 0 {
			continue
		}
		start, ok := parseMinuteSecond(match[1], match[2])
		if !ok {
			continue
		}
		body := strings.TrimSpace(match[3])
		words := parseEnhancedWords(body)
		clean := stripWordTimestamps(body)
		if clean == "" && len(words) == 0 {
			continue
		}
		lines = append(lines, Line{Text: clean, StartMS: start, Words: words})
	}
	if len(lines) == 0 {
		return nil, SyncNone
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].StartMS < lines[j].StartMS })
	for i := range lines {
		end := lines[i].StartMS + 4000
		if i+1 < len(lines) && lines[i+1].StartMS > lines[i].StartMS {
			end = lines[i+1].StartMS
		} else if durationSeconds > 0 {
			durationMS := int64(durationSeconds) * 1000
			if durationMS > lines[i].StartMS {
				end = durationMS
			}
		}
		lines[i].EndMS = end
		for j := range lines[i].Words {
			wordEnd := end
			if j+1 < len(lines[i].Words) && lines[i].Words[j+1].StartMS > lines[i].Words[j].StartMS {
				wordEnd = lines[i].Words[j+1].StartMS
			}
			lines[i].Words[j].EndMS = wordEnd
		}
	}
	syncType := SyncLine
	for _, line := range lines {
		if len(line.Words) > 0 {
			syncType = SyncWord
			break
		}
	}
	return lines, syncType
}

func parseMinuteSecond(minutes, seconds string) (int64, bool) {
	m, err := strconv.Atoi(minutes)
	if err != nil {
		return 0, false
	}
	s, err := strconv.ParseFloat(seconds, 64)
	if err != nil {
		return 0, false
	}
	return int64(float64(m)*60000 + s*1000 + 0.5), true
}

func parseEnhancedWords(body string) []Word {
	matches := wordTimestampRE.FindAllStringSubmatchIndex(body, -1)
	if len(matches) == 0 {
		return nil
	}
	var words []Word
	for i, idx := range matches {
		tag := body[idx[0]:idx[1]]
		start, ok := parseWordTimestamp(tag)
		if !ok {
			continue
		}
		textStart := idx[1]
		textEnd := len(body)
		if i+1 < len(matches) {
			textEnd = matches[i+1][0]
		}
		text := strings.TrimSpace(body[textStart:textEnd])
		if text == "" {
			continue
		}
		words = append(words, Word{Text: text, StartMS: start})
	}
	return words
}

func parseWordTimestamp(tag string) (int64, bool) {
	m := wordTimestampRE.FindStringSubmatch(tag)
	if len(m) == 0 {
		return 0, false
	}
	minutes := 0
	var err error
	if m[1] != "" {
		minutes, err = strconv.Atoi(m[1])
		if err != nil {
			return 0, false
		}
	}
	seconds, err := strconv.Atoi(m[2])
	if err != nil {
		return 0, false
	}
	ms := 0
	if m[3] != "" {
		fraction := m[3]
		switch len(fraction) {
		case 1:
			fraction += "00"
		case 2:
			fraction += "0"
		default:
			fraction = fraction[:3]
		}
		ms, err = strconv.Atoi(fraction)
		if err != nil {
			return 0, false
		}
	}
	return int64(minutes*60000 + seconds*1000 + ms), true
}

func stripWordTimestamps(body string) string {
	return strings.Join(strings.Fields(wordTimestampRE.ReplaceAllString(body, "")), " ")
}
