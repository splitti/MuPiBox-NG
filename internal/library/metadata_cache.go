package library

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MetadataCache keeps the tags read from media files across restarts, keyed
// by path, size and modification time. A boot then only stats the files:
// reading the tags of every file from a cold USB stick or SD card took 1.1 to
// 9 s on a Pi 4, and the HTTP server cannot listen before the scan.
//
// Each scanned root has its own shard file next to the configured path, with
// keys relative to that root. A shard is only held in memory while a scan of
// its root runs: a NAS share with 100k+ audio files made one global cache
// cost ~50 MB of RAM permanently, and loading it delayed every boot even
// though the boot scan only needs the local library's entries.
type MetadataCache struct {
	path   string // base path; shards are <base>-<root hash>.json
	mu     sync.Mutex
	shards map[string]*metadataShard
}

type metadataShard struct {
	path    string
	saveMu  sync.Mutex // one Save at a time, so an older snapshot never replaces a newer file
	mu      sync.Mutex
	users   int
	loaded  bool
	entries map[string]cachedMetadata // key: path relative to the root
	dirty   bool
	strings map[string]string // interned repeated tag values (artist, album, ...)
}

type cachedMetadata struct {
	Size    int64         `json:"size"`
	ModTime int64         `json:"mtime_ns"`
	Meta    MediaMetadata `json:"meta"`
}

// metadataCacheVersion changes whenever the tag readers or the file layout
// change, so old entries are read again instead of being trusted.
const metadataCacheVersion = 3

var (
	activeMetadataCacheMu sync.RWMutex
	activeMetadataCache   *MetadataCache
)

// UseMetadataCache makes every later scan read and update cache (nil turns
// caching off). cmd/mupibox sets it once before the first scan.
func UseMetadataCache(cache *MetadataCache) {
	activeMetadataCacheMu.Lock()
	activeMetadataCache = cache
	activeMetadataCacheMu.Unlock()
}

func currentMetadataCache() *MetadataCache {
	activeMetadataCacheMu.RLock()
	defer activeMetadataCacheMu.RUnlock()
	return activeMetadataCache
}

// OpenMetadataCache prepares a cache whose shards live next to path. Nothing
// is loaded here; a missing, unreadable or outdated shard simply starts
// empty, it is a pure speed-up and rebuilt by the next scan. The former
// single-file cache at path itself is obsolete and removed.
func OpenMetadataCache(path string) *MetadataCache {
	if path != "" {
		_ = os.Remove(path)
	}
	return &MetadataCache{path: path, shards: map[string]*metadataShard{}}
}

func (c *MetadataCache) shardPath(root string) string {
	if c.path == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(root))
	return strings.TrimSuffix(c.path, ".json") + "-" + hex.EncodeToString(sum[:8]) + ".json"
}

// acquire returns the shard of root, loading it for the first concurrent
// scan. Every acquire must be paired with release.
func (c *MetadataCache) acquire(root string) *metadataShard {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	shard := c.shards[root]
	if shard == nil {
		shard = &metadataShard{path: c.shardPath(root)}
		c.shards[root] = shard
	}
	c.mu.Unlock()
	shard.mu.Lock()
	defer shard.mu.Unlock()
	shard.users++
	if !shard.loaded {
		shard.entries, shard.strings = map[string]cachedMetadata{}, map[string]string{}
		shard.loadLocked()
		shard.loaded = true
	}
	return shard
}

// release saves the shard and frees its memory after the last scan of root.
func (c *MetadataCache) release(shard *metadataShard) {
	if c == nil || shard == nil {
		return
	}
	_ = shard.Save()
	shard.mu.Lock()
	defer shard.mu.Unlock()
	shard.users--
	if shard.users == 0 && !shard.dirty {
		shard.entries, shard.strings, shard.loaded = nil, nil, false
	}
}

// ForgetMetadata drops the cached tags of a source that is not coming back.
func ForgetMetadata(root string) {
	c := currentMetadataCache()
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if shard := c.shards[root]; shard != nil {
		shard.mu.Lock()
		busy := shard.users > 0
		shard.mu.Unlock()
		if busy {
			return
		}
		delete(c.shards, root)
	}
	if path := c.shardPath(root); path != "" {
		_ = os.Remove(path)
	}
}

