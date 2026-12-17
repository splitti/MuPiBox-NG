// Package artwork provides a small on-disk cache for provider-supplied
// remote images (Spotify album/playlist/artist covers today, any future
// HTTP-served artwork tomorrow). A repeatedly-rendered Home/admin/QML view
// must never re-fetch the same remote image on every render, and a
// provider outage must never take down an image that was already cached
// successfully -- see docs "Remote-Cover nicht bei jedem Render erneut
// laden".
package artwork

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// maxDownloadBytes bounds a single artwork download: generous for a
	// cover image, small enough that a misbehaving/huge response can never
	// exhaust disk or memory.
	maxDownloadBytes = 5 << 20
	downloadTimeout  = 8 * time.Second
)

// Cache downloads and stores remote artwork under Dir, keyed by a stable,
// caller-supplied key (e.g. "spotify:album:<id>") so re-resolving the same
// item is always a cache hit, never a re-download. The zero value is not
// usable -- always construct via New so concurrent Fetch calls share the
// in-flight-download bookkeeping.
type Cache struct {
	Dir    string
	Client *http.Client // nil uses the restricted public-network client

	mu       sync.Mutex
	inFlight map[string]*download

	// generation counts every stored or removed image, so callers that cache
	// something derived from the artwork (the Home payload) can tell when a
	// cover appeared, changed or went away.
	generation atomic.Uint64
}

type download struct {
	done chan struct{}
	path string
	err  error
}

// New returns a Cache rooted at dir. dir is created lazily on first
// download, never at construction time (a Cache with no artwork added yet
// must not leave an empty directory behind).
func New(dir string) *Cache {
	return &Cache{Dir: dir}
}

var defaultPublicArtworkClient = NewSafeClient(DisallowLocalAndPrivate, downloadTimeout)

func (c *Cache) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return defaultPublicArtworkClient
}

func cacheKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16])
}

// existingPath returns an already-cached file for key, if any, regardless
// of which extension it was originally stored under.
// cachedExtensions is every extension extensionForContentType can produce,
// in the byte order filepath.Glob used to return them.
var cachedExtensions = []string{".gif", ".jpg", ".png", ".webp"}

func (c *Cache) existingPath(key string) (string, bool) {
	// A few stats instead of filepath.Glob: Glob reads the whole cache
	// directory (about 900 files on a test box) for every lookup, and Home
	// looks up dozens of covers on every poll. Glob also matched in-flight
	// "<hash>.tmp-*" downloads.
	base := filepath.Join(c.Dir, cacheKeyHash(key))
	for _, ext := range cachedExtensions {
		if info, err := os.Stat(base + ext); err == nil && info.Mode().IsRegular() {
			return base + ext, true
		}
	}
	return "", false
}

// Generation changes whenever this cache stores or removes an image.
func (c *Cache) Generation() uint64 {
	return c.generation.Load()
}

// CachedPath is existingPath's exported, read-only counterpart: a cheap
// on-disk lookup that never downloads and never blocks on a network call,
// for a caller that wants to prefer an already-cached file (e.g. from a
// background prefetch) but must not pay Fetch's download cost on a hot
// request path. Returns "" if key has nothing cached yet.
func (c *Cache) CachedPath(key string) string {
	if path, ok := c.existingPath(key); ok {
		return path
	}
	return ""
}

// Delete removes every cached extension for key. Missing entries are not an
// error, which makes explicit "restore automatic artwork" operations safely
// idempotent.
func (c *Cache) Delete(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("artwork: key is required")
	}
	matches, err := filepath.Glob(filepath.Join(c.Dir, cacheKeyHash(key)+".*"))
	if err != nil {
		return err
	}
	for _, path := range matches {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	c.generation.Add(1)
	return nil
}

