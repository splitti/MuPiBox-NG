package server

// Audiobookshelf books on the start page and for cards. What a child sees is
// still decided by the app: without an active one there are no tiles.

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"mupibox/internal/store"
)

func (a *API) audiobookshelfItemsForRow(row HomeRowConfig) []HomeItem {
	if !a.audiobookshelfCatalogReady() {
		return []HomeItem{}
	}
	cfg, err := a.Store.LoadAudiobookshelf()
	if err != nil {
		return []HomeItem{}
	}
	books, err := a.Store.ListAudiobookshelfContent(row.ID)
	if err != nil {
		log.Printf("audiobookshelf: list row %s: %v", row.ID, err)
		return []HomeItem{}
	}
	items := make([]HomeItem, 0, len(books))
	for _, book := range books {
		if !slices.Contains(cfg.Libraries, book.LibraryID) {
			continue // parents withdrew the library, the tile comes back with it
		}
		cover := "/api/audiobookshelf/cover/" + book.BookID
		items = append(items, HomeItem{
			ID: book.ID, Kind: audiobookshelfTargetType, Title: book.Title, Subtitle: book.Author,
			Cover: cover, Provider: absProvider, CreatedAt: book.CreatedAt,
			Capabilities:   CapabilitiesForKind(audiobookshelfTargetType),
			PlaybackTarget: &PlaybackTarget{Provider: absProvider, Type: audiobookshelfTargetType, ID: book.BookID, Name: book.Title, Cover: cover},
		})
	}
	return items
}

// audiobookTitle finds a title without asking the server.
func (a *API) audiobookTitle(id string) string {
	if a.Store == nil {
		return ""
	}
	if books, err := a.Store.ListAudiobookshelfContent(""); err == nil {
		for _, book := range books {
			if book.BookID == id {
				return book.Title
			}
		}
	}
	a.abs.mu.Lock()
	title := a.abs.details[id].book.Title
	a.abs.mu.Unlock()
	if title != "" {
		return title
	}
	positions, _ := a.Store.AudiobookPositions(a.absProfile())
	return positions[id].Title
}

func (a *API) registerAudiobookshelfContent(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/audiobookshelf/search", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if !a.integrationActive(absProvider) {
			absProblem(w, errIntegrationInactive)
			return
		}
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		if query == "" || len([]rune(query)) > 120 {
			problem(w, http.StatusBadRequest, errors.New("search text must be 1..120 characters"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		items, err := a.searchAudiobookshelfCatalogue(ctx, query)
		if err != nil {
			absProblem(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})
	mux.HandleFunc("GET /api/admin/audiobookshelf/content", func(w http.ResponseWriter, r *http.Request) {
		row := strings.TrimSpace(r.URL.Query().Get("row_id"))
		if row == "" {
			problem(w, http.StatusBadRequest, errors.New("row_id is required"))
			return
		}
		items, err := a.Store.ListAudiobookshelfContent(row)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})
	mux.HandleFunc("POST /api/admin/audiobookshelf/content", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if !a.integrationActive(absProvider) {
			absProblem(w, errIntegrationInactive)
			return
		}
		var in struct {
			RowID  string `json:"row_id"`
			BookID string `json:"book_id"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		// Title and library come from the server, not from the request: the
		// library decides later whether a child may see the book.
		book, _, err := a.absBook(ctx, strings.TrimSpace(in.BookID))
		if err != nil {
			a.absDropAfter(err)
			absProblem(w, err)
			return
		}
		item, err := a.Store.InsertAudiobookshelfContent(store.AudiobookshelfContentItem{
			RowID: strings.TrimSpace(in.RowID), BookID: book.ID, LibraryID: book.LibraryID, Title: book.Title, Author: book.Author})
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, store.ErrAudiobookshelfContentExists) {
				code = http.StatusConflict
			}
			problem(w, code, err)
			return
		}
		jsonResponse(w, http.StatusOK, item)
	})
	mux.HandleFunc("DELETE /api/admin/audiobookshelf/content/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		err := a.Store.DeleteAudiobookshelfContent(r.PathValue("id"))
		if errors.Is(err, sql.ErrNoRows) {
			problem(w, http.StatusNotFound, errors.New("content item not found"))
			return
		}
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"deleted": r.PathValue("id")})
	})
}
