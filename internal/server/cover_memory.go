package server

import (
	"errors"
	"math/rand"
	"net/http"
	"os"

	"mupibox/internal/library"
)

// coverMemoryCard contains only an opaque library ID and its already-local
// artwork URL. Paths and track metadata never leave the backend.
type coverMemoryCard struct {
	ID    string `json:"id"`
	Cover string `json:"cover"`
}

// Local audio covers only; this part never reads NAS mounts or fetches
// remote artwork. Other already-downloaded provider artwork is added below.
func localCoverMemoryCards(lib *library.Library) []coverMemoryCard {
	if lib == nil {
		return nil
	}
	result := make([]coverMemoryCard, 0)
	seen := map[string]bool{}
	for _, folder := range lib.Folders {
		if folder.Source != "" && folder.Source != "local" {
			continue
		}
		if folder.ID == "" || folder.Cover != "/api/cover/"+folder.ID {
			continue
		}
		artwork := folder.CoverPath
		if artwork == "" {
			artwork = folder.EmbeddedCoverPath
		}
		if artwork == "" || seen[artwork] || lib.Validate(artwork) != nil {
			continue
		}
		info, err := os.Stat(artwork)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		seen[artwork] = true
		result = append(result, coverMemoryCard{ID: folder.ID, Cover: folder.Cover})
	}
	return result
}

// cachedCoverMemoryCards lists already-downloaded artwork (Spotify, Audible,
// podcasts, etc.). It never asks a provider to fetch anything. The existing
// /api/artwork route restricts names to the same safe filename pattern.
func cachedCoverMemoryCards(dir string) []coverMemoryCard {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	result := make([]coverMemoryCard, 0, len(entries))
	for _, entry := range entries {
		file := entry.Name()
		if !entry.Type().IsRegular() || !validArtworkFile.MatchString(file) {
			continue
		}
		result = append(result, coverMemoryCard{ID: "cache:" + file, Cover: "/api/artwork/" + file})
	}
	return result
}

func (a *API) registerCoverMemoryRoute(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/games/cover-memory", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("games are local-only"))
			return
		}
		if !a.gameAllowed("cover-memory") {
			problem(w, http.StatusForbidden, errors.New("cover memory game is not allowed"))
			return
		}
		cards := localCoverMemoryCards(a.librarySnapshot())
		if a.ArtworkCache != nil {
			cards = append(cards, cachedCoverMemoryCards(a.ArtworkCache.Dir)...)
		}
		// A bounded random subset avoids decoding thousands of cover images
		// on a Raspberry Pi and gives every restart a different choice.
		rand.Shuffle(len(cards), func(i, j int) { cards[i], cards[j] = cards[j], cards[i] })
		if len(cards) > 24 {
			cards = cards[:24]
		}
		if cards == nil {
			cards = []coverMemoryCard{}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"covers": cards, "available": len(cards)})
	})
}
