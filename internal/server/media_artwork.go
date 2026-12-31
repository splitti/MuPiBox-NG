package server

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

const maxUserMediaArtworkUploadSize = 5 << 20

// user-media artwork deliberately lives under its own cache key namespace.
// Provider/automatic covers therefore remain untouched and become visible again
// immediately when the user removes the override.
func userMediaArtworkKey(kind, id string) string {
	return "user-media:" + strings.TrimSpace(kind) + ":" + strings.TrimSpace(id)
}

func (a *API) userMediaArtworkURL(kind, id string) string {
	if a == nil || a.ArtworkCache == nil || strings.TrimSpace(id) == "" {
		return ""
	}
	path := a.ArtworkCache.CachedPath(userMediaArtworkKey(kind, id))
	if path == "" {
		return ""
	}
	served := "/api/artwork/" + filepath.Base(path)
	if info, err := os.Stat(path); err == nil {
		served += "?v=" + fmt.Sprintf("%d", info.ModTime().UnixNano())
	}
	return served
}

func normalizeLocalArtworkPath(relative string) (string, error) {
	clean, err := safeLocalRelative(relative)
	if err != nil {
		return "", err
	}
	if clean == "" {
		return ".", nil
	}
	return clean, nil
}

func (a *API) localFolderArtwork(folder library.Folder) string {
	pathID, _ := normalizeLocalArtworkPath(folder.Relative)
	if custom := a.userMediaArtworkURL("local-directory", pathID); custom != "" {
		return custom
	}
	if custom := a.userMediaArtworkURL("local-folder", folder.ID); custom != "" {
		return custom
	}
	if strings.TrimSpace(folder.Cover) != "" {
		return folder.Cover
	}
	return library.DefaultCover
}

func (a *API) automaticLocalDirectoryCover(relative string) string {
	clean, err := safeLocalRelative(relative)
	if err != nil {
		return library.DefaultCover
	}
	dir, err := a.localDirectoryPath(clean)
	if err != nil {
		return library.DefaultCover
	}
	if library.FindDirectoryCover(dir) != "" {
		return "/api/local/directory-cover?path=" + url.QueryEscape(clean)
	}
	// If the grouping folder itself has no image, use the first useful cover
	// from a descendant. A child user's override is a valid useful cover here;
	// only the override for this grouping folder itself is excluded.
	for _, folder := range localDescendantFolders(a.librarySnapshot(), clean) {
		if cover := a.localFolderArtwork(folder); cover != "" && cover != library.DefaultCover {
			return cover
		}
	}
	return library.DefaultCover
}

func (a *API) customLocalDirectoryCover(relative string) string {
	pathID, err := normalizeLocalArtworkPath(relative)
	if err != nil {
		return ""
	}
	return a.userMediaArtworkURL("local-directory", pathID)
}

func (a *API) automaticCollectionCover(row HomeRowConfig) string {
	for _, child := range prepareCollectionChildren(row, a.homeItemsForRow(row)) {
		if cover := strings.TrimSpace(child.Cover); cover != "" {
			return cover
		}
	}
	return ""
}

// communityGroupIDs are the app groups the display builds on its own.
var communityGroupIDs = []string{"community-games", "community-creative", "community-learning", "community-tools", "community-other"}

func (a *API) communityGroupCovers() map[string]string {
	var covers map[string]string
	for _, id := range communityGroupIDs {
		if cover := a.userMediaArtworkURL("category", id); cover != "" {
			if covers == nil {
				covers = map[string]string{}
			}
			covers[id] = cover
		}
	}
	return covers
}

// automaticCategoryCover is the first real cover among a category's contents,
// the picture its card shows without an own one.
func (a *API) automaticCategoryCover(id string) string {
	first := func(items []HomeItem) string {
		for _, item := range items {
			if cover := strings.TrimSpace(item.Cover); cover != "" && cover != library.DefaultCover {
				return cover
			}
		}
		return ""
	}
	if id == "__favorites" {
		items, _, err := a.favoriteItems()
		if err != nil {
			return ""
		}
		return first(items)
	}
	for _, category := range a.currentHomeConfig().Categories {
		if category.ID != id {
			continue
		}
		for _, row := range category.Rows {
			if cover := first(a.homeItemsForRow(row)); cover != "" {
				return cover
			}
		}
	}
	return ""
}

// forgetRemovedCategoryPictures deletes the own pictures of categories that
// are gone: they are often photos of children and nothing shows them anymore.
func (a *API) forgetRemovedCategoryPictures(previous, current store.Navigation) {
	if a.ArtworkCache == nil {
		return
	}
	kept := map[string]bool{}
	for _, category := range current.Categories {
		kept[category.ID] = true
	}
	for _, category := range previous.Categories {
		if kept[category.ID] {
			continue
		}
		if err := a.ArtworkCache.Delete(userMediaArtworkKey("category", category.ID)); err != nil {
			log.Printf("remove picture of deleted category: %v", err)
		}
	}
}

type userMediaArtworkStatus struct {
	Kind           string `json:"kind"`
	ID             string `json:"id"`
	CustomCover    string `json:"custom_cover,omitempty"`
	FallbackCover  string `json:"fallback_cover,omitempty"`
	EffectiveCover string `json:"effective_cover,omitempty"`
	HasCustom      bool   `json:"has_custom"`
}

