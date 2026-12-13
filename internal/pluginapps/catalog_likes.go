package pluginapps

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Likes are one local vote per MuPiBox, not a shared community counter.
// Storing them next to plugin packages keeps them across app updates.
const catalogLikesFile = ".catalog-likes.json"

var catalogLikesMu sync.Mutex

func loadCatalogLikesUnlocked(root string) (map[string]bool, error) {
	filename := filepath.Join(root, catalogLikesFile)
	data, err := os.ReadFile(filename)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) > 64*1024 {
		return nil, errors.New("catalog likes file too large")
	}
	likes := make(map[string]bool)
	if err := json.Unmarshal(data, &likes); err != nil {
		return nil, fmt.Errorf("invalid catalog likes file: %w", err)
	}
	for id, liked := range likes {
		if !CheckID(id) || !liked {
			delete(likes, id)
		}
	}
	return likes, nil
}

func LoadCatalogLikes(root string) (map[string]bool, error) {
	catalogLikesMu.Lock()
	defer catalogLikesMu.Unlock()
	return loadCatalogLikesUnlocked(root)
}

func SetCatalogLike(root, id string, liked bool) (map[string]bool, error) {
	if !CheckID(id) {
		return nil, errors.New("invalid catalog app ID")
	}
	catalogLikesMu.Lock()
	defer catalogLikesMu.Unlock()
	likes, err := loadCatalogLikesUnlocked(root)
	if err != nil {
		return nil, err
	}
	if liked {
		likes[id] = true
	} else {
		delete(likes, id)
	}
	if err := os.MkdirAll(root, 0750); err != nil {
		return nil, err
	}
	data, err := json.Marshal(likes)
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(root, ".catalog-likes-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return nil, err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return nil, err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(file.Name(), filepath.Join(root, catalogLikesFile)); err != nil {
		return nil, err
	}
	return likes, nil
}
