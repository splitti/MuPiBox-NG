package server

// Albums of a PhotoPrism, shown live like those of Immich. Calls and addresses
// follow MuPiBox Classic (MIT, Copyright MuPiBox.de). Private and archived
// photos stay out; videos only if a parent allows them.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

const (
	photoprismTimeout    = 12 * time.Second
	photoprismRetryAfter = 30 * time.Second
	photoprismTokenTTL   = 10 * time.Minute
	photoprismMaxAlbums  = 300
)

var (
	errPhotoprismUnreachable = errors.New("PhotoPrism ist nicht erreichbar")
	errPhotoprismCertificate = errors.New("PhotoPrism: Zertifikat wird nicht vertraut")
	errPhotoprismLogin       = errors.New("PhotoPrism: App-Passwort abgelehnt")
	errPhotoprismMissing     = errors.New("PhotoPrism: unter dieser Adresse nicht gefunden")

	photoprismUID   = regexp.MustCompile(`^[a-z0-9]{16}$`)
	photoprismHash  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	photoprismToken = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type photoprismRuntime struct {
	mu       sync.Mutex
	key      string // of the login the rest belongs to
	token    string
	tokenAt  time.Time
	failure  error
	failedAt time.Time
}

type photoprismAlbum struct {
	UID        string `json:"UID"`
	Title      string `json:"Title"`
	PhotoCount int    `json:"PhotoCount"`
	Thumb      string `json:"Thumb"`
}

type photoprismPhoto struct {
	UID   string `json:"UID"`
	Type  string `json:"Type"`
	Hash  string `json:"Hash"`
	Title string `json:"Title"`
	// A video is a file of its own besides the still that Hash names.
	Files []struct {
		Hash  string `json:"Hash"`
		Video bool   `json:"Video"`
	} `json:"Files"`
}

func (p photoprismPhoto) videoHash() string {
	for _, file := range p.Files {
		if file.Video && photoprismHash.MatchString(file.Hash) {
			return file.Hash
		}
	}
	return ""
}

// cleanPhotoprismURL accepts the address as copied from the browser.
func cleanPhotoprismURL(raw string) (string, error) {
	invalid := errors.New("PhotoPrism address must be a http(s) address without credentials or query")
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, " \r\n\t\x00") {
		return "", invalid
	}
	clean := path.Clean("/" + u.Path)
	for _, page := range []string{"/library", "/api"} {
		if i := strings.Index(clean+"/", page+"/"); i >= 0 {
			clean = clean[:i]
		}
	}
	u.Path, u.RawPath = strings.TrimSuffix(clean, "/"), ""
	return u.String(), nil
}

// photoprismDo sends one request. Redirects are not followed, so the password
// only reaches the address the parent typed; without https it has to be in the
// home network.
func photoprismDo(ctx context.Context, cfg store.GalleryPhotoprism, requestPath string, signIn bool) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.URL+requestPath, nil)
	if err != nil {
		return nil, err
	}
	if signIn {
		request.Header.Set("Authorization", "Bearer "+cfg.Password)
	}
	client := &http.Client{Timeout: photoprismTimeout, Transport: photoprismTransport(cfg, request.URL.Scheme),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		switch {
		case certificateRefused(err):
			return nil, errPhotoprismCertificate
		case errors.Is(err, errNextcloudPlain):
			return nil, errors.New("PhotoPrism: ohne https nur im Heimnetz")
		}
		// The address of a preview carries its token: no details.
		return nil, errPhotoprismUnreachable
	}
	switch response.StatusCode {
	case http.StatusOK:
		return response, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		err = errPhotoprismLogin
	default:
		err = errPhotoprismMissing
	}
	response.Body.Close()
	return nil, err
}

func photoprismJSON(ctx context.Context, cfg store.GalleryPhotoprism, requestPath string, out any) (http.Header, error) {
	response, err := photoprismDo(ctx, cfg, requestPath, true)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(out) != nil {
		return nil, errPhotoprismMissing
	}
	return response.Header, nil
}

func photoprismAlbums(ctx context.Context, cfg store.GalleryPhotoprism) ([]photoprismAlbum, error) {
	var all []photoprismAlbum
	if _, err := photoprismJSON(ctx, cfg, "/api/v1/albums?count="+strconv.Itoa(photoprismMaxAlbums)+"&type=album&order=name", &all); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(a photoprismAlbum) bool { return !photoprismUID.MatchString(a.UID) }), nil
}

