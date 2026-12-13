package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"mupibox/internal/library"
)

// homeCacheMaxAge bounds what homeCacheKey cannot see: files copied into the
// music, NAS or coloring-page folders, feed titles held only in the podcast
// and ARD clients, and parental time windows. Everything changed through this
// process (navigation, media, settings, covers, rescans) rebuilds at once.
const homeCacheMaxAge = 30 * time.Second

// homeCacheKey changes whenever an input of Home() that lives in this process
// changes.
type homeCacheKey struct {
	dbChanges int64            // every row written to SQLite
	artwork   uint64           // every cover stored or removed
	library   *library.Library // rescans swap the snapshot
}

// homeCache keeps the last encoded /api/home body. The touchscreen polls Home
// every few seconds; rebuilding it walked every row and looked up dozens of
// covers each time, and the 53 KB answer was parsed and compared in QML on
// every poll. The ETag (a hash of the body) lets the UI skip unchanged
// payloads with 304.
type homeCache struct {
	mu     sync.Mutex
	key    homeCacheKey
	built  time.Time
	body   []byte
	etag   string
	builds int // for tests
}

func (a *API) homeCacheKey() (homeCacheKey, bool) {
	key := homeCacheKey{library: a.librarySnapshot()}
	if a.Store != nil {
		n, err := a.Store.ChangeCount()
		if err != nil {
			return key, false
		}
		key.dbChanges = n
	}
	if a.ArtworkCache != nil {
		key.artwork = a.ArtworkCache.Generation()
	}
	return key, true
}

// homeResponse returns the encoded Home payload and its ETag, rebuilding it
// only when the key changed or the cached copy is older than homeCacheMaxAge.
func (a *API) homeResponse(now time.Time) ([]byte, string, error) {
	c := &a.homeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	// Read the key before building: a write during the build then shows up
	// as a changed key on the next request instead of being cached over.
	key, keyOK := a.homeCacheKey()
	if keyOK && c.body != nil && c.key == key && now.Sub(c.built) < homeCacheMaxAge && !now.Before(c.built) {
		return c.body, c.etag, nil
	}
	started := time.Now()
	body, err := json.Marshal(a.Home())
	if err != nil {
		return nil, "", err
	}
	if c.builds == 0 {
		log.Printf("MUPIBOX_HOME_FIRST_BUILD %dms", time.Since(started).Milliseconds())
	}
	body = append(body, '\n') // byte-identical to jsonResponse's Encoder
	sum := sha256.Sum256(body)
	c.key, c.built, c.body = key, now, body
	c.etag = `"` + hex.EncodeToString(sum[:16]) + `"`
	c.builds++
	if !keyOK {
		// Without a reliable key the copy must not be reused.
		c.body = nil
	}
	return body, c.etag, nil
}

func (a *API) serveHome(w http.ResponseWriter, r *http.Request) {
	body, etag, err := a.homeResponse(time.Now())
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-store")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// etagMatches implements the If-None-Match comparison (weak, list, "*").
func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == "*" || (candidate != "" && candidate == etag) {
			return true
		}
	}
	return false
}
