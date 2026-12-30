package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mupibox/internal/store"
)

const maxSplashUploadSize = 8 << 20

type splashStatus struct {
	Mode         string `json:"mode"`
	Theme        string `json:"theme"`
	CustomExists bool   `json:"custom_exists"`
	Effective    string `json:"effective"`
	PreviewURL   string `json:"preview_url"`
}

func (a *API) splashPaths() (stateDir, assetsDir string, ok bool) {
	stateDir = strings.TrimSpace(a.SplashStateDir)
	assetsDir = strings.TrimSpace(a.SplashAssetsDir)
	return stateDir, assetsDir, stateDir != "" && assetsDir != ""
}

func themeSplashAsset(theme string) string {
	switch theme {
	case "arcade-8bit":
		return "mupibox-startscreen-c64.jpg"
	case "block-world":
		return "mupibox-startscreen-block-world.jpg"
	case "mupi-kids":
		return "mupibox-startscreen-mupi-kids.jpg"
	case "space":
		return "mupibox-startscreen-space.jpg"
	case "magic":
		return "mupibox-startscreen-magic.jpg"
	case "dino":
		return "mupibox-startscreen-dino.jpg"
	case "neon-arcade":
		return "mupibox-startscreen-neon-arcade.jpg"
	case "neon-grid", "neon-grid-red":
		return "mupibox-startscreen-tron.jpg"
	case "lcars":
		return "mupibox-startscreen-lcars.jpg"
	case "dreamy-pastel":
		return "mupibox-startscreen-dreamy-pastel.jpg"
	case "kawaii-pop":
		return "mupibox-startscreen-kawaii-pop.jpg"
	case "fairy-garden":
		return "mupibox-startscreen-fairy-garden.jpg"
	case "moonwalk":
		return "mupibox-startscreen-moonwalk.jpg"
	case "web-hero":
		return "mupibox-startscreen-web-hero.jpg"
	case "night-guardian":
		return "mupibox-startscreen-night-guardian.jpg"
	case "classic":
		return "mupibox-startscreen-classic.jpg"
	case "football":
		return "mupibox-startscreen-football.jpg"
	default:
		return "mupibox-startscreen.jpg"
	}
}

// bundledSplashAssets are the start pictures that ship with the box.
var bundledSplashAssets = []string{
	"mupibox-startscreen.jpg",
	"mupibox-startscreen-block-world.jpg",
	"mupibox-startscreen-c64.jpg",
	"mupibox-startscreen-classic.jpg",
	"mupibox-startscreen-dino.jpg",
	"mupibox-startscreen-dreamy-pastel.jpg",
	"mupibox-startscreen-fairy-garden.jpg",
	"mupibox-startscreen-football.jpg",
	"mupibox-startscreen-kawaii-pop.jpg",
	"mupibox-startscreen-lcars.jpg",
	"mupibox-startscreen-magic.jpg",
	"mupibox-startscreen-moonwalk.jpg",
	"mupibox-startscreen-mupi-kids.jpg",
	"mupibox-startscreen-neon-arcade.jpg",
	"mupibox-startscreen-night-guardian.jpg",
	"mupibox-startscreen-space.jpg",
	"mupibox-startscreen-tron.jpg",
	"mupibox-startscreen-web-hero.jpg",
}

// splashRotateDelay keeps the start picture unchanged until the display has
// taken over: it shows the same file while the app loads.
const splashRotateDelay = 2 * time.Minute

func splashRandom(settings store.BoxSettings) bool {
	return settings.Display.SplashRandom && settings.Display.SplashMode == "theme"
}

// linkedSplash names the bundled picture the next start shows, or "".
func linkedSplash(stateDir, assetsDir string) string {
	target, err := os.Readlink(filepath.Join(stateDir, "boot-splash.jpg"))
	if err != nil || filepath.Dir(target) != filepath.Clean(assetsDir) {
		return ""
	}
	if name := filepath.Base(target); slices.Contains(bundledSplashAssets, name) {
		return name
	}
	return ""
}

