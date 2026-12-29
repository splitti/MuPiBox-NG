package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/retroskin"
)

// retroSkinDir holds the skin of the retro player, next to the themes.
func retroSkinDir() string {
	if dir := strings.TrimSpace(os.Getenv("MUPIBOX_RETRO_SKIN_DIR")); dir != "" {
		return dir
	}
	return filepath.Join(filepath.Dir(defaultCommunityThemesDir), "retro-skin")
}

func (a *API) registerRetroSkinRoutes(mux *http.ServeMux) {
	answer := func(w http.ResponseWriter) {
		meta, ok := retroskin.Load(retroSkinDir())
		if !ok {
			jsonResponse(w, 200, map[string]any{"installed": false})
			return
		}
		jsonResponse(w, 200, map[string]any{"installed": true, "name": meta.Name, "version": meta.Version,
			"files": meta.Files, "playlist": meta.Playlist})
	}
	mux.HandleFunc("GET /api/retro-skin", func(w http.ResponseWriter, _ *http.Request) { answer(w) })
	mux.HandleFunc("GET /api/retro-skin/files/{name}", func(w http.ResponseWriter, r *http.Request) {
		meta, ok := retroskin.Load(retroSkinDir())
		name := r.PathValue("name")
		// Only names the installed skin lists; the request never builds a path.
		if !ok || !meta.Has(name) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/bmp")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, filepath.Join(retroSkinDir(), name))
	})
	mux.HandleFunc("POST /api/admin/retro-skin", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, retroskin.MaxUpload+(1<<20))
		file, header, err := r.FormFile("skin")
		if err != nil {
			problem(w, 400, errors.New("choose a .wsz file of at most 8 MB"))
			return
		}
		defer file.Close()
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		blob, err := io.ReadAll(io.LimitReader(file, retroskin.MaxUpload+1))
		if err != nil {
			problem(w, 400, err)
			return
		}
		if _, err := retroskin.Install(retroSkinDir(), header.Filename, blob); err != nil {
			problem(w, 400, err)
			return
		}
		answer(w)
	})
	mux.HandleFunc("DELETE /api/admin/retro-skin", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if err := retroskin.Remove(retroSkinDir()); err != nil {
			problem(w, 500, err)
			return
		}
		answer(w)
	})
}