func photoprismLoginKey(cfg store.GalleryPhotoprism) string {
	sum := sha256.Sum256([]byte(cfg.URL + "\x00" + cfg.Password + "\x00" + cfg.CertSHA256))
	return hex.EncodeToString(sum[:])
}

// login forgets what was kept for another login. rt.mu is held.
func (rt *photoprismRuntime) login(cfg store.GalleryPhotoprism) {
	if key := photoprismLoginKey(cfg); rt.key != key {
		rt.key, rt.token, rt.failure = key, "", nil
	}
}

// previewToken is the part of a thumbnail's address that stands for the login.
func (a *API) photoprismPreviewToken(ctx context.Context, cfg store.GalleryPhotoprism, fresh bool) (string, error) {
	rt := &a.gallery.photoprism
	// Not locked while asking: a server that hangs must hold up nothing else.
	rt.mu.Lock()
	rt.login(cfg)
	key, kept, age := rt.key, rt.token, time.Since(rt.tokenAt)
	rt.mu.Unlock()
	if !fresh && kept != "" && age < photoprismTokenTTL {
		return kept, nil
	}
	var config struct {
		PreviewToken string `json:"previewToken"`
	}
	if _, err := photoprismJSON(ctx, cfg, "/api/v1/config", &config); err != nil {
		return "", err
	}
	if !photoprismToken.MatchString(config.PreviewToken) {
		return "", errPhotoprismMissing
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.key == key {
		rt.token, rt.tokenAt = config.PreviewToken, time.Now()
	}
	return config.PreviewToken, nil
}

func (a *API) photoprismActive() (store.GalleryPhotoprism, bool) {
	if a.Store == nil {
		return store.GalleryPhotoprism{}, false
	}
	cfg, err := a.Store.LoadGalleryPhotoprism()
	return cfg, err == nil && cfg.Enabled && cfg.URL != "" && cfg.Password != ""
}

// Signed addresses keep the password and the preview token out of the display.
func photoprismPhotoURL(cfg store.GalleryPhotoprism, album, hash, size string) string {
	return "/api/gallery/photoprism/image/" + album + "/" + hash + "?size=" + size + "&sig=" + immichSignature(cfg.Password, album, hash, size)
}

func (a *API) galleryPhotoprismAlbums(ctx context.Context, cfg store.GalleryPhotoprism) ([]galleryAlbum, error) {
	rt := &a.gallery.photoprism
	rt.mu.Lock()
	rt.login(cfg)
	failure, failedAt := rt.failure, rt.failedAt
	rt.mu.Unlock()
	if failure != nil && time.Since(failedAt) < photoprismRetryAfter {
		return nil, failure
	}
	remote, err := photoprismAlbums(ctx, cfg)
	rt.mu.Lock()
	rt.failure, rt.failedAt = nil, time.Now()
	if errors.Is(err, errPhotoprismUnreachable) {
		rt.failure = err
	}
	rt.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []galleryAlbum{}
	for _, album := range remote {
		if !slices.Contains(cfg.Albums, album.UID) || album.PhotoCount <= 0 {
			continue
		}
		cover := ""
		if photoprismHash.MatchString(album.Thumb) {
			cover = photoprismPhotoURL(cfg, album.UID, album.Thumb, "thumbnail")
		}
		out = append(out, galleryAlbum{Source: "photoprism", SourceName: "PhotoPrism", Name: album.Title,
			ID: album.UID, Count: album.PhotoCount, Cover: cover, Photos: []galleryPhoto{}, Paged: true,
			PhotosURL: "/api/gallery/photoprism/album/" + album.UID})
	}
	return out, nil
}

// galleryPhotoprismPage: PhotoPrism counts files, not photos (a photo can have
// several), so a page can hold fewer photos than asked for and its headers say
// whether more follow.
func galleryPhotoprismPage(ctx context.Context, cfg store.GalleryPhotoprism, album string, page, size int, videos bool) (map[string]any, error) {
	filter := "&merged=true&public=true"
	if !videos {
		filter += "&photo=true"
	}
	var list []photoprismPhoto
	header, err := photoprismJSON(ctx, cfg, "/api/v1/photos?count="+strconv.Itoa(size)+"&offset="+strconv.Itoa((page-1)*size)+
		"&s="+album+filter, &list)
	if err != nil {
		return nil, err
	}
	photos := make([]galleryPhoto, 0, len(list))
	seen := map[string]bool{}
	for _, photo := range list {
		video := photo.Type == "video"
		if video && (!videos || photo.videoHash() == "") || !photoprismHash.MatchString(photo.Hash) || seen[photo.UID] {
			continue
		}
		seen[photo.UID] = true
		title := photo.Title
		if title == "" {
			title = "Foto"
		}
		item := galleryPhoto{Title: title, URL: photoprismPhotoURL(cfg, album, photo.Hash, "preview")}
		if video {
			item.Video, item.Poster, item.URL = true, item.URL, photoprismPhotoURL(cfg, album, photo.videoHash(), "video")
		}
		photos = append(photos, item)
	}
	files, err := strconv.Atoi(header.Get("X-Count"))
	if err != nil {
		files = len(list)
	}
	return map[string]any{"photos": photos, "page": page, "has_more": files >= size && len(list) > 0}, nil
}

func (a *API) servePhotoprismPhoto(w http.ResponseWriter, r *http.Request) {
	album, hash, size := r.PathValue("album"), r.PathValue("hash"), r.URL.Query().Get("size")
	thumb := map[string]string{"preview": "fit_1280", "thumbnail": "tile_500"}[size]
	cfg, active := a.photoprismActive()
	if video := size == "video"; !active || thumb == "" && !(video && a.galleryVideos()) || !slices.Contains(cfg.Albums, album) || !photoprismHash.MatchString(hash) ||
		!hmac.Equal([]byte(r.URL.Query().Get("sig")), []byte(immichSignature(cfg.Password, album, hash, size))) {
		http.NotFound(w, r)
		return
	}
	if size == "video" {
		a.servePhotoprismVideo(w, r, cfg, hash)
		return
	}
	if a.galleryKept(w, r) {
		return
	}
	var response *http.Response
	var contentType string
	// A token renewed in PhotoPrism is read once more.
	for _, fresh := range []bool{false, true} {
		token, err := a.photoprismPreviewToken(r.Context(), cfg, fresh)
		if err == nil {
			response, err = photoprismDo(r.Context(), cfg, "/api/v1/t/"+hash+"/"+token+"/"+thumb, false)
		}
		if err == nil || !errors.Is(err, errPhotoprismLogin) {
			break
		}
	}
	if response != nil {
		defer response.Body.Close()
		contentType = strings.ToLower(strings.Split(response.Header.Get("Content-Type"), ";")[0])
	}
	// PhotoPrism answers with an icon when it cannot read the original.
	if contentType != "image/jpeg" && contentType != "image/png" {
		problem(w, http.StatusBadGateway, errors.New("PhotoPrism preview unavailable"))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = io.Copy(w, io.LimitReader(response.Body, 16<<20))
}

// servePhotoprismVideo asks for the H.264 version PhotoPrism keeps.
func (a *API) servePhotoprismVideo(w http.ResponseWriter, r *http.Request, cfg store.GalleryPhotoprism, hash string) {
	token, err := a.photoprismPreviewToken(r.Context(), cfg, false)
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("video unavailable"))
		return
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cfg.URL+"/api/v1/videos/"+hash+"/"+token+"/avc", nil)
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("video unavailable"))
		return
	}
	streamGalleryVideo(w, r, request, photoprismTransport(cfg, request.URL.Scheme))
}