// anotherSplash picks a bundled picture other than the given one.
func anotherSplash(assetsDir, current string) string {
	names := make([]string, 0, len(bundledSplashAssets))
	for _, name := range bundledSplashAssets {
		if name == current {
			continue
		}
		if info, err := os.Stat(filepath.Join(assetsDir, name)); err == nil && info.Mode().IsRegular() {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return current
	}
	return names[rand.IntN(len(names))]
}

func linkBootSplash(stateDir, selected string) error {
	if err := os.MkdirAll(stateDir, 0750); err != nil {
		return err
	}
	target := filepath.Join(stateDir, "boot-splash.jpg")
	tmp := target + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(selected, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// RotateBootSplash chooses the picture for the next start once this one is
// over. Without the setting it does nothing.
func (a *API) RotateBootSplash(ctx context.Context) {
	timer := time.NewTimer(splashRotateDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	if err := a.rotateBootSplash(); err != nil {
		log.Printf("boot splash rotation failed: %v", err)
	}
}

func (a *API) rotateBootSplash() error {
	stateDir, assetsDir, ok := a.splashPaths()
	if !ok || a.Store == nil {
		return nil
	}
	settings, found, err := a.Store.LoadBoxSettings()
	if err != nil || !found || !splashRandom(settings) {
		return err
	}
	a.splashMu.Lock()
	defer a.splashMu.Unlock()
	name := anotherSplash(assetsDir, linkedSplash(stateDir, assetsDir))
	if name == "" {
		return nil
	}
	return linkBootSplash(stateDir, filepath.Join(assetsDir, name))
}

func (a *API) splashSelection(settings store.BoxSettings) (path, source string, customExists bool, err error) {
	stateDir, assetsDir, ok := a.splashPaths()
	if !ok {
		return "", "", false, errors.New("splash management is not configured")
	}
	custom := filepath.Join(stateDir, "custom-splash.jpg")
	if info, statErr := os.Stat(custom); statErr == nil && info.Mode().IsRegular() {
		customExists = true
	}
	if (settings.Display.SplashMode == "custom" || settings.Display.SplashMode == "designer") && customExists {
		return custom, settings.Display.SplashMode, true, nil
	}
	if splashRandom(settings) {
		// Saving other settings keeps the picture chosen for the next start.
		name := linkedSplash(stateDir, assetsDir)
		if name == "" {
			name = anotherSplash(assetsDir, "")
		}
		if info, statErr := os.Stat(filepath.Join(assetsDir, name)); name != "" && statErr == nil && info.Mode().IsRegular() {
			return filepath.Join(assetsDir, name), "random", customExists, nil
		}
	}
	asset := filepath.Join(assetsDir, themeSplashAsset(settings.Theme))
	if _, statErr := os.Stat(asset); statErr == nil {
		return asset, "theme:" + settings.Theme, customExists, nil
	}
	fallback := filepath.Join(assetsDir, "mupibox-startscreen.jpg")
	if _, statErr := os.Stat(fallback); statErr != nil {
		return "", "", customExists, fmt.Errorf("default splash asset missing: %w", statErr)
	}
	return fallback, "theme:modern-dark", customExists, nil
}

func (a *API) syncBootSplash(settings store.BoxSettings) error {
	stateDir, _, ok := a.splashPaths()
	if !ok {
		return nil
	}
	a.splashMu.Lock()
	defer a.splashMu.Unlock()
	selected, _, _, err := a.splashSelection(settings)
	if err != nil {
		return err
	}
	return linkBootSplash(stateDir, selected)
}

func (a *API) SyncBootSplashFromStore() error {
	if a.Store == nil || a.SplashStateDir == "" || a.SplashAssetsDir == "" {
		return nil
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return err
	}
	return a.syncBootSplash(settings)
}

func (a *API) currentSplashStatus() (splashStatus, error) {
	if a.Store == nil {
		return splashStatus{}, errors.New("persistent store unavailable")
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		return splashStatus{}, err
	}
	if !ok {
		return splashStatus{}, errors.New("box settings unavailable")
	}
	_, effective, customExists, err := a.splashSelection(settings)
	if err != nil {
		return splashStatus{}, err
	}
	return splashStatus{
		Mode: settings.Display.SplashMode, Theme: settings.Theme,
		CustomExists: customExists, Effective: effective,
		PreviewURL: "/api/admin/splash/image",
	}, nil
}
func (a *API) registerSplashRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/splash", func(w http.ResponseWriter, r *http.Request) {
		status, err := a.currentSplashStatus()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("GET /api/admin/splash/image", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			problem(w, http.StatusServiceUnavailable, errors.New("box settings unavailable"))
			return
		}
		path, _, _, err := a.splashSelection(settings)
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("POST /api/admin/splash/custom", a.uploadCustomSplash)
	mux.HandleFunc("DELETE /api/admin/splash/custom", a.deleteCustomSplash)
	a.registerSplashDesignerRoutes(mux)
}

func (a *API) uploadCustomSplash(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil || a.SplashStateDir == "" {
		problem(w, http.StatusServiceUnavailable, errors.New("splash management unavailable"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSplashUploadSize+1024*1024)
	if err := r.ParseMultipartForm(maxSplashUploadSize); err != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid splash upload"))
		return
	}
	file, _, err := r.FormFile("splash")
	if err != nil {
		problem(w, http.StatusBadRequest, errors.New("splash image is missing"))
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxSplashUploadSize+1))
	if err != nil || len(raw) > maxSplashUploadSize {
		problem(w, http.StatusBadRequest, errors.New("splash image is too large"))
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") {
		problem(w, http.StatusBadRequest, errors.New("splash must be JPEG or PNG"))
		return
	}
	if cfg.Width < 320 || cfg.Height < 200 || cfg.Width > 7680 || cfg.Height > 4320 {
		problem(w, http.StatusBadRequest, errors.New("splash image dimensions are unsupported"))
		return
	}
	release, err := beginImageDecode(raw, cfg, format)
	if err != nil {
		imageUploadProblem(w, err)
		return
	}
	defer release()
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		problem(w, http.StatusBadRequest, errors.New("splash image could not be decoded"))
		return
	}
	if err = os.MkdirAll(a.SplashStateDir, 0750); err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	custom := filepath.Join(a.SplashStateDir, "custom-splash.jpg")
	tmp := custom + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	encodeErr := jpeg.Encode(out, img, &jpeg.Options{Quality: 90})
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
	if err = os.Rename(tmp, custom); err != nil {
		_ = os.Remove(tmp)
		problem(w, http.StatusInternalServerError, err)
		return
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		problem(w, http.StatusInternalServerError, errors.New("box settings unavailable"))
		return
	}
	mode := r.FormValue("mode")
	if mode != "designer" {
		mode = "custom"
	}
	settings.Display.SplashMode, settings.Display.SplashRandom = mode, false
	if err = a.Store.SaveBoxSettings(settings); err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	settings, _, _ = a.Store.LoadBoxSettings()
	if err = a.syncBootSplash(settings); err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	status, _ := a.currentSplashStatus()
	jsonResponse(w, http.StatusOK, status)
}

func (a *API) deleteCustomSplash(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil || a.SplashStateDir == "" {
		problem(w, http.StatusServiceUnavailable, errors.New("splash management unavailable"))
		return
	}
	_ = os.Remove(filepath.Join(a.SplashStateDir, "custom-splash.jpg"))
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		problem(w, http.StatusInternalServerError, errors.New("box settings unavailable"))
		return
	}
	settings.Display.SplashMode, settings.Display.SplashRandom = "theme", false
	if err = a.Store.SaveBoxSettings(settings); err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	settings, _, _ = a.Store.LoadBoxSettings()
	if err = a.syncBootSplash(settings); err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	status, _ := a.currentSplashStatus()
	jsonResponse(w, http.StatusOK, status)
}
