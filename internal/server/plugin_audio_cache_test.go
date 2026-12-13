package server

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestPreparedEffectsShareDecoderAndRespectBudget(t *testing.T) {
	c := newEffectCache()
	path := filepath.Join(t.TempDir(), "sound.wav")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	decode := func(context.Context, string, bool) ([]int16, error) { calls.Add(1); return make([]int16, 240000), nil }
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.load(context.Background(), "one", path, decode); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate decodes", calls.Load())
	}
	replacement := path + ".new"
	if err := os.WriteFile(replacement, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if _, err := c.load(context.Background(), "one", path, decode); err != nil || calls.Load() != 2 {
		t.Fatal("replaced file reused", calls.Load(), err)
	}
	for _, owner := range []string{"two", "three", "four", "five"} {
		if _, err := c.load(context.Background(), owner, path, decode); err != nil {
			t.Fatal(err)
		}
	}
	if c.bytes > effectCacheBudget || len(c.entries) != 4 || c.entries[effectKey{"one", path}].pcm != nil {
		t.Fatal("bad eviction", c.bytes)
	}
	c.forget("two")
	if len(c.entries) != 3 || calls.Load() != 6 {
		t.Fatal("bad owner cleanup", calls.Load())
	}
}