func photoprismTransport(cfg store.GalleryPhotoprism, scheme string) *http.Transport {
	switch {
	case scheme == "http":
		return nextcloudPlain
	case cfg.CertSHA256 != "":
		return nextcloudPinned(cfg.CertSHA256)
	}
	return nextcloudSecure // the same rules for every photo server
}

type photoprismInput struct {
	Enabled  bool     `json:"enabled"`
	URL      string   `json:"url"`
	Password string   `json:"password"`
	Albums   []string `json:"albums"`
	// CertSHA256 is sent once, when the parent trusts the certificate shown.
	CertSHA256 string `json:"cert_sha256"`
}

// savePhotoprism signs in before anything is stored. A password and a
// confirmed certificate belong to the address they were given for.
func (a *API) savePhotoprism(ctx context.Context, in photoprismInput) error {
	current, err := a.Store.LoadGalleryPhotoprism()
	if err != nil {
		return err
	}
	address, err := cleanPhotoprismURL(in.URL)
	if err != nil {
		return err
	}
	next := store.GalleryPhotoprism{Enabled: in.Enabled, URL: address, Albums: []string{}}
	moved := address != current.URL
	if !moved {
		next.Password, next.CertSHA256 = current.Password, current.CertSHA256
		if len(in.Albums) > photoprismMaxAlbums {
			return errors.New("too many albums")
		}
		for _, id := range in.Albums {
			if !photoprismUID.MatchString(id) {
				return errors.New("invalid album")
			}
			next.Albums = append(next.Albums, id)
		}
	}
	if password := strings.TrimSpace(in.Password); password != "" {
		if len(password) > 200 {
			return errors.New("PhotoPrism app password is too long")
		}
		next.Password = password
	}
	if next.Password == "" {
		return errors.New("PhotoPrism app password is missing")
	}
	if in.CertSHA256 != "" {
		if !fingerprintPattern.MatchString(in.CertSHA256) {
			return errors.New("invalid certificate fingerprint")
		}
		next.CertSHA256 = in.CertSHA256
	}
	// Switching it off must work while the server is away.
	if next.Enabled || moved || next.Password != current.Password || next.CertSHA256 != current.CertSHA256 {
		if _, err := photoprismAlbums(ctx, next); err != nil {
			return err
		}
	}
	return a.Store.SaveGalleryPhotoprism(next)
}

func (a *API) registerGalleryPhotoprismRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gallery/photoprism/album/{album}", a.galleryOrKept("photoprism", func(w http.ResponseWriter, r *http.Request) {
		cfg, active := a.photoprismActive()
		page, size, ok := galleryPageParams(r)
		album := r.PathValue("album")
		if !active || !ok || !slices.Contains(cfg.Albums, album) {
			http.NotFound(w, r)
			return
		}
		result, err := galleryPhotoprismPage(r.Context(), cfg, album, page, size, a.galleryWantsVideos(r))
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, result)
	}))
	mux.HandleFunc("GET /api/gallery/photoprism/image/{album}/{hash}", a.servePhotoprismPhoto)
	status := func(w http.ResponseWriter) {
		cfg, err := a.Store.LoadGalleryPhotoprism()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		configured := cfg.Password != ""
		cfg.Password = ""
		jsonResponse(w, http.StatusOK, map[string]any{"config": cfg, "password_configured": configured})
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
	mux.HandleFunc("GET /api/admin/gallery/photoprism", guarded(func(w http.ResponseWriter, _ *http.Request) { status(w) }))
	mux.HandleFunc("PUT /api/admin/gallery/photoprism", guarded(func(w http.ResponseWriter, r *http.Request) {
		var in photoprismInput
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid input"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), photoprismTimeout)
		defer cancel()
		if err := a.savePhotoprism(ctx, in); err != nil {
			// A certificate of its own: show it, the parent decides.
			if errors.Is(err, errPhotoprismCertificate) {
				address, _ := cleanPhotoprismURL(in.URL)
				if fingerprint, readErr := serverFingerprint(ctx, address); readErr == nil {
					jsonResponse(w, http.StatusConflict, map[string]string{"error": err.Error(), "fingerprint": fingerprint})
					return
				}
			}
			problem(w, http.StatusBadRequest, err)
			return
		}
		status(w)
	}))
	mux.HandleFunc("DELETE /api/admin/gallery/photoprism", guarded(func(w http.ResponseWriter, _ *http.Request) {
		if err := a.Store.SaveGalleryPhotoprism(store.GalleryPhotoprism{Albums: []string{}}); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		status(w)
	}))
	mux.HandleFunc("GET /api/admin/gallery/photoprism/albums", guarded(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := a.Store.LoadGalleryPhotoprism()
		if err != nil || cfg.URL == "" || cfg.Password == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("PhotoPrism is not configured"))
			return
		}
		albums, err := photoprismAlbums(r.Context(), cfg)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"albums": albums})
	}))
}
