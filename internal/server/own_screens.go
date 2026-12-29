package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Own pictures for three screens of the box. The display falls back to the
// built-in ones; the update display reads its file directly, because the
// backend is away during an update.
var ownScreenSlots = []string{"update", "goodbye", "battery"}

// ownScreenPath is empty for an unknown screen or without a state directory.
func (a *API) ownScreenPath(slot string) string {
	if strings.TrimSpace(a.SplashStateDir) == "" {
		return ""
	}
	for _, known := range ownScreenSlots {
		if slot == known {
			return filepath.Join(a.SplashStateDir, "own-"+known+".jpg")
		}
	}
	return ""
}

// ownScreens maps each screen that has a picture to its revision.
func (a *API) ownScreens() map[string]int64 {
	out := map[string]int64{}
	for _, slot := range ownScreenSlots {
		if info, err := os.Stat(a.ownScreenPath(slot)); err == nil && info.Mode().IsRegular() {
			out[slot] = info.ModTime().UnixMilli()
		}
	}
	return out
}

func (a *API) registerOwnScreenRoutes(mux *http.ServeMux) {
	// The display has no login; the pictures are what it shows anyway.
	mux.HandleFunc("GET /api/own-screens/{slot}", func(w http.ResponseWriter, r *http.Request) {
		path := a.ownScreenPath(r.PathValue("slot"))
		if _, err := os.Stat(path); path == "" || err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("GET /api/admin/own-screens", func(w http.ResponseWriter, _ *http.Request) {
		jsonResponse(w, http.StatusOK, a.ownScreens())
	})
	mux.HandleFunc("POST /api/admin/own-screens/{slot}", func(w http.ResponseWriter, r *http.Request) {
		path := a.ownScreenPath(r.PathValue("slot"))
		if path == "" {
			problem(w, http.StatusNotFound, errors.New("unknown screen"))
			return
		}
		raw, err := readSplashDesignerUpload(w, r, "image")
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := os.MkdirAll(a.SplashStateDir, 0750); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		// Same checks as the boot picture background: JPEG or PNG, re-encoded.
		if err := writeSplashDesignerJPEG(raw, path); err != nil {
			if !imageUploadProblem(w, err) {
				problem(w, http.StatusInternalServerError, err)
			}
			return
		}
		jsonResponse(w, http.StatusOK, a.ownScreens())
	})
	mux.HandleFunc("DELETE /api/admin/own-screens/{slot}", func(w http.ResponseWriter, r *http.Request) {
		path := a.ownScreenPath(r.PathValue("slot"))
		if path == "" {
			problem(w, http.StatusNotFound, errors.New("unknown screen"))
			return
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, a.ownScreens())
	})
}
