package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func scanTitles(t *testing.T, root string) map[string]string {
	t.Helper()
	lib, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, folder := range lib.Folders {
		for _, track := range folder.Tracks {
			titles[filepath.Base(track.Path)] = track.Title
		}
	}
	return titles
}

func canonicalRoot(t *testing.T, root string) string {
	t.Helper()
	abs, err := filepath.Abs(root)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func shardFile(t *testing.T, cachePath, root string) string {
	t.Helper()
	return (&MetadataCache{path: cachePath}).shardPath(canonicalRoot(t, root))
}

// shardEntries loads the root's shard from disk like a fresh process would.
func shardEntries(t *testing.T, cachePath, root string) int {
	t.Helper()
	cache := &MetadataCache{path: cachePath, shards: map[string]*metadataShard{}}
	shard := cache.acquire(canonicalRoot(t, root))
	n := len(shard.entries)
	shard.mu.Lock()
	shard.users--
	shard.mu.Unlock()
	return n
}

func useCacheFile(t *testing.T, path string) *MetadataCache {
	t.Helper()
	cache := OpenMetadataCache(path)
	UseMetadataCache(cache)
	t.Cleanup(func() { UseMetadataCache(nil) })
	return cache
}

func TestScanReusesCachedTagsUntilTheFileChanges(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "music", "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	track := filepath.Join(album, "01.mp3")
	writeTaggedMP3(t, track, id3TextFrame("TIT2", "Titel A"))
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(track, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(dir, "library-metadata.json")
	useCacheFile(t, cachePath)
	if got := scanTitles(t, filepath.Join(dir, "music"))["01.mp3"]; got != "Titel A" {
		t.Fatalf("first scan title %q", got)
	}
	if _, err := os.Stat(shardFile(t, cachePath, filepath.Join(dir, "music"))); err != nil {
		t.Fatalf("cache shard not written: %v", err)
	}

	// Same size and modification time but different tags: a restarted
	// process must take the title from the cache instead of reading the file.
	writeTaggedMP3(t, track, id3TextFrame("TIT2", "Titel B"))
	if err := os.Chtimes(track, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	useCacheFile(t, cachePath)
	if got := scanTitles(t, filepath.Join(dir, "music"))["01.mp3"]; got != "Titel A" {
		t.Fatalf("unchanged file was read again: title %q", got)
	}

	// A new modification time means the tags may have changed.
	later := stamp.Add(time.Second)
	if err := os.Chtimes(track, later, later); err != nil {
		t.Fatal(err)
	}
	if got := scanTitles(t, filepath.Join(dir, "music"))["01.mp3"]; got != "Titel B" {
		t.Fatalf("changed file kept the cached title: %q", got)
	}
}

func TestMetadataCacheForgetsDeletedFiles(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "music", "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"01.mp3", "02.mp3"} {
		writeTaggedMP3(t, filepath.Join(album, name), id3TextFrame("TIT2", name))
	}
	cachePath := filepath.Join(dir, "library-metadata.json")
	useCacheFile(t, cachePath)
	scanTitles(t, filepath.Join(dir, "music"))
	if err := os.Remove(filepath.Join(album, "02.mp3")); err != nil {
		t.Fatal(err)
	}
	scanTitles(t, filepath.Join(dir, "music"))
	if n := shardEntries(t, cachePath, filepath.Join(dir, "music")); n != 1 {
		t.Fatalf("cache keeps %d entries after a delete, want 1", n)
	}
}

func TestMetadataCacheStartsEmptyOnBadFiles(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "music", "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaggedMP3(t, filepath.Join(album, "01.mp3"), id3TextFrame("TIT2", "Echt"))
	cachePath := filepath.Join(dir, "library-metadata.json")
	music := filepath.Join(dir, "music")
	for name, content := range map[string]string{
		"garbage":     "not json",
		"old version": `{"version":0,"entries":{"Album/01.mp3":{"size":1,"mtime_ns":1,"meta":{"title":"alt"}}}}`,
		"truncated":   `{"version":3,"entries":{"Album/01.mp3":{"size":1,`,
	} {
		if err := os.WriteFile(shardFile(t, cachePath, music), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if n := shardEntries(t, cachePath, music); n != 0 {
			t.Fatalf("%s: loaded %d entries", name, n)
		}
		useCacheFile(t, cachePath)
		if got := scanTitles(t, music)["01.mp3"]; got != "Echt" {
			t.Fatalf("%s: title %q", name, got)
		}
		if n := shardEntries(t, cachePath, music); n != 1 {
			t.Fatalf("%s: scan did not rewrite a valid cache (%d entries)", name, n)
		}
	}
}

func TestConcurrentScansShareTheMetadataCache(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "music", "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		name := filepath.Join(album, string(rune('a'+i))+".mp3")
		writeTaggedMP3(t, name, id3TextFrame("TIT2", "Titel "+string(rune('a'+i))))
	}
	cachePath := filepath.Join(dir, "library-metadata.json")
	useCacheFile(t, cachePath)
	done := make(chan error, 4)
	for g := 0; g < 4; g++ {
		go func() {
			_, err := Scan(filepath.Join(dir, "music"))
			done <- err
		}()
	}
	for g := 0; g < 4; g++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if n := shardEntries(t, cachePath, filepath.Join(dir, "music")); n != 20 {
		t.Fatalf("cache file holds %d entries, want 20", n)
	}
}

// Between scans no cache entries stay in memory, and the obsolete
// single-file cache of older releases is removed.
func TestMetadataShardIsReleasedAfterTheScan(t *testing.T) {
	dir := t.TempDir()
	music := filepath.Join(dir, "music", "Album")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaggedMP3(t, filepath.Join(music, "01.mp3"), id3TextFrame("TIT2", "Eins"))
	cachePath := filepath.Join(dir, "library-metadata.json")
	if err := os.WriteFile(cachePath, []byte(`{"version":2,"entries":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := useCacheFile(t, cachePath)
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("legacy cache file still present: %v", err)
	}
	scanTitles(t, filepath.Join(dir, "music"))
	shard := cache.shards[canonicalRoot(t, filepath.Join(dir, "music"))]
	if shard == nil || shard.loaded || shard.entries != nil || shard.users != 0 {
		t.Fatalf("shard kept in memory after the scan: %+v", shard)
	}
	if n := shardEntries(t, cachePath, filepath.Join(dir, "music")); n != 1 {
		t.Fatalf("shard on disk has %d entries", n)
	}
}
