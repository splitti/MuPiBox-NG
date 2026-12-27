package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/library"
)

const haMediaPageSize = 50

type haMediaItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Provider  string `json:"provider"`
	Kind      string `json:"kind"`
	CanPlay   bool   `json:"can_play"`
	CanExpand bool   `json:"can_expand"`
	target    PlaybackTarget
	folder    *library.Folder
}

func haMediaID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])
}

func validHAMediaID(id string) bool {
	if len(id) != 64 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// Enumerate only configured local/NAS roots and directly playable saved
// content. No arbitrary URI, search, filesystem walk or upstream catalog call.
func (a *API) haMediaRoot() ([]haMediaItem, error) {
	if a.Store == nil {
		return nil, errors.New("media settings unavailable")
	}
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return nil, errors.New("media navigation unavailable")
	}
	cfg := homeConfigFromNavigation(nav)
	if len(cfg.Categories) == 0 {
		cfg.Categories = []HomeCategoryConfig{{Rows: []HomeRowConfig{{Provider: "local-library"}}}}
	}
	box, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return nil, errors.New("media policy unavailable")
	}
	settings := box.ParentalControl
	lib := a.librarySnapshot()
	result := []haMediaItem{}
	seen := map[string]bool{}
	add := func(item haMediaItem) {
		if strings.TrimSpace(item.Title) == "" || len([]rune(item.Title)) > 1024 || seen[item.ID] {
			return
		}
		seen[item.ID] = true
		result = append(result, item)
	}
	addFolder := func(f library.Folder, provider string) {
		if len(f.Tracks) == 0 || f.ID == "" {
			return
		}
		kind := "local-folder"
		if f.Kind == "playlist" {
			kind = "local-playlist"
		}
		target := PlaybackTarget{Provider: provider, Type: kind, ID: f.ID, Name: f.Name}
		if parentalProviderBlocked(settings, parentalProviderForTarget(target)) {
			return
		}
		add(haMediaItem{ID: haMediaID("folder", f.ID), Title: f.Name, Provider: provider, Kind: "album", CanPlay: true, CanExpand: true, target: target, folder: &f})
	}
	for _, category := range cfg.Categories {
		for _, row := range category.Rows {
			if parentalProviderBlocked(settings, row.Provider) {
				continue
			}
			switch row.Provider {
			case "local-library":
				if lib == nil {
					continue
				}
				prefix := ""
				if row.SourceType == "path" {
					var err error
					prefix, err = safeLocalRelative(row.SourceRef)
					if err != nil || prefix == "" {
						continue
					}
				}
				for _, f := range lib.Folders {
					if f.Source != "" || (f.Kind != "" && f.Kind != "playlist") {
						continue
					}
					rel := normalizeLocalFolderRelative(f.Relative)
					if prefix != "" && rel != prefix && !strings.HasPrefix(rel, prefix+"/") {
						continue
					}
					addFolder(f, "local-library")
				}
			case "nas-library":
				for _, f := range a.nasSourceFolders(row.SourceRef) {
					addFolder(f, "nas-library")
				}
			case "spotify", "tidal", "music-assistant", "jellyfin", "audible", "radio", "podcast", "ard-sounds", absProvider:
				for _, item := range a.homeItemsForRow(row) {
					// TIDAL albums/playlists are browse-first on the touchscreen,
					// but the native player can also play the saved whole album.
					if item.Provider == "tidal" && item.PlaybackTarget == nil && item.BrowseTarget != nil && tidalExperimentalBuildAllowed() {
						b := item.BrowseTarget
						if b.Type == "album" || b.Type == "playlist" {
							item.PlaybackTarget = &PlaybackTarget{Provider: "tidal", Type: b.Type, ID: b.ID, Name: item.Title, Cover: item.Cover}
							item.Capabilities.CanPlay = true
						}
					}
					if item.PlaybackTarget == nil || !item.Capabilities.CanPlay || parentalProviderBlocked(settings, item.Provider) {
						continue
					}
					target := *item.PlaybackTarget
					if parentalProviderBlocked(settings, parentalProviderForTarget(target)) {
						continue
					}
					key := favoriteKey(item)
					if key == "" {
						continue
					}
					kind := "track"
					if strings.Contains(target.Type, "album") || strings.Contains(target.Type, "playlist") || strings.Contains(target.Type, "book") {
						kind = "album"
					}
					add(haMediaItem{ID: haMediaID("saved", key), Title: item.Title, Provider: item.Provider, Kind: kind, CanPlay: true, target: target})
				}
			}
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Provider != result[j].Provider {
			return result[i].Provider < result[j].Provider
		}
		if result[i].Title != result[j].Title {
			return library.NaturalLess(result[i].Title, result[j].Title)
		}
		return result[i].ID < result[j].ID
	})
	return result, nil
}

