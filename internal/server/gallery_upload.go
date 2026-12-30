package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mupibox/internal/store"
)

// Photos sent from a phone or computer into the photo folder of the box
// (galleryLocalDir). The browser turns and shrinks each picture and sends a
// JPEG, so the box needs no converter for phone formats, has no work with
// them, and never gets the place where a photo was taken. An album is one
// folder; it goes away with its last photo.

const (
	galleryUploadLimit = 12 << 20
	galleryUploadPixel = 4096
)

type galleryUploadAlbum struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func galleryUploadName(value string) error {
	if !gallerySafeName(value) || localUploadSegment(value) != nil {
		return errors.New("this name cannot be used")
	}
	return nil
}

// openGalleryAlbum opens an album folder and never follows a link.
func (a *API) openGalleryAlbum(album string, create bool) (*os.Root, error) {
	if err := galleryUploadName(album); err != nil {
		return nil, err
	}
	dir := a.galleryLocalDir()
	if create {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if create {
		if err := root.Mkdir(album, 0o755); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	info, err := root.Lstat(album)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("the album is not a folder")
	}
	return root.OpenRoot(album)
}

func (a *API) galleryUploadAlbums() []galleryUploadAlbum {
	albums := []galleryUploadAlbum{}
	entries, err := os.ReadDir(a.galleryLocalDir())
	if err != nil {
		return albums
	}
	for _, entry := range entries {
		if !entry.IsDir() || galleryUploadName(entry.Name()) != nil {
			continue
		}
		names, err := galleryImageNames(filepath.Join(a.galleryLocalDir(), entry.Name()), false)
		if err == nil {
			albums = append(albums, galleryUploadAlbum{Name: entry.Name(), Count: len(names)})
		}
	}
	return albums
}

// galleryUploadSelection keeps an own choice of photo folders in step: a new
// album is added to it, a removed one taken out. Without an own choice every
// folder under "Fotos" is an album anyway.
func (a *API) galleryUploadSelection(album string, present bool) error {
	selection, err := a.Store.LoadGalleryLocalFolders()
	if err != nil || !selection.Configured {
		return err
	}
	relative, err := filepath.Rel(a.galleryLocalMusicRoot(), filepath.Join(a.galleryLocalDir(), album))
	if err != nil || !filepath.IsLocal(relative) {
		return nil // the photo folder is outside the media share
	}
	relative = filepath.ToSlash(relative)
	paths := slices.DeleteFunc(slices.Clone(selection.Paths), func(path string) bool { return path == relative })
	if present {
		if a.galleryIncludeSubdirs() {
			for _, path := range selection.Paths {
				if path == "" || strings.HasPrefix(relative, path+"/") {
					return nil // shown as part of that album
				}
			}
		}
		paths = append(paths, relative)
	}
	if len(paths) == len(selection.Paths) || store.ValidateGalleryLocalFolders(paths) != nil {
		return nil
	}
	_, err = a.Store.SaveGalleryLocalFolders(paths)
	return err
}

// saveGalleryUpload stores the picture under its name, or with a number when
// the name is taken; the same picture again is not stored twice.
func saveGalleryUpload(dir *os.Root, name string, picture []byte) (string, bool, error) {
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return "", false, err
	}
	temporary := ".upload-" + hex.EncodeToString(token)
	file, err := dir.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", false, err
	}
	defer dir.Remove(temporary)
	_, err = file.Write(picture)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", false, err
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	for number := 1; number <= 999; number++ {
		candidate := base + ".jpg"
		if number > 1 {
			candidate = fmt.Sprintf("%s (%d).jpg", base, number)
		}
		err := publishLocalUpload(dir, temporary, candidate)
		if err == nil {
			return candidate, true, nil
		}
		if !os.IsExist(err) {
			return "", false, err
		}
		if info, statErr := dir.Lstat(candidate); statErr == nil && info.Mode().IsRegular() && info.Size() == int64(len(picture)) {
			if present, readErr := dir.ReadFile(candidate); readErr == nil && bytes.Equal(present, picture) {
				return candidate, false, nil
			}
		}
	}
	return "", false, errors.New("too many photos with this name")
}

