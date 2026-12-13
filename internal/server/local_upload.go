package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

const localUploadLimit int64 = 256 << 20 // 256 MiB per audio file.

var localUploadAudioExtensions = map[string]bool{
	".mp3": true, ".flac": true, ".ogg": true, ".opus": true,
	".wav": true, ".m4a": true, ".m4b": true, ".aac": true,
}

// Path segments deliberately cannot include relative traversal, hidden
// directories or platform-specific separators.
func localUploadSegment(part string) error {
	if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") ||
		len([]byte(part)) > 180 || strings.ContainsAny(part, "/\\\x00") {
		return errors.New("invalid local media name")
	}
	for _, c := range part {
		if c < 32 || c == 127 {
			return errors.New("invalid local media name")
		}
	}
	return nil
}

func localUploadRelative(value string) (string, error) {
	if value == "" {
		return ".", nil
	}
	if len(value) > 1024 || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") {
		return "", errors.New("invalid media path")
	}
	for _, part := range strings.Split(value, "/") {
		if err := localUploadSegment(part); err != nil {
			return "", err
		}
	}
	return value, nil
}

func (a *API) openLocalUploadDirectory(relative string) (*os.Root, error) {
	lib := a.librarySnapshot()
	if lib == nil || lib.Root == "" {
		return nil, errors.New("local media library unavailable")
	}
	clean, err := localUploadRelative(relative)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(lib.Root)
	if err != nil {
		return nil, err
	}
	if clean == "." {
		return root, nil
	}
	// Walk one segment at a time, rejecting symlinks even when they happen
	// to point inside the music root. os.Root confines race-time traversal.
	for _, segment := range strings.Split(clean, "/") {
		info, err := root.Lstat(segment)
		if err != nil {
			root.Close()
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			root.Close()
			return nil, errors.New("media path is not a regular directory")
		}
		next, err := root.OpenRoot(segment)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = next
	}
	return root, nil
}

// Linux directory-fd operations keep the publication inside the opened
// media directory. linkat fails with EEXIST instead of replacing files.
func publishLocalUpload(dir *os.Root, source, destination string) error {
	handle, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer handle.Close()
	return unix.Linkat(int(handle.Fd()), source, int(handle.Fd()), destination, 0)
}

func (a *API) registerLocalUploadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/library/upload/folders", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		relative := r.URL.Query().Get("path")
		dir, err := a.openLocalUploadDirectory(relative)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		defer dir.Close()
		entries, err := dir.Open(".")
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		defer entries.Close()
		items, err := entries.ReadDir(-1)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		folders := make([]string, 0)
		for _, entry := range items {
			if localUploadSegment(entry.Name()) != nil || !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			folders = append(folders, entry.Name())
		}
		jsonResponse(w, http.StatusOK, map[string]any{"path": relative, "folders": folders})
	})
	mux.HandleFunc("POST /api/admin/library/upload/folders", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var request struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := localUploadSegment(request.Name); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		dir, err := a.openLocalUploadDirectory(request.Path)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		defer dir.Close()
		if err := dir.Mkdir(request.Name, 0755); err != nil {
			if os.IsExist(err) {
				problem(w, http.StatusConflict, errors.New("folder already exists"))
				return
			}
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusCreated, map[string]string{"path": path.Join(request.Path, request.Name)})
	})
	mux.HandleFunc("PUT /api/admin/library/upload/file", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		filename := r.URL.Query().Get("name")
		if err := localUploadSegment(filename); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if !localUploadAudioExtensions[strings.ToLower(path.Ext(filename))] {
			problem(w, http.StatusUnsupportedMediaType, errors.New("unsupported audio file extension"))
			return
		}
		if r.ContentLength > localUploadLimit {
			problem(w, http.StatusRequestEntityTooLarge, errors.New("audio file exceeds 256 MiB"))
			return
		}
		dir, err := a.openLocalUploadDirectory(r.URL.Query().Get("path"))
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		defer dir.Close()
		// Check duplicate names before reading the entire request; Link below
		// is the atomic no-overwrite guard against simultaneous uploads.
		if _, err := dir.Lstat(filename); err == nil {
			problem(w, http.StatusConflict, errors.New("file already exists"))
			return
		} else if !os.IsNotExist(err) {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		token := make([]byte, 16)
		if _, err := rand.Read(token); err != nil {
			problem(w, 500, err)
			return
		}
		tempName := ".upload-" + hex.EncodeToString(token)
		dst, err := dir.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			problem(w, 500, err)
			return
		}
		defer dir.Remove(tempName)
		n, copyErr := io.Copy(dst, http.MaxBytesReader(w, r.Body, localUploadLimit))
		closeErr := dst.Close()
		if copyErr != nil {
			var maxErr *http.MaxBytesError
			if errors.As(copyErr, &maxErr) {
				problem(w, http.StatusRequestEntityTooLarge, errors.New("audio file exceeds 256 MiB"))
			} else {
				problem(w, http.StatusBadRequest, copyErr)
			}
			return
		}
		if closeErr != nil {
			problem(w, 500, closeErr)
			return
		}
		if n == 0 {
			problem(w, http.StatusBadRequest, errors.New("empty audio file"))
			return
		}
		if err := publishLocalUpload(dir, tempName, filename); err != nil {
			if os.IsExist(err) {
				problem(w, http.StatusConflict, errors.New("file already exists"))
				return
			}
			problem(w, 500, fmt.Errorf("could not save audio file: %w", err))
			return
		}
		// The browser batches multiple files and rescans once afterwards.
		// Direct API clients may request automatic indexing (default).
		if r.URL.Query().Get("defer_scan") != "1" {
			if err := a.rescanLibrary(); err != nil {
				problem(w, 500, fmt.Errorf("file saved, library rescan failed: %w", err))
				return
			}
		}
		jsonResponse(w, http.StatusCreated, map[string]any{"name": filename, "size": n})
	})
}