func haMediaChildren(root []haMediaItem, parent string) ([]haMediaItem, bool) {
	if parent == "root" {
		return root, true
	}
	for _, item := range root {
		if item.ID != parent || item.folder == nil {
			continue
		}
		children := make([]haMediaItem, 0, len(item.folder.Tracks))
		seen := map[string]bool{}
		for _, track := range item.folder.Tracks {
			if track.ID == "" || strings.TrimSpace(track.Title) == "" || len([]rune(track.Title)) > 1024 {
				continue
			}
			id := haMediaID("track", item.folder.ID, track.ID)
			if seen[id] {
				continue
			}
			seen[id] = true
			target := PlaybackTarget{Provider: item.Provider, Type: "local-track", ID: item.folder.ID, TrackID: track.ID, Name: track.Title}
			children = append(children, haMediaItem{ID: id, Title: track.Title, Provider: item.Provider, Kind: "track", CanPlay: true, target: target})
		}
		return children, true
	}
	return nil, false
}

// A sanitized, per-server cache coalesces concurrent HA diagnostics requests.
// Never publish upstream errors, connection URLs, login codes or credentials.
type haProviderCache struct {
	mu   sync.Mutex
	at   time.Time
	data map[string]providerStatus
}

func (a *API) haProviderStatuses(ctx context.Context) map[string]providerStatus {
	c := &a.haProviders
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data != nil && time.Since(c.at) < 30*time.Second {
		return c.data
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	states := a.providerStatuses(probe)
	if tidal, ok := a.haTidalStatus(probe); ok {
		states["tidal"] = tidal
	}
	for k, v := range states {
		if v.Error != "" {
			v.State = "unavailable"
		}
		v.Error = ""
		v.Backend = ""
		states[k] = v
	}
	c.data = states
	c.at = time.Now()
	return states
}

func (a *API) registerHAMediaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ha/v1/media/browse", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		parent := r.URL.Query().Get("parent")
		if parent == "" {
			parent = "root"
		}
		offset := 0
		var err error
		if raw := r.URL.Query().Get("offset"); raw != "" {
			offset, err = strconv.Atoi(raw)
		}
		if err != nil || offset < 0 || offset > 1000000 || (parent != "root" && !validHAMediaID(parent)) {
			haV1Error(w, 400, "invalid_value", "Invalid media page")
			return
		}
		root, err := a.haMediaRoot()
		if err != nil {
			haV1Error(w, 503, "temporarily_unavailable", "Media unavailable")
			return
		}
		items, ok := haMediaChildren(root, parent)
		if !ok {
			haV1Error(w, 404, "not_found", "Media folder unavailable")
			return
		}
		if offset > len(items) {
			offset = len(items)
		}
		end := min(offset+haMediaPageSize, len(items))
		var next any
		if end < len(items) {
			next = end
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"items": items[offset:end], "next_offset": next})
	})
	mux.HandleFunc("POST /api/ha/v1/media/play", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "control") {
			return
		}
		var req struct {
			ID     string `json:"id"`
			Parent string `json:"parent"`
		}
		if !haV1Parse(w, r, &req) {
			return
		}
		if !validHAMediaID(req.ID) || (req.Parent != "root" && !validHAMediaID(req.Parent)) {
			haV1Error(w, 400, "invalid_value", "Invalid media identity")
			return
		}
		root, err := a.haMediaRoot()
		if err != nil {
			haV1Error(w, 503, "temporarily_unavailable", "Media unavailable")
			return
		}
		items, _ := haMediaChildren(root, req.Parent)
		for _, item := range items {
			if item.ID == req.ID && item.CanPlay {
				if err := a.ExecutePlaybackTarget(r.Context(), item.target); err != nil {
					haV1Error(w, 409, "playback_failed", "Media cannot be played")
					return
				}
				jsonResponse(w, 200, map[string]any{"success": true})
				return
			}
		}
		haV1Error(w, 404, "not_found", "Media unavailable")
	})
	mux.HandleFunc("GET /api/ha/v1/providers/status", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "temporarily_unavailable", "Provider status unavailable")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, a.haProviderStatuses(r.Context()))
	})
}
