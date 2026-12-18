package lyrics

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// The memory cache used to keep every resolved lyric for the life of the
// process. It is now bounded; the disk cache still holds everything.
func TestResolverMemoryCacheIsBounded(t *testing.T) {
	r := NewResolver("")
	for i := 0; i < 3*lyricsMemoryCacheSize; i++ {
		r.putCache(fmt.Sprintf("key-%d", i), Result{Available: true, PlainLyrics: "la la"})
	}
	if n := len(r.memory); n > lyricsMemoryCacheSize {
		t.Fatalf("memory cache holds %d entries, limit %d", n, lyricsMemoryCacheSize)
	}
	newest := fmt.Sprintf("key-%d", 3*lyricsMemoryCacheSize-1)
	if _, ok := r.getCache(newest); !ok {
		t.Fatal("most recent entry was evicted")
	}
}

func TestResolverMemoryCacheDropsExpiredBeforeLive(t *testing.T) {
	r := NewResolver("")
	r.memory["stale"] = cacheEntry{FetchedAt: time.Now().Add(-lyricsCacheTTL - time.Hour), Result: Result{Available: true}}
	for i := 0; i < lyricsMemoryCacheSize; i++ {
		r.putCache(fmt.Sprintf("key-%d", i), Result{Available: true})
	}
	if _, ok := r.memory["stale"]; ok {
		t.Fatal("expired entry kept while live entries were evicted")
	}
	if _, ok := r.memory["key-0"]; !ok {
		t.Fatal("live entry evicted although an expired one could go")
	}
}

func TestResolverMemoryCacheConcurrentUse(t *testing.T) {
	r := NewResolver("")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				key := fmt.Sprintf("g%d-%d", g, i)
				r.putCache(key, Result{Available: true})
				r.getCache(key)
			}
		}(g)
	}
	wg.Wait()
	if n := len(r.memory); n > lyricsMemoryCacheSize {
		t.Fatalf("memory cache holds %d entries after concurrent use", n)
	}
}