func (a *API) registerGalleryUploadRoutes(mux *http.ServeMux) {
	failed := func(w http.ResponseWriter, err error) {
		switch {
		case os.IsNotExist(err):
			problem(w, http.StatusNotFound, errors.New("album or photo not found"))
		case errors.Is(err, errInsufficientStorage):
			problem(w, http.StatusInsufficientStorage, err)
		default:
			problem(w, http.StatusBadRequest, err)
		}
	}
	mux.HandleFunc("GET /api/admin/gallery/photos", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		enabled, _ := a.gallerySettings()
		jsonResponse(w, http.StatusOK, map[string]any{"enabled": enabled, "albums": a.galleryUploadAlbums()})
	})
	mux.HandleFunc("GET /api/admin/gallery/photos/{album}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		dir, err := a.openGalleryAlbum(r.PathValue("album"), false)
		if err != nil {
			failed(w, err)
			return
		}
		dir.Close()
		names, err := galleryImageNames(filepath.Join(a.galleryLocalDir(), r.PathValue("album")), false)
		if err != nil {
			failed(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"photos": names})
	})
	mux.HandleFunc("GET /api/admin/gallery/photos/{album}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		name := r.PathValue("name")
		dir, err := a.openGalleryAlbum(r.PathValue("album"), false)
		if err != nil {
			failed(w, err)
			return
		}
		defer dir.Close()
		info, err := dir.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || galleryUploadName(name) != nil || !gallerySupported(name) {
			failed(w, os.ErrNotExist)
			return
		}
		file, err := dir.Open(name)
		if err != nil {
			failed(w, err)
			return
		}
		defer file.Close()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=300")
		http.ServeContent(w, r, name, info.ModTime(), file)
	})
	mux.HandleFunc("PUT /api/admin/gallery/photos/{album}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		album, name := r.PathValue("album"), r.PathValue("name")
		if err := galleryUploadName(name); err != nil {
			failed(w, err)
			return
		}
		picture, err := io.ReadAll(http.MaxBytesReader(w, r.Body, galleryUploadLimit))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				problem(w, http.StatusRequestEntityTooLarge, errors.New("the photo is too large"))
				return
			}
			failed(w, err)
			return
		}
		size, err := jpeg.DecodeConfig(bytes.NewReader(picture))
		if err != nil || size.Width < 1 || size.Height < 1 || size.Width > galleryUploadPixel || size.Height > galleryUploadPixel {
			problem(w, http.StatusUnsupportedMediaType, errors.New("not a JPEG picture of a usable size"))
			return
		}
		if err := ensureFreeSpace(a.galleryLocalMusicRoot(), uint64(len(picture))); err != nil {
			failed(w, err)
			return
		}
		dir, err := a.openGalleryAlbum(album, true)
		if err != nil {
			failed(w, err)
			return
		}
		defer dir.Close()
		saved, added, err := saveGalleryUpload(dir, name, picture)
		if err == nil {
			err = a.galleryUploadSelection(album, true)
		}
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.galleryForgetSources()
		jsonResponse(w, http.StatusCreated, map[string]any{"name": saved, "added": added})
	})
	mux.HandleFunc("DELETE /api/admin/gallery/photos/{album}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		album, name := r.PathValue("album"), r.PathValue("name")
		dir, err := a.openGalleryAlbum(album, false)
		if err != nil {
			failed(w, err)
			return
		}
		defer dir.Close()
		info, err := dir.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || galleryUploadName(name) != nil || !gallerySupported(name) {
			failed(w, os.ErrNotExist)
			return
		}
		if err := dir.Remove(name); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		// Only an empty folder can be removed; anything else stays.
		if root, err := os.OpenRoot(a.galleryLocalDir()); err == nil {
			if root.Remove(album) == nil {
				err = a.galleryUploadSelection(album, false)
			}
			root.Close()
			if err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
		}
		a.galleryForgetSources()
		w.WriteHeader(http.StatusNoContent)
	})
}