// Put stores caller-supplied artwork under the same stable cache key format
// used by Fetch. Unlike Fetch it intentionally replaces an existing cached
// image for the key; this is used when an admin uploads a custom cover.
func (c *Cache) Put(key string, data []byte, contentType string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", errors.New("artwork: key is required")
	}
	if len(data) == 0 {
		return "", errors.New("artwork: image data is empty")
	}
	if len(data) > maxDownloadBytes {
		return "", fmt.Errorf("artwork: exceeds %d byte limit", maxDownloadBytes)
	}
	if err := os.MkdirAll(c.Dir, 0755); err != nil {
		return "", fmt.Errorf("artwork cache dir: %w", err)
	}

	base := cacheKeyHash(key)
	tmp, err := os.CreateTemp(c.Dir, base+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	for _, old := range func() []string {
		matches, _ := filepath.Glob(filepath.Join(c.Dir, base+".*"))
		return matches
	}() {
		if old != tmpPath {
			_ = os.Remove(old)
		}
	}
	final := filepath.Join(c.Dir, base+extensionForContentType(contentType))
	if err := os.Rename(tmpPath, final); err != nil {
		return "", err
	}
	c.generation.Add(1)
	return final, nil
}

// Fetch returns the local file path for key's artwork, downloading it from
// url first if not already cached. Concurrent Fetch calls for the same key
// (e.g. two admin requests resolving the same album at once) share a
// single in-flight download instead of racing two writes of the same file.
// A download failure never corrupts the cache -- any previously cached
// file for key (if any) is left untouched, and the caller is expected to
// fall back to url itself or a placeholder (see internal/server's artwork
// wiring); this function itself never panics or blocks the caller of an
// unrelated key.
func (c *Cache) Fetch(ctx context.Context, key, url string) (string, error) {
	if strings.TrimSpace(key) == "" || strings.TrimSpace(url) == "" {
		return "", errors.New("artwork: key and url are required")
	}
	if path, ok := c.existingPath(key); ok {
		return path, nil
	}

	c.mu.Lock()
	if c.inFlight == nil {
		c.inFlight = map[string]*download{}
	}
	if d, ok := c.inFlight[key]; ok {
		c.mu.Unlock()
		<-d.done
		return d.path, d.err
	}
	d := &download{done: make(chan struct{})}
	c.inFlight[key] = d
	c.mu.Unlock()

	d.path, d.err = c.download(ctx, key, url)
	close(d.done)

	c.mu.Lock()
	delete(c.inFlight, key)
	c.mu.Unlock()
	return d.path, d.err
}

func (c *Cache) download(ctx context.Context, key, url string) (string, error) {
	// Re-check: another Fetch for the same key may have completed between
	// our first check in Fetch and taking the in-flight download slot.
	if path, ok := c.existingPath(key); ok {
		return path, nil
	}
	if err := os.MkdirAll(c.Dir, 0755); err != nil {
		return "", fmt.Errorf("artwork cache dir: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("artwork download: unexpected status %d", resp.StatusCode)
	}

	base := cacheKeyHash(key)
	tmp, err := os.CreateTemp(c.Dir, base+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once the rename below succeeds

	n, copyErr := io.Copy(tmp, io.LimitReader(resp.Body, maxDownloadBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n > maxDownloadBytes {
		return "", fmt.Errorf("artwork download: exceeds %d byte limit", maxDownloadBytes)
	}
	if n == 0 {
		return "", errors.New("artwork download: empty response body")
	}

	final := filepath.Join(c.Dir, base+extensionForContentType(resp.Header.Get("Content-Type")))
	// Rename is atomic on the same filesystem (both tmp and final live
	// under c.Dir): no partial/corrupt file is ever visible under the
	// final name, and a crash mid-download just leaves an orphaned .tmp-*
	// file rather than a broken cache entry.
	if err := os.Rename(tmpPath, final); err != nil {
		return "", err
	}
	c.generation.Add(1)
	return final, nil
}

func extensionForContentType(contentType string) string {
	mediaType, _, _ := strings.Cut(contentType, ";")
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".jpg" // image/jpeg and anything unrecognized: provider covers default to jpeg
	}
}
