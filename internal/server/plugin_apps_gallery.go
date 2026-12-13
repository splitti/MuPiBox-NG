package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"mupibox/internal/pluginapps"
)

// No general URL proxy: only exact local gallery read routes are permitted.
// The existing gallery handlers re-check source settings, mount selection,
// symlinks and publication rights. The response has a hard memory ceiling.
type pluginGalleryResponse struct {
	header   http.Header
	status   int
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (g *pluginGalleryResponse) Header() http.Header { return g.header }
func (g *pluginGalleryResponse) WriteHeader(status int) {
	if g.status == 0 {
		g.status = status
	}
}
func (g *pluginGalleryResponse) Write(p []byte) (int, error) {
	if g.status == 0 {
		g.status = 200
	}
	if len(p) > g.limit-g.data.Len() {
		g.overflow = true
		return 0, errors.New("gallery response too large")
	}
	return g.data.Write(p)
}

var pluginGallerySlots = make(chan struct{}, 2)

func pluginGalleryGranted(m *pluginapps.Manager, id string) bool {
	app, err := m.Lookup(id)
	if err != nil || !app.Enabled {
		return false
	}
	perms, err := m.EffectivePermissions(id)
	if err != nil {
		return false
	}
	for _, p := range perms {
		if p == "photo-import" {
			return true
		}
	}
	return false
}
func pluginGalleryURL(method, raw string) (*url.URL, error) {
	if method == "photos.album.list" {
		if raw != "" {
			return nil, errors.New("list does not accept a URL")
		}
		return url.Parse("/api/gallery/albums")
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil || u.Fragment != "" || len(raw) > 2048 {
		return nil, errors.New("invalid gallery URL")
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "api" || parts[1] != "gallery" {
		return nil, errors.New("invalid gallery path")
	}
	if method == "photos.album.page" {
		if len(parts) != 5 || parts[2] != "album" {
			return nil, errors.New("invalid album path")
		}
	} else {
		if len(parts) != 6 || parts[2] != "image" {
			return nil, errors.New("invalid image path")
		}
		switch strings.ToLower(path.Ext(parts[5])) {
		case ".jpg", ".jpeg", ".png":
		default:
			return nil, errors.New("JPEG or PNG required")
		}
	}
	for _, p := range parts[3:] {
		if !gallerySafeName(p) {
			return nil, errors.New("invalid gallery component")
		}
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, err
	}
	for k, v := range q {
		if len(v) != 1 {
			return nil, errors.New("duplicate query")
		}
		if method == "photos.album.page" {
			if k != "page" && k != "size" {
				return nil, errors.New("invalid page query")
			}
		} else if k != "v" && k != "subdir" {
			return nil, errors.New("invalid image query")
		}
	}
	return u, nil
}
func (a *API) handlePluginGallery(w http.ResponseWriter, r *http.Request, m *pluginapps.Manager, id string) {
	w.Header().Set("Cache-Control", "no-store")
	if !pluginGalleryGranted(m, id) {
		problem(w, 403, errors.New("photo-import permission not granted"))
		return
	}
	var input struct {
		Method  string `json:"method"`
		Payload struct {
			URL string `json:"url"`
		} `json:"payload"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		problem(w, 400, err)
		return
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		problem(w, 400, errors.New("invalid gallery request"))
		return
	}
	switch input.Method {
	case "photos.album.list", "photos.album.page", "photos.album.get", "photos.album.import":
	default:
		problem(w, 400, errors.New("unsupported gallery method"))
		return
	}
	if input.Method == "photos.album.import" && !pluginPhotoGranted(m, id) {
		problem(w, 403, errors.New("photo-save permission not granted"))
		return
	}
	u, err := pluginGalleryURL(input.Method, input.Payload.URL)
	if err != nil {
		problem(w, 400, err)
		return
	}
	select {
	case pluginGallerySlots <- struct{}{}:
		defer func() { <-pluginGallerySlots }()
	default:
		problem(w, 429, errors.New("gallery busy"))
		return
	}
	req := r.Clone(r.Context())
	req.Method = http.MethodGet
	req.URL = u
	req.RequestURI = u.RequestURI()
	req.Header = make(http.Header)
	req.Body = http.NoBody
	out := &pluginGalleryResponse{header: make(http.Header), limit: int(pluginapps.MaxPhotoBytes)}
	mux := http.NewServeMux()
	a.registerGalleryRoutes(mux)
	mux.ServeHTTP(out, req)
	if out.overflow {
		problem(w, 413, errors.New("gallery item too large"))
		return
	}
	if out.status != 200 {
		problem(w, 404, errors.New("gallery item unavailable"))
		return
	}
	if !pluginGalleryGranted(m, id) {
		problem(w, 403, errors.New("photo-import revoked"))
		return
	}
	if input.Method == "photos.album.list" || input.Method == "photos.album.page" {
		// Return only the supported local/NAS/app gallery API references.
		if input.Method == "photos.album.list" {
			var result struct {
				Albums []galleryAlbum `json:"albums"`
			}
			if json.Unmarshal(out.data.Bytes(), &result) != nil {
				problem(w, 502, errors.New("invalid album list"))
				return
			}
			albums := []galleryAlbum{}
			for _, album := range result.Albums {
				if _, err := pluginGalleryURL("photos.album.page", album.PhotosURL); err == nil {
					album.Cover = ""
					albums = append(albums, album)
				}
			}
			jsonResponse(w, 200, map[string]any{"albums": albums})
			return
		}
		var result struct {
			Photos []galleryPhoto `json:"photos"`
			Page   int            `json:"page"`
			Total  int            `json:"total"`
			More   bool           `json:"has_more"`
		}
		if json.Unmarshal(out.data.Bytes(), &result) != nil {
			problem(w, 502, errors.New("invalid photo list"))
			return
		}
		photos := []galleryPhoto{}
		for _, photo := range result.Photos {
			if _, err := pluginGalleryURL("photos.album.get", photo.URL); err == nil {
				photos = append(photos, photo)
			}
		}
		jsonResponse(w, 200, map[string]any{"photos": photos, "page": result.Page, "total": result.Total, "has_more": result.More})
		return
	}
	data := out.data.Bytes()
	mime := http.DetectContentType(data)
	if mime != "image/png" && mime != "image/jpeg" {
		problem(w, 415, errors.New("JPEG or PNG required"))
		return
	}
	if input.Method == "photos.album.get" {
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > pluginapps.MaxPhotoPixels || (mime == "image/jpeg" && format != "jpeg") || (mime == "image/png" && format != "png") {
			problem(w, 400, errors.New("invalid or oversized photo"))
			return
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
		return
	}
	if !pluginPhotoGranted(m, id) {
		problem(w, 403, errors.New("photo-save revoked"))
		return
	}
	photo, err := m.PhotosSave(id, data, mime, "originals")
	if err != nil {
		status := 400
		if errors.Is(err, pluginapps.ErrPhotoQuota) {
			status = 507
		}
		problem(w, status, err)
		return
	}
	jsonResponse(w, 201, photo)
}
