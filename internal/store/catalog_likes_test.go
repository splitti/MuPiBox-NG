package store

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestCatalogLikesMigrateOnceAndSurviveReopen(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "mupibox.db")
	s, err := Open(dbFile)
	if err != nil {
		t.Fatal(err)
	}
	legacy := map[string]bool{"community.tictactoe": true}
	likes, err := s.InitializeCatalogLikes(legacy)
	if err != nil || !likes["community.tictactoe"] {
		t.Fatalf("legacy migration: %v %v", likes, err)
	}
	likes, err = s.SetCatalogLike("community.tictactoe", false)
	if err != nil || likes["community.tictactoe"] {
		t.Fatalf("unlike: %v %v", likes, err)
	}
	likes, err = s.SetCatalogLike("community.mupi-chess", true)
	if err != nil || !likes["community.mupi-chess"] {
		t.Fatalf("new like: %v %v", likes, err)
	}
	// Re-importing the old JSON must not resurrect an intentionally removed vote.
	likes, err = s.InitializeCatalogLikes(legacy)
	if err != nil || likes["community.tictactoe"] {
		t.Fatalf("stale legacy likes imported again: %v %v", likes, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	likes, initialized, err := s.LoadCatalogLikes()
	if err != nil || !initialized || len(likes) != 1 || !likes["community.mupi-chess"] {
		t.Fatalf("database votes missing after restart: %v %v %v", likes, initialized, err)
	}
}

func TestCatalogLikesConcurrentDatabaseUpdates(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	for _, id := range []string{"community.tictactoe", "community.mupi-chess", "community.mupi-beatbox"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := s.SetCatalogLike(id, true); err != nil {
				t.Error(err)
			}
		}(id)
	}
	wg.Wait()
	likes, initialized, err := s.LoadCatalogLikes()
	if err != nil || !initialized || len(likes) != 3 {
		t.Fatalf("concurrent likes lost: %v %v %v", likes, initialized, err)
	}
}

func TestCatalogLikesInitializeEmptyIsPersistent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	likes, initialized, err := s.LoadCatalogLikes()
	if err != nil || initialized || len(likes) != 0 {
		t.Fatalf("new database should be uninitialized: %v %v %v", likes, initialized, err)
	}
	if _, err := s.InitializeCatalogLikes(nil); err != nil {
		t.Fatal(err)
	}
	likes, initialized, err = s.LoadCatalogLikes()
	if err != nil || !initialized || len(likes) != 0 {
		t.Fatalf("initialized empty votes not retained: %v %v %v", likes, initialized, err)
	}
}
