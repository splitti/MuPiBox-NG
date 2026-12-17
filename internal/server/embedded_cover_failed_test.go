package server

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Failure entries only suppress retries for embeddedCoverRetryAfter. They
// used to stay in memory forever, one per broken file version.
func TestEmbeddedCoverFailureMapDropsOutdatedEntries(t *testing.T) {
	a := &API{}
	s := a.embeddedCoverRuntime()
	old := time.Now().Add(-embeddedCoverRetryAfter - time.Minute)
	for i := 0; i < 500; i++ {
		s.failed[fmt.Sprintf("old-%d", i)] = old
	}
	s.failed["recent"] = time.Now().Add(-time.Minute)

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
	if n := len(s.failed); n != 2 {
		t.Fatalf("outdated failure entries kept: %d entries", n)
	}
}
