package pluginapps

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestCatalogLikesArePersistentLocalVotes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugins")
	likes, err := LoadCatalogLikes(dir)
	if err != nil || len(likes) != 0 {
		t.Fatalf("initial likes: %v %v", likes, err)
	}
	likes, err = SetCatalogLike(dir, "community.tictactoe", true)
	if err != nil || !likes["community.tictactoe"] {
		t.Fatalf("liked: %v %v", likes, err)
	}
	data, err := os.Stat(filepath.Join(dir, catalogLikesFile))
	if err != nil || data.Mode().Perm() != 0600 {
		t.Fatalf("unsafe likes file permissions: %v %v", data, err)
	}
	again, err := LoadCatalogLikes(dir)
	if err != nil || !again["community.tictactoe"] {
		t.Fatalf("lost like: %v %v", again, err)
	}
	again, err = SetCatalogLike(dir, "community.tictactoe", false)
	if err != nil || len(again) != 0 {
		t.Fatalf("unlike: %v %v", again, err)
	}
	if _, err = SetCatalogLike(dir, "../escape", true); err == nil {
		t.Fatal("invalid app id accepted")
	}
}

func TestCatalogLikesConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for _, id := range []string{"community.tictactoe", "official.klang-memory", "community.mupi-chess"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := SetCatalogLike(dir, id, true); err != nil {
				t.Error(err)
			}
		}(id)
	}
	wg.Wait()
	likes, err := LoadCatalogLikes(dir)
	if err != nil || len(likes) != 3 {
		t.Fatalf("lost concurrent likes: %v %v", likes, err)
	}
}
