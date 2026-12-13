package server

import (
	"context"
	"os"
	"sync"
)

// Scoped decoded PCM caches. The native level track uses ~11.4 MiB at
// 48 kHz; the menu track another ~5.6 MiB. A 20 MiB / two-slot music
// cache keeps both warm but evicts older apps, and effect caching stays
// at the original 2 MiB budget. No unbounded preload API is introduced.
const effectCacheBudget = 2 << 20
const effectCacheSlots = 16
const musicCacheBudget = 20 << 20
const musicCacheSlots = 2

type effectKey struct{ owner, path string }
type cachedEffect struct {
	source os.FileInfo
	pcm    []int16
	used   uint64
}
type pluginEffectCache struct {
	mu      sync.Mutex
	decoder chan struct{}
	entries map[effectKey]cachedEffect
	bytes   int
	clock   uint64
	budget  int
	slots   int
}

func newEffectCache() *pluginEffectCache {
 return newBoundedAudioCache(effectCacheBudget, effectCacheSlots)
}
func newBoundedAudioCache(budget, slots int) *pluginEffectCache {
 return &pluginEffectCache{
  decoder: make(chan struct{}, 1),
  entries: make(map[effectKey]cachedEffect),
  budget: budget, slots: slots,
 }
}

var pluginEffects = newEffectCache()
var pluginMusicCache = newBoundedAudioCache(musicCacheBudget, musicCacheSlots)

func (c *pluginEffectCache) hit(key effectKey, info os.FileInfo) []int16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || !os.SameFile(entry.source, info) || entry.source.Size() != info.Size() || !entry.source.ModTime().Equal(info.ModTime()) {
		return nil
	}
	c.clock++
	entry.used = c.clock
	c.entries[key] = entry
	return entry.pcm
}

func (c *pluginEffectCache) load(ctx context.Context, owner, path string, decode func(context.Context, string, bool) ([]int16, error)) ([]int16, error) {
 return c.loadKind(ctx, owner, path, decode, false)
}
func (c *pluginEffectCache) loadMusic(ctx context.Context, owner, path string, decode func(context.Context, string, bool) ([]int16, error)) ([]int16, error) {
 return c.loadKind(ctx, owner, path, decode, true)
}
func (c *pluginEffectCache) loadKind(ctx context.Context, owner, path string, decode func(context.Context, string, bool) ([]int16, error), music bool) ([]int16, error) {
 key := effectKey{owner, path}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if pcm := c.hit(key, info); pcm != nil {
		return pcm, nil
	}
	select {
	case c.decoder <- struct{}{}:
		defer func() { <-c.decoder }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	info, err = os.Stat(path)
	if err != nil {
		return nil, err
	}
	if pcm := c.hit(key, info); pcm != nil {
		return pcm, nil
	}
	pcm, err := decode(ctx, path, music)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remove(key)
	size := len(pcm) * 2
 // A single oversized sample may play if the decoder itself accepted it,
 // but must never crowd out every existing cached track.
 if size > c.budget { return pcm, nil }
 for c.bytes+size > c.budget || len(c.entries) >= c.slots {
		var oldest effectKey
		var age uint64
		for candidate, entry := range c.entries {
			if age == 0 || entry.used < age {
				oldest = candidate
				age = entry.used
			}
		}
		if age == 0 {
			return pcm, nil
		}
		c.remove(oldest)
	}
	c.clock++
	c.entries[key] = cachedEffect{info, pcm, c.clock}
	c.bytes += size
	return pcm, nil
}

// Called with mu held.
func (c *pluginEffectCache) remove(key effectKey) {
	c.bytes -= 2 * len(c.entries[key].pcm)
	delete(c.entries, key)
}

func (c *pluginEffectCache) forget(owner string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if key.owner == owner {
			c.remove(key)
		}
	}
}
