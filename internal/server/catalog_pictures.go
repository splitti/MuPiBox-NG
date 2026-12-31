package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/themepacks"
)

// Pictures of the store: the box loads them, as it loads the catalog, and
// keeps them. The browser of the parents only talks to the box, so a blocked
// or slow GitHub on the phone or computer leaves no empty cards.
const (
	catalogPictureFresh   = 24 * time.Hour
	catalogPictureMissing = 10 * time.Minute
	catalogPictureTimeout = 15 * time.Second
	catalogPictureUnused  = 30 * 24 * time.Hour
)

type catalogPictures struct {
	dir   string // empty: nothing is kept
	slots chan struct{}

	mu      sync.Mutex
	missing map[string]time.Time
}

func (a *API) newCatalogPictures() *catalogPictures {
	p := &catalogPictures{slots: make(chan struct{}, 4), missing: map[string]time.Time{}}
	if a.NASIndexDir != "" {
		p.dir = filepath.Join(a.NASIndexDir, "catalog-pictures")
	}
	return p
}

func (p *catalogPictures) kept(name string, maxAge time.Duration) []byte {
	if p.dir == "" {
		return nil
	}
	path := filepath.Join(p.dir, name)
	info, err := os.Stat(path)
	if err != nil || maxAge > 0 && time.Since(info.ModTime()) > maxAge {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || !catalogPictureType(data) {
		return nil
	}
	return data
}

// A copy that cannot be written only means that it is loaded again next time.
func (p *catalogPictures) keep(name string, data []byte) {
	if p.dir == "" || os.MkdirAll(p.dir, 0o750) != nil {
		return
	}
	// Pictures of removed apps or earlier versions do not stay forever.
	entries, _ := os.ReadDir(p.dir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > catalogPictureUnused {
			_ = os.Remove(filepath.Join(p.dir, entry.Name()))
		}
	}
	file, err := os.CreateTemp(p.dir, ".new-*")
	if err != nil {
		return
	}
	_, err = file.Write(data)
	if errors.Join(err, file.Close()) != nil || os.Rename(file.Name(), filepath.Join(p.dir, name)) != nil {
		_ = os.Remove(file.Name())
	}
}

func (p *catalogPictures) isMissing(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Since(p.missing[name]) < catalogPictureMissing
}

func (p *catalogPictures) setMissing(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.missing) > 500 {
		clear(p.missing)
	}
	p.missing[name] = time.Now()
}

func catalogPictureType(data []byte) bool {
	switch http.DetectContentType(data) {
	case "image/webp", "image/jpeg", "image/png":
		return true
	}
	return false
}

var errCatalogPicture = errors.New("picture not available")

// load returns the kept copy or asks for a new one, a few at a time.
func (p *catalogPictures) load(ctx context.Context, name string, fetch func(context.Context) ([]byte, error)) ([]byte, error) {
	sum := sha256.Sum256([]byte(name)) // no text of an address becomes a file name
	name = hex.EncodeToString(sum[:])
	if data := p.kept(name, catalogPictureFresh); data != nil {
		return data, nil
	}
	if p.isMissing(name) {
		return nil, os.ErrNotExist
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if data := p.kept(name, catalogPictureFresh); data != nil {
		return data, nil
	}
	ctx, cancel := context.WithTimeout(ctx, catalogPictureTimeout)
	defer cancel()
	data, err := fetch(ctx)
	switch {
	case errors.Is(err, themepacks.ErrNotFound), errors.Is(err, pluginapps.ErrNoIcon):
		p.setMissing(name)
		return nil, os.ErrNotExist
	case err == nil && catalogPictureType(data):
		p.keep(name, data)
		return data, nil
	}
	if old := p.kept(name, 0); old != nil {
		return old, nil
	}
	return nil, errCatalogPicture
}

func (p *catalogPictures) serve(w http.ResponseWriter, r *http.Request, name string, fetch func(context.Context) ([]byte, error)) {
	data, err := p.load(r.Context(), name, fetch)
	if errors.Is(err, os.ErrNotExist) {
		problem(w, http.StatusNotFound, errCatalogPicture)
		return
	}
	if err != nil {
		problem(w, http.StatusBadGateway, errCatalogPicture)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (a *API) registerThemePictureRoute(mux *http.ServeMux, catalog *themepacks.CatalogService) {
	pictures := a.newCatalogPictures()
	mux.HandleFunc("GET /api/admin/themes/catalog/{id}/pictures/{view}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		id, view := r.PathValue("id"), r.PathValue("view")
		if !themepacks.ValidPicture(id, view) {
			problem(w, http.StatusNotFound, errCatalogPicture)
			return
		}
		pictures.serve(w, r, "theme-"+id+"-"+view, func(ctx context.Context) ([]byte, error) {
			return catalog.Picture(ctx, id, view)
		})
	})
}

func (a *API) registerPluginIconRoute(mux *http.ServeMux, service *pluginapps.CatalogService) {
	pictures := a.newCatalogPictures()
	mux.HandleFunc("GET /api/admin/community-plugin-catalog/{id}/icon", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		id := r.PathValue("id")
		if !pluginapps.CheckID(id) {
			problem(w, http.StatusNotFound, errCatalogPicture)
			return
		}
		pictures.serve(w, r, "app-"+id, func(ctx context.Context) ([]byte, error) {
			catalog, err := service.Cached(ctx, pluginCatalogMaxAge)
			if err != nil {
				return nil, err
			}
			entry, ok := catalog.Find(id)
			if !ok {
				return nil, pluginapps.ErrNoIcon
			}
			return service.Icon(ctx, entry)
		})
	})
	mux.HandleFunc("GET /api/admin/community-plugin-catalog/{id}/pictures/{number}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		id := r.PathValue("id")
		number, err := strconv.Atoi(r.PathValue("number"))
		if err != nil || number < 1 || number > pluginapps.MaxPreviews || !pluginapps.CheckID(id) {
			problem(w, http.StatusNotFound, errCatalogPicture)
			return
		}
		catalog, err := service.Cached(r.Context(), pluginCatalogMaxAge)
		if err != nil {
			problem(w, http.StatusBadGateway, errCatalogPicture)
			return
		}
		entry, ok := catalog.Find(id)
		if !ok || number > len(entry.Previews) {
			problem(w, http.StatusNotFound, errCatalogPicture)
			return
		}
		// A replaced picture has another checksum and so another name.
		pictures.serve(w, r, "preview-"+id+"-"+entry.Previews[number-1], func(ctx context.Context) ([]byte, error) {
			return service.Preview(ctx, entry, number)
		})
	})
}