func (a *API) validateUserMediaArtworkTarget(kind, id string) (string, error) {
	kind = strings.TrimSpace(kind)
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("artwork target id is required")
	}
	switch kind {
	case "collection":
		// The Admin editor can turn a freshly-created row into a collection
		// before the navigation form itself has been saved. The artwork key is
		// hashed and admin-authenticated, so accepting the row id here lets that
		// upload succeed without making the user perform an artificial save
		// round-trip first. Once navigation is saved, collectionHomeItem picks it
		// up immediately.
		if len(id) > 160 {
			return "", errors.New("collection artwork id is too long")
		}
		return id, nil
	case "category":
		// Same reason as above: the editor may be ahead of the saved list.
		if len(id) > 160 {
			return "", errors.New("category artwork id is too long")
		}
		return id, nil
	case "local-directory":
		pathID, err := normalizeLocalArtworkPath(id)
		if err != nil {
			return "", err
		}
		path := pathID
		if path == "." {
			path = ""
		}
		if _, err := a.localDirectoryPath(path); err != nil {
			return "", fmt.Errorf("local media folder %q not found: %w", id, err)
		}
		return pathID, nil
	case "local-folder":
		lib := a.librarySnapshot()
		if lib == nil {
			return "", errors.New("local library unavailable")
		}
		folder, ok := lib.Folder(id)
		if !ok || folder.Source != "" {
			return "", fmt.Errorf("local media folder %q not found", id)
		}
		return folder.ID, nil
	default:
		return "", fmt.Errorf("unsupported user artwork target %q", kind)
	}
}

func (a *API) userMediaArtworkStatus(kind, id string) (userMediaArtworkStatus, error) {
	normalized, err := a.validateUserMediaArtworkTarget(kind, id)
	if err != nil {
		return userMediaArtworkStatus{}, err
	}
	status := userMediaArtworkStatus{Kind: kind, ID: normalized}
	status.CustomCover = a.userMediaArtworkURL(kind, normalized)
	status.HasCustom = status.CustomCover != ""
	switch kind {
	case "collection":
		if row, ok := a.collectionRow(normalized); ok {
			status.FallbackCover = a.automaticCollectionCover(row)
		}
	case "category":
		status.FallbackCover = a.automaticCategoryCover(normalized)
	case "local-directory":
		path := normalized
		if path == "." {
			path = ""
		}
		status.FallbackCover = a.automaticLocalDirectoryCover(path)
	case "local-folder":
		folder, _ := a.librarySnapshot().Folder(normalized)
		status.FallbackCover = folder.Cover
	}
	status.EffectiveCover = status.CustomCover
	if status.EffectiveCover == "" {
		status.EffectiveCover = status.FallbackCover
	}
	return status, nil
}

func readUserMediaArtworkUpload(w http.ResponseWriter, r *http.Request) ([]byte, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUserMediaArtworkUploadSize+1024*1024)
	if err := r.ParseMultipartForm(maxUserMediaArtworkUploadSize); err != nil {
		return nil, "", errors.New("invalid artwork upload")
	}
	file, _, err := r.FormFile("cover")
	if err != nil {
		return nil, "", errors.New("cover image is missing")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxUserMediaArtworkUploadSize+1))
	if err != nil || len(raw) > maxUserMediaArtworkUploadSize {
		return nil, "", errors.New("cover image is too large")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg" && format != "gif") {
		return nil, "", errors.New("cover image must be PNG, JPEG or GIF")
	}
	if cfg.Width < 32 || cfg.Height < 32 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "", errors.New("cover image dimensions are unsupported")
	}
	contentType := "image/" + format
	if format == "jpeg" {
		contentType = "image/jpeg"
	}
	return raw, contentType, nil
}

func (a *API) registerUserMediaArtworkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/media-artwork", func(w http.ResponseWriter, r *http.Request) {
		status, err := a.userMediaArtworkStatus(strings.TrimSpace(r.URL.Query().Get("kind")), strings.TrimSpace(r.URL.Query().Get("id")))
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("POST /api/admin/media-artwork", func(w http.ResponseWriter, r *http.Request) {
		if a.ArtworkCache == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("artwork cache unavailable"))
			return
		}
		kind := strings.TrimSpace(r.URL.Query().Get("kind"))
		id, err := a.validateUserMediaArtworkTarget(kind, r.URL.Query().Get("id"))
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		raw, contentType, err := readUserMediaArtworkUpload(w, r)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if _, err := a.ArtworkCache.Put(userMediaArtworkKey(kind, id), raw, contentType); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if kind == "local-folder" {
			a.forgetCoverResult(id)
		}
		status, err := a.userMediaArtworkStatus(kind, id)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("DELETE /api/admin/media-artwork", func(w http.ResponseWriter, r *http.Request) {
		if a.ArtworkCache == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("artwork cache unavailable"))
			return
		}
		kind := strings.TrimSpace(r.URL.Query().Get("kind"))
		id, err := a.validateUserMediaArtworkTarget(kind, r.URL.Query().Get("id"))
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		if err := a.ArtworkCache.Delete(userMediaArtworkKey(kind, id)); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		status, err := a.userMediaArtworkStatus(kind, id)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})
}

// chosenFolderCover: a picture chosen or found for exactly this folder, else
// the folder's own. Unlike localFolderArtwork it ignores local directory names,
// which a NAS folder could share.
func (a *API) chosenFolderCover(folder library.Folder) string {
	if custom := a.ChosenCover(folder.ID); custom != "" {
		return custom
	}
	return folder.Cover
}

// ChosenCover is the picture chosen or found for a folder, "" without one.
func (a *API) ChosenCover(folderID string) string {
	return a.userMediaArtworkURL("local-folder", folderID)
}

func (a *API) withChosenCovers(items []ProviderContentItem) []ProviderContentItem {
	for i := range items {
		if t := items[i].PlaybackTarget; t != nil && t.Type == "local-folder" {
			if chosen := a.ChosenCover(t.ID); chosen != "" {
				items[i].Cover, t.Cover = chosen, chosen
			}
		}
	}
	return items
}