// intern shares repeated tag values between the tracks of an album/series.
func (s *metadataShard) intern(meta MediaMetadata) MediaMetadata {
	for _, field := range []*string{&meta.Artist, &meta.AlbumArtist, &meta.Album, &meta.Series, &meta.Genre} {
		if *field == "" {
			continue
		}
		if shared, ok := s.strings[*field]; ok {
			*field = shared
		} else {
			s.strings[*field] = *field
		}
	}
	return meta
}

// loadLocked streams the shard file entry by entry instead of reading the
// whole (tens of MB) file into memory first.
func (s *metadataShard) loadLocked() {
	if s.path == "" {
		return
	}
	file, err := os.Open(s.path)
	if err != nil {
		return
	}
	defer file.Close()
	decoder := json.NewDecoder(bufio.NewReaderSize(file, 64<<10))
	entries := map[string]cachedMetadata{}
	expect := func(want json.Delim) bool {
		token, err := decoder.Token()
		return err == nil && token == want
	}
	if !expect('{') {
		return
	}
	versionOK := false
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return
		}
		switch token {
		case "version":
			var version int
			if decoder.Decode(&version) != nil || version != metadataCacheVersion {
				return
			}
			versionOK = true
		case "entries":
			if !versionOK || !expect('{') {
				return
			}
			for decoder.More() {
				keyToken, err := decoder.Token()
				key, isString := keyToken.(string)
				if err != nil || !isString {
					return
				}
				var entry cachedMetadata
				if decoder.Decode(&entry) != nil {
					return
				}
				entry.Meta = s.intern(entry.Meta)
				entries[key] = entry
			}
			if !expect('}') {
				return
			}
		default:
			var skip json.RawMessage
			if decoder.Decode(&skip) != nil {
				return
			}
		}
	}
	if versionOK {
		s.entries = entries
	}
}

// cached returns the stored tags when size and modification time match.
func (s *metadataShard) cached(key string, info fs.FileInfo) (MediaMetadata, bool) {
	if s == nil {
		return MediaMetadata{}, false
	}
	s.mu.Lock()
	entry, ok := s.entries[key]
	s.mu.Unlock()
	if ok && entry.Size == info.Size() && entry.ModTime == info.ModTime().UnixNano() {
		return entry.Meta, true
	}
	return MediaMetadata{}, false
}

// read reads the tags from the file and remembers them. Safe for concurrent use.
func (s *metadataShard) read(key, path, ext string, info fs.FileInfo) MediaMetadata {
	meta := readMediaMetadata(path, ext, info.Size())
	if s == nil {
		return meta
	}
	s.mu.Lock()
	meta = s.intern(meta)
	s.entries[key] = cachedMetadata{Size: info.Size(), ModTime: info.ModTime().UnixNano(), Meta: meta}
	s.dirty = true
	s.mu.Unlock()
	return meta
}

// forgetMissing drops entries that a complete scan of the root did not see,
// so deleted files do not accumulate.
func (s *metadataShard) forgetMissing(seen map[string]bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.entries {
		if !seen[key] {
			delete(s.entries, key)
			s.dirty = true
		}
	}
}

// Save writes the shard if a scan changed it, atomically via a temp file.
// Entries are encoded one by one, so no second copy of the cache is built.
func (s *metadataShard) Save() error {
	if s == nil || s.path == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		_ = tmp.Close()
		return nil
	}
	werr := writeMetadataShard(tmp, s.entries)
	if werr == nil {
		s.dirty = false
	}
	s.mu.Unlock()
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), s.path)
	}
	if werr != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
	}
	return werr
}

func writeMetadataShard(file *os.File, entries map[string]cachedMetadata) error {
	w := bufio.NewWriterSize(file, 64<<10)
	if _, err := fmt.Fprintf(w, `{"version":%d,"entries":{`, metadataCacheVersion); err != nil {
		return err
	}
	first := true
	for key, entry := range entries {
		rawKey, err := json.Marshal(key)
		if err != nil {
			return err
		}
		rawEntry, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		if !first {
			_ = w.WriteByte(',')
		}
		first = false
		_, _ = w.Write(rawKey)
		_ = w.WriteByte(':')
		if _, err := w.Write(rawEntry); err != nil {
			return err
		}
	}
	if _, err := w.WriteString("}}\n"); err != nil {
		return err
	}
	return w.Flush()
}
