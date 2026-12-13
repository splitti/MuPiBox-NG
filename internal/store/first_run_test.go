package store

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestFirstRunClaimAtomic(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	var count atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			won, err := s.ClaimInitialAdminPassword("test-hash")
			if err != nil {
				t.Error(err)
			}
			if won {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatalf("claims=%d", count.Load())
	}
	if state, err := s.FirstRunState(); err != nil || state != "pending" {
		t.Fatalf("state=%q err=%v", state, err)
	}
	if err = s.FinishFirstRun("dismissed"); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveAdminPasswordHash(""); err != nil {
		t.Fatal(err)
	}
	if won, err := s.ClaimInitialAdminPassword("new-hash"); !won || err != nil {
		t.Fatalf("reclaim=%v err=%v", won, err)
	}
	if state, err := s.FirstRunState(); err != nil || state != "dismissed" {
		t.Fatalf("state=%q err=%v", state, err)
	}
}
