package server

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

const maxAppIconUploadSize = 5 << 20

func (a *API) appIconPath() string {
	if a.SplashStateDir == "" {
		return ""
	}
	return filepath.Join(a.SplashStateDir, "app-icon.png")
}

func (a *API) appIconRevision() string {
	path := a.appIconPath()
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

func (a *API) requirePairedApp(w http.ResponseWriter, r *http.Request) bool {
	if !appClientRequest(r) || !requestIsLocalNetwork(r) || !a.appBearerAuthenticated(r) {
		problem(w, http.StatusUnauthorized, errors.New("app pairing required"))
		return false
	}
	return true
}

func (a *API) registerAppIconRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/app/icon", func(w http.ResponseWriter, r *http.Request) {
		if !a.requirePairedApp(w, r) {
			return
		}
		path := a.appIconPath()
		if path == "" {
			problem(w, http.StatusNotFound, errors.New("custom app image is not configured"))
			return
		}
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				problem(w, http.StatusNotFound, errors.New("custom app image does not exist"))
			} else {
				problem(w, http.StatusInternalServerError, err)
			}
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "image/png")
		http.ServeFile(w, r, path)
	})

	mux.HandleFunc("POST /api/app/icon", func(w http.ResponseWriter, r *http.Request) {
		if !a.requirePairedApp(w, r) {
			return
		}
		if a.SplashStateDir == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("app image storage unavailable"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxAppIconUploadSize+1024*1024)
		if err := r.ParseMultipartForm(maxAppIconUploadSize); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid app image upload"))
			return
		}
		file, _, err := r.FormFile("icon")
		if err != nil {
			problem(w, http.StatusBadRequest, errors.New("app image is missing"))
			return
		}
		defer file.Close()

		raw, err := io.ReadAll(io.LimitReader(file, maxAppIconUploadSize+1))
		if err != nil || len(raw) > maxAppIconUploadSize {
			problem(w, http.StatusBadRequest, errors.New("app image is too large"))
			return
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || (format != "png" && format != "jpeg") {
			problem(w, http.StatusBadRequest, errors.New("app image must be PNG or JPEG"))
			return
		}
		if cfg.Width < 64 || cfg.Height < 64 || cfg.Width > 4096 || cfg.Height > 4096 {
			problem(w, http.StatusBadRequest, errors.New("app image dimensions are unsupported"))
			return
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			problem(w, http.StatusBadRequest, errors.New("app image could not be decoded"))
			return
		}

		if err := os.MkdirAll(a.SplashStateDir, 0750); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		path := a.appIconPath()
		tmp := path + ".tmp"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		encodeErr := png.Encode(out, img)
		closeErr := out.Close()
		if encodeErr != nil || closeErr != nil {
			_ = os.Remove(tmp)
			if encodeErr != nil {
				problem(w, http.StatusInternalServerError, encodeErr)
			} else {
				problem(w, http.StatusInternalServerError, closeErr)
			}
			return
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"custom":   true,
			"revision": a.appIconRevision(),
		})
	})

	mux.HandleFunc("DELETE /api/app/icon", func(w http.ResponseWriter, r *http.Request) {
		if !a.requirePairedApp(w, r) {
			return
		}
		path := a.appIconPath()
		if path == "" {
			problem(w, http.StatusServiceUnavailable, fmt.Errorf("app image storage unavailable"))
			return
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"custom": false, "revision": ""})
	})
}
