package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mupibox/internal/library"
)

func failureMapSizes(s *embeddedCoverState) (mapLen, ringLen int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.failed), s.failedCount
}

// A failure is remembered through the extraction path and suppresses
// retries; failures outside the retry window are dropped when a new one
// is remembered.
func TestEmbeddedCoverFailureMapDropsOutdatedEntries(t *testing.T) {
	a := &API{}
	s := a.embeddedCoverRuntime()
	start := time.Now().Add(-embeddedCoverRetryAfter - time.Hour)
	s.mu.Lock()
	for i := 0; i < 500; i++ {
		s.rememberFailureLocked(fmt.Sprintf("old-%d", i), start.Add(time.Duration(i)*time.Millisecond))
	}
	s.rememberFailureLocked("recent", time.Now().Add(-time.Minute))
	s.mu.Unlock()

	missing := filepath.Join(t.TempDir(), "missing.mp3")
	call := &embeddedCoverCall{done: make(chan struct{})}
	s.calls["new"] = call
	a.extractEmbeddedCover(s, call, "new", "embedded-cover:new", missing)
	<-call.done

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.failed["new"]; !ok {
		t.Fatal("the new failure must be remembered")
	}
	if _, ok := s.failed["recent"]; !ok {
		t.Fatal("a failure inside the retry window must be kept")
	}
	if len(s.failed) != 2 || s.failedCount != 2 {
		t.Fatalf("outdated failure entries kept: map=%d ring=%d", len(s.failed), s.failedCount)
	}
}

// A large library with many broken files: memory stays at the cap however
// many failures happen, expired entries go first, and inside the window
// the newest failures are the ones kept.
func TestEmbeddedCoverFailureMapIsBounded(t *testing.T) {
	s := (&API{}).embeddedCoverRuntime()
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < 50*embeddedCoverFailedMax; i++ {
		now = now.Add(50 * time.Millisecond) // 1024 failures in 51 s, all inside one retry window
		s.rememberFailureLocked(fmt.Sprintf("/nas/broken/%06d.mp3", i), now)
		if len(s.failed) > embeddedCoverFailedMax || s.failedCount > embeddedCoverFailedMax {
			t.Fatalf("after %d failures: map=%d ring=%d", i+1, len(s.failed), s.failedCount)
		}
	}
	last := 50*embeddedCoverFailedMax - 1
	if _, ok := s.failed[fmt.Sprintf("/nas/broken/%06d.mp3", last)]; !ok {
		t.Fatal("the newest failure must be kept")
	}
	if _, ok := s.failed[fmt.Sprintf("/nas/broken/%06d.mp3", last-embeddedCoverFailedMax)]; ok {
		t.Fatal("the oldest failure beyond the cap must be gone")
	}
	// Once the window has passed, the next failure clears everything older.
	s.rememberFailureLocked("/nas/broken/late.mp3", now.Add(embeddedCoverRetryAfter+time.Second))
	if len(s.failed) != 1 || s.failedCount != 1 {
		t.Fatalf("expired entries kept: map=%d ring=%d", len(s.failed), s.failedCount)
	}
}

// The ring can hold two entries for one file (it is remembered again while
// its older entry is still queued, for example after the map entry was
// moved out of its window). Expiring the older entry must not forget the
// newer failure.
func TestEmbeddedCoverFailureOlderDuplicateDoesNotRemoveNewer(t *testing.T) {
	s := (&API{}).embeddedCoverRuntime()
	t0 := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rememberFailureLocked("a", t0)
	newer := t0.Add(time.Minute)
	s.rememberFailureLocked("a", newer)
	if s.failedCount != 2 {
		t.Fatalf("precondition: two queued entries for a, got %d", s.failedCount)
	}
	s.rememberFailureLocked("b", t0.Add(embeddedCoverRetryAfter+30*time.Second)) // expires a@t0 only
	if at, ok := s.failed["a"]; !ok || !at.Equal(newer) {
		t.Fatalf("expiring the older entry of a removed its newer failure: %v %v", at, ok)
	}
	s.rememberFailureLocked("c", newer.Add(embeddedCoverRetryAfter)) // now a@newer expires too
	if _, ok := s.failed["a"]; ok {
		t.Fatal("a must be gone once its newer entry expired")
	}
	if len(s.failed) != 2 || s.failedCount != 2 {
		t.Fatalf("map=%d ring=%d, want b and c", len(s.failed), s.failedCount)
	}
}

// The retry behavior is unchanged: a broken file is read once per retry
// window, also under concurrent requests, and again after the window.
func TestEmbeddedCoverBrokenFileIsRetriedOnlyAfterWindow(t *testing.T) {
	root := t.TempDir()
	lib := &library.Library{Root: root, Roots: []string{root}}
	broken := filepath.Join(root, "album", "01.mp3")
	if err := os.MkdirAll(filepath.Dir(broken), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("not an mp3"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &API{}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.embeddedCover(context.Background(), lib, broken)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err == nil {
			t.Fatal("a broken file has no cover")
		}
	}
	s := a.embeddedCoverRuntime()
	if m, r := failureMapSizes(s); m != 1 || r != 1 {
		t.Fatalf("one broken file must leave one failure: map=%d ring=%d", m, r)
	}
	if _, err := a.embeddedCover(context.Background(), lib, broken); !errors.Is(err, library.ErrNoEmbeddedPicture) {
		t.Fatalf("inside the window the failure is answered from memory: %v", err)
	}
	// Move the remembered failure out of its window: the next request reads
	// the file again.
	s.mu.Lock()
	for version := range s.failed {
		s.failed[version] = time.Now().Add(-embeddedCoverRetryAfter - time.Second)
	}
	s.mu.Unlock()
	if _, err := a.embeddedCover(context.Background(), lib, broken); err == nil {
		t.Fatal("a broken file has no cover")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failed) != 1 {
		t.Fatalf("the retried failure must be remembered once: map=%d", len(s.failed))
	}
	for _, at := range s.failed {
		if time.Since(at) > time.Minute {
			t.Fatalf("the file was not read again after its window (failure from %s)", at)
		}
	}
}

func BenchmarkEmbeddedCoverRememberFailureAtCap(b *testing.B) {
	s := (&API{}).embeddedCoverRuntime()
	now := time.Now()
	keys := make([]string, 4*embeddedCoverFailedMax)
	for i := range keys {
		keys[i] = fmt.Sprintf("/nas/library/artist-%04d/album/track-%02d.mp3\x00123456\x001700000000000000000", i/12, i%12)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < embeddedCoverFailedMax; i++ {
		s.rememberFailureLocked(keys[i], now)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now = now.Add(time.Millisecond)
		s.rememberFailureLocked(keys[i%len(keys)], now)
	}
}
