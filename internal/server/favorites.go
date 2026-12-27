package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const maxFavoriteBodyBytes = 16384

// Stable media identity independent of artwork, translated titles and progress.
func favoriteKey(item HomeItem) string {
	normalizeHomeItemTargets(&item)
	if t := item.PlaybackTarget; t != nil && t.Provider != "" && t.Type != "" {
		id := strings.TrimSpace(t.URI)
		if id == "" {
			id = strings.TrimSpace(t.ID)
		}
		if id != "" {
			if t.Type == "local-track" {
				if t.TrackID != "" {
					return t.Provider + "|" + t.Type + "|" + id + "#" + t.TrackID
				}
				return fmt.Sprintf("%s|%s|%s#%d", t.Provider, t.Type, id, t.ItemIndex)
			}
			return t.Provider + "|" + t.Type + "|" + id
		}
	}
	if t := item.BrowseTarget; t != nil && t.Provider != "" && t.Type != "" {
		id := strings.TrimSpace(t.URI)
		if id == "" {
			id = strings.TrimSpace(t.ID)
		}
		if id == "" {
			id = strings.TrimSpace(t.Path)
		}
		if id != "" {
			return t.Provider + "|" + t.Type + "|" + id
		}
	}
	if item.Command.FolderID != "" {
		return "local-library|local-folder|" + item.Command.FolderID
	}
	return ""
}

func cleanFavorite(item HomeItem) (HomeItem, error) {
	if item.ResumeTarget != nil {
		return item, errors.New("save favorites from the album, not a Resume checkpoint")
	}
	normalizeHomeItemTargets(&item)
	if item.Title == "" {
		return item, errors.New("favorite requires a media title")
	}
	if len(item.Title) > 300 || len(item.Subtitle) > 400 || len(item.Cover) > 2048 {
		return item, errors.New("favorite metadata too long")
	}
	if item.PlaybackTarget == nil && item.BrowseTarget == nil && item.Command.FolderID == "" {
		return item, errors.New("only albums, tracks and playable media can be favorites")
	}
	if item.PlaybackTarget != nil {
		t := item.PlaybackTarget
		if t.Resume != nil || t.Type == "resume" {
			return item, errors.New("favorite cannot store a resume position")
		}
		if len(t.ID) > 1024 || len(t.URI) > 2048 {
			return item, errors.New("favorite playback path too long")
		}
		if strings.HasPrefix(t.URI, "https://") && strings.ContainsAny(t.URI, "?#") {
			return item, errors.New("temporary stream URLs cannot be favorites")
		}
	}
	if item.BrowseTarget != nil {
		t := item.BrowseTarget
		if len(t.ID) > 1024 || len(t.URI) > 2048 || len(t.Path) > 1024 {
			return item, errors.New("favorite browse path too long")
		}
	}
	item.ResumeTarget = nil
	item.CreatedAt = ""
	// A favorite is a bookmark, not an explicit "play from the beginning"
	// action. Preserve normal provider resume behavior (Audible, podcasts,
	// ARD and supported local media).
	item.Command.Restart = false
	if item.PlaybackTarget != nil {
		item.PlaybackTarget.Restart = false
	}
	item.SpeechSourceType = ""
	item.SpeechSourceRef = ""
	return item, nil
}

func favoriteScope(id string) string {
	sum := sha256.Sum256([]byte("favorites:" + id))
	return hex.EncodeToString(sum[:16])
}
func (a *API) activeFavoriteProfileLocked() (string, error) {
	r := a.loadParentalRuntimeLocked()
	if r.ActiveProfile != "" {
		if _, ok := r.CurrentProfile(); !ok {
			return "", errors.New("active profile unavailable")
		}
	}
	return r.ActiveProfile, nil
}
func (a *API) favoriteItems() ([]HomeItem, []string, error) {
	items, keys, _, err := a.scopedFavoriteItems()
	return items, keys, err
}
func (a *API) scopedFavoriteItems() ([]HomeItem, []string, string, error) {
	if a.Store == nil {
		return []HomeItem{}, []string{}, favoriteScope(""), nil
	}
	a.parentalRuntimeMu.Lock()
	id, err := a.activeFavoriteProfileLocked()
	if err != nil {
		a.parentalRuntimeMu.Unlock()
		return nil, nil, "", err
	}
	entries, err := a.Store.ListProfileFavorites(id)
	a.parentalRuntimeMu.Unlock()
	if err != nil {
		return nil, nil, "", err
	}

	albumTap := a.localAlbumTapSettings()
	out := make([]HomeItem, 0, len(entries))
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		var item HomeItem
		if json.Unmarshal([]byte(entry.ItemJSON), &item) != nil {
			continue
		}
		if favoriteKey(item) != entry.Key {
			continue
		}
		normalizeHomeItemTargets(&item)
		if !a.usbFavoriteAvailable(item) {
			continue // stays saved until the stick is back
		}
		if item.Provider == absProvider && !a.audiobookshelfCatalogReady() {
			continue // stays saved until an app uses Audiobookshelf again
		}
		applyLocalAlbumHome(albumTap, &item)
		// Older favorites were stored with Restart=true. Ignore that
		// historical flag so an ordinary favorite tap can resume again.
		item.Command.Restart = false
		if item.PlaybackTarget != nil {
			item.PlaybackTarget.Restart = false
		}
		setHomeItemRequirement(&item)
		if b, ok := tileChoice(item); ok {
			item.TileQuotaID = tileQuotaKey(b.Kind, b.Ref)
		}
		out = append(out, item)
		keys = append(keys, entry.Key)
	}
	return out, keys, favoriteScope(id), nil
}

func (a *API) registerFavoriteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/favorites", func(w http.ResponseWriter, r *http.Request) {
		items, keys, scope, err := a.scopedFavoriteItems()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		items = parentalFilterItems(a.parentalSettings(), items)
		keys = keys[:0]
		for _, item := range items {
			keys = append(keys, favoriteKey(item))
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items, "keys": keys, "scope": scope})
	})
	mux.HandleFunc("POST /api/favorites/toggle", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("favorites require persistent storage"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFavoriteBodyBytes+1024)
		var request struct {
			Item  HomeItem `json:"item"`
			Scope string   `json:"scope,omitempty"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		item, err := cleanFavorite(request.Item)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if parentalProviderBlocked(a.parentalSettings(), item.Provider) {
			problem(w, http.StatusForbidden, errors.New("provider locked"))
			return
		}
		key := favoriteKey(item)
		if key == "" || len(key) > 1024 {
			problem(w, http.StatusBadRequest, errors.New("favorite has no stable media identity"))
			return
		}
		payload, err := json.Marshal(item)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		a.parentalRuntimeMu.Lock()
		id, err := a.activeFavoriteProfileLocked()
		if err != nil || (request.Scope != "" && request.Scope != favoriteScope(id)) || (id != "" && request.Scope == "") {
			a.parentalRuntimeMu.Unlock()
			problem(w, http.StatusConflict, errors.New("favorite profile changed; refresh favorites"))
			return
		}
		saved, err := a.Store.ToggleProfileFavorite(id, key, string(payload))
		scope := favoriteScope(id)
		a.parentalRuntimeMu.Unlock()
		if err != nil {
			problem(w, http.StatusBadRequest, fmt.Errorf("favorite: %w", err))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"key": key, "saved": saved, "scope": scope})
	})
}
