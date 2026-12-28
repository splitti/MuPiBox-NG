package server

// Videos in the photo gallery: off unless a parent switches them on. Only then
// is the display's video runtime installed, and only the gallery view asks for
// them (?videos=1), so the screensaver and apps keep getting photos only. They
// are played without sound.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

const (
	galleryVideoPackage = "qml6-module-qtmultimedia"
	galleryVideoUnit    = "mupibox-gallery-video.service"
	galleryMaxVideo     = 2 << 30
)

var galleryVideoInstalled = func() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "dpkg-query", "-W", "-f=${Status}", galleryVideoPackage).Output()
	return err == nil && strings.TrimSpace(string(out)) == "install ok installed"
}

type galleryVideoRuntime struct {
	mu        sync.Mutex
	installed bool
	checkedAt time.Time
}

// galleryVideoReady does not ask dpkg for every gallery request.
// The admin page asks afresh: it watches the installation and must not report
// a failure that is only an old answer.
func (a *API) galleryVideoReady(afresh ...bool) bool {
	rt := &a.gallery.video
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.installed && (len(afresh) > 0 || time.Since(rt.checkedAt) >= 10*time.Second) {
		rt.installed, rt.checkedAt = galleryVideoInstalled(), time.Now()
	}
	return rt.installed
}

func (a *API) galleryVideos() bool {
	if a.Store == nil {
		return false
	}
	v, err := a.Store.LoadGalleryVideos()
	return err == nil && v.Enabled && a.galleryVideoReady()
}

func (a *API) galleryWantsVideos(r *http.Request) bool {
	return r.URL.Query().Get("videos") == "1" && a.galleryVideos()
}

func galleryVideoName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v", ".mov":
		return true
	}
	return false
}

func galleryShows(name string, videos bool) bool {
	return gallerySupported(name) || videos && galleryVideoName(name)
}

// galleryVideoHeaderTimeout limits the wait for an answer; the video itself may
// take as long as it plays.
var galleryVideoHeaderTimeout = 15 * time.Second

// streamGalleryVideo passes a server's video on, ranges included. The request
// carries the source's credentials; redirects are not followed.
func streamGalleryVideo(w http.ResponseWriter, r *http.Request, request *http.Request, transport http.RoundTripper) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	request = request.WithContext(ctx)
	if byteRange := r.Header.Get("Range"); byteRange != "" {
		request.Header.Set("Range", byteRange)
	}
	client := &http.Client{Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	waiting := time.AfterFunc(galleryVideoHeaderTimeout, cancel)
	response, err := client.Do(request)
	waiting.Stop()
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("video unavailable"))
		return
	}
	defer response.Body.Close()
	kind := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if (response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent) ||
		(kind != "video/mp4" && kind != "video/quicktime" && kind != "video/x-m4v") {
		problem(w, http.StatusBadGateway, errors.New("video unavailable"))
		return
	}
	for _, name := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := response.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(response.Body, galleryMaxVideo))
}

func (a *API) registerGalleryVideoRoutes(mux *http.ServeMux) {
	answer := func(w http.ResponseWriter, v store.GalleryVideos) {
		// The unit's state first: an installation that ends in between is
		// then seen as installed, not as stopped without a result.
		state := pluginInstallerState(galleryVideoUnit)
		installed := a.galleryVideoReady(true)
		if installed {
			state = ""
		}
		jsonResponse(w, http.StatusOK, map[string]any{"enabled": v.Enabled, "installed": installed,
			"install_state": state, "package": galleryVideoPackage})
	}
	guarded := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !a.requireAdminProtected(w, r) {
				return
			}
			if a.Store == nil {
				problem(w, http.StatusServiceUnavailable, errors.New("settings unavailable"))
				return
			}
			handler(w, r)
		}
	}
	mux.HandleFunc("GET /api/admin/gallery/videos", guarded(func(w http.ResponseWriter, _ *http.Request) {
		v, err := a.Store.LoadGalleryVideos()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		answer(w, v)
	}))
	// Saving it switched on also retries a failed installation.
	mux.HandleFunc("PUT /api/admin/gallery/videos", guarded(func(w http.ResponseWriter, r *http.Request) {
		var v store.GalleryVideos
		if err := decode(w, r, &v); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid input"))
			return
		}
		if err := a.Store.SaveGalleryVideos(v); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if v.Enabled && !a.galleryVideoReady(true) {
			if a.Connectivity == nil {
				problem(w, http.StatusServiceUnavailable, errors.New("MuPiBox system agent is unavailable"))
				return
			}
			if err := a.Connectivity.InstallGalleryVideo(r.Context()); err != nil {
				problem(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		answer(w, v)
	}))
}
