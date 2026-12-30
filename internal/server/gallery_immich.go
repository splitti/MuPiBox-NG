package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const immichTimeout = 12 * time.Second

// After Immich did not answer, the album list skips it for this long, so the
// gallery and the photo screensaver open at once while the server is down.
const immichRetryAfter = 30 * time.Second

// A server or API key without the statistics permission is not asked again
// for this long; the box then counts the photos by paging through them.
const immichStatsRetryAfter = 10 * time.Minute

var errImmichUnreachable = errors.New("Immich ist nicht erreichbar")

type immichAlbum struct {
	ID                    string `json:"id"`
	AlbumName             string `json:"albumName"`
	AssetCount            int    `json:"assetCount"`
	AlbumThumbnailAssetID string `json:"albumThumbnailAssetId"`
	UpdatedAt             string `json:"updatedAt"`
	Shared                bool   `json:"shared"`
}
type immichAsset struct {
	ID               string `json:"id"`
	Type             string `json:"type"`
	OriginalFileName string `json:"originalFileName"`
	IsTrashed        bool   `json:"isTrashed,omitempty"`
	Visibility       string `json:"visibility,omitempty"`
}

// immichStatusError is an answer of Immich other than success.
type immichStatusError int

func (e immichStatusError) Error() string { return fmt.Sprintf("Immich HTTP %d", int(e)) }

// Immich's "total" only counts the current page; nextPage is null on the
// last one.
type immichSearchResult struct {
	Assets struct {
		Items    []immichAsset   `json:"items"`
		NextPage json.RawMessage `json:"nextPage"`
	} `json:"assets"`
}

// immichRuntime is guarded by galleryRuntime.mu.
type immichRuntime struct {
	failedAt  time.Time
	failure   error
	counts    map[string]immichImageCount
	counting  map[string]bool // album counts running in the background
	noStatsAt time.Time
	names     map[string]immichName // people, see gallery_immich_people.go
	memories  immichDay
	// Albums shared with others, see gallery_immich_shared.go.
	shared   map[string]bool
	sharedOf string // the server the list came from
	whole    map[string]immichDay
}

// immichImageCount is valid while the album's asset count and update time
// are unchanged.
type immichImageCount struct {
	assets  int
	updated string
	images  int
}

// immichHasMore: without nextPage (older or future servers) a full page
// means there may be more.
func immichHasMore(next json.RawMessage, items, size int) bool {
	switch value := strings.TrimSpace(string(next)); value {
	case "":
		return items >= size
	case "null", `""`:
		return false
	default:
		return true
	}
}

// immichWarning is shown on the touchscreen above the album list.
func immichWarning(err error) string {
	if errors.Is(err, errImmichUnreachable) {
		return errImmichUnreachable.Error()
	}
	return "Immich: " + err.Error()
}

type immichGalleryConfig struct {
	URL    string
	Albums []string
	Key    string
}

func (a *API) galleryImmichConfig() (immichGalleryConfig, error) {
	if a == nil || a.Store == nil {
		return immichGalleryConfig{}, errors.New("gallery store unavailable")
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		return immichGalleryConfig{}, err
	}
	if !ok || !settings.Services.Gallery.Enabled || !settings.Services.Gallery.ImmichEnabled {
		return immichGalleryConfig{}, errors.New("Immich gallery not enabled")
	}
	key, _, err := a.Store.LoadGalleryImmichKey()
	if err != nil {
		return immichGalleryConfig{}, err
	}
	cfg := immichGalleryConfig{URL: settings.Services.Gallery.ImmichURL, Albums: settings.Services.Gallery.ImmichAlbums, Key: key}
	if err := validateImmichURL(cfg.URL); err != nil {
		return immichGalleryConfig{}, err
	}
	if key == "" {
		return immichGalleryConfig{}, errors.New("Immich API key not configured")
	}
	return cfg, nil
}

// Allow HTTP inside a trusted home network (the usual self-hosted deployment),
// but never send API credentials to an arbitrary redirect target.
func validateImmichURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return errors.New("Immich URL must be a http(s) server address without path, credentials or query")
	}
	return nil
}

func immichClient() *http.Client {
	return &http.Client{Timeout: immichTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func immichCall(ctx context.Context, cfg immichGalleryConfig, method, path string, body any, out any) error {
	if err := validateImmichURL(cfg.URL); err != nil {
		return err
	}
	if cfg.Key == "" {
		return errors.New("Immich API key not configured")
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(cfg.URL, "/")+"/api"+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("x-api-key", cfg.Key)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := immichClient().Do(request)
	if err != nil {
		return fmt.Errorf("%w (%v)", errImmichUnreachable, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return immichStatusError(response.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(out); err != nil {
			return fmt.Errorf("decode Immich response: %w", err)
		}
	}
	return nil
}

func immichAllowed(cfg immichGalleryConfig, albumID string) bool {
	for _, id := range cfg.Albums {
		if id == albumID {
			return true
		}
	}
	return false
}

// Signed, short identifiers avoid leaking an API key into image URLs, QML,
// access logs, or browsers. Only server-issued photo URLs are usable.
func immichSignature(key, albumID, assetID, size string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(mac, albumID+"\x00"+assetID+"\x00"+size)
	return hex.EncodeToString(mac.Sum(nil))
}
func immichPhotoURL(cfg immichGalleryConfig, albumID, assetID, size string) string {
	return "/api/gallery/immich/image/" + url.PathEscape(albumID) + "/" + url.PathEscape(assetID) +
		"?size=" + url.QueryEscape(size) + "&sig=" + immichSignature(cfg.Key, albumID, assetID, size)
}

func (a *API) galleryImmichAlbums(ctx context.Context, videos bool) ([]galleryAlbum, error) {
	cfg, err := a.galleryImmichConfig()
	if err != nil {
		return nil, err
	}
	a.gallery.mu.Lock()
	failure, failedAt := a.gallery.immich.failure, a.gallery.immich.failedAt
	a.gallery.mu.Unlock()
	if failure != nil && time.Since(failedAt) < immichRetryAfter {
		return nil, failure
	}
	remote, err := a.immichAlbumList(ctx, cfg)
	if err != nil {
		if errors.Is(err, errImmichUnreachable) {
			a.gallery.mu.Lock()
			a.gallery.immich.failure, a.gallery.immich.failedAt = err, time.Now()
			a.gallery.mu.Unlock()
		}
		return nil, err
	}
	a.gallery.mu.Lock()
	a.gallery.immich.failure = nil
	a.gallery.mu.Unlock()
	selected := make([]immichAlbum, 0, len(remote))
	for _, album := range remote {
		if immichAllowed(cfg, album.ID) && gallerySafeName(album.ID) && album.AssetCount > 0 {
			selected = append(selected, album)
		}
	}
	// With videos every asset counts; without, photos are counted first.
	var counts map[string]int
	if !videos {
		counts = a.immichImageCounts(ctx, cfg, selected, false)
	}
	albums := make([]galleryAlbum, 0, len(selected))
	for _, album := range selected {
		images := counts[album.ID]
		if videos {
			images = album.AssetCount
		}
		if images <= 0 {
			continue // videos only
		}
		cover := ""
		if gallerySafeName(album.AlbumThumbnailAssetID) {
			// Immich's small "thumbnail" is WebP on current servers. Qt Quick
			// images on the DietPi runtime only support JPEG/PNG/GIF (no WebP
			// imageformats plugin), so request the JPEG "preview" instead.
			// The touchscreen scales the decoded image to its album-card size.
			cover = immichPhotoURL(cfg, album.ID, album.AlbumThumbnailAssetID, "preview")
		}
		albums = append(albums, galleryAlbum{
			Source: "immich", SourceName: "Immich", Name: album.AlbumName,
			ID: album.ID, Count: images, Cover: cover,
			Photos: []galleryPhoto{}, Paged: true,
			PhotosURL: "/api/gallery/immich/album/" + url.PathEscape(album.ID),
		})
	}
	return append(albums, a.immichSpecialAlbums(ctx, cfg, videos)...), nil
}

// immichImageCounts returns the number of photos (no videos) per album,
// cached per album until its asset count or update time changes. Counting
// runs in the background with its own deadline: what is not done when ctx
// ends shows Immich's asset count this time and the exact number the next.
func (a *API) immichImageCounts(ctx context.Context, cfg immichGalleryConfig, albums []immichAlbum, videos bool) map[string]int {
	counts := make(map[string]int, len(albums))
	type pending struct {
		album immichAlbum
		done  chan int
	}
	waiting := []pending{}
	a.gallery.mu.Lock()
	statsBlocked := !a.gallery.immich.noStatsAt.IsZero() && time.Since(a.gallery.immich.noStatsAt) < immichStatsRetryAfter
	if a.gallery.immich.counting == nil {
		a.gallery.immich.counting = map[string]bool{}
	}
	for _, album := range albums {
		cached, ok := a.gallery.immich.counts[album.ID]
		switch {
		case ok && cached.assets == album.AssetCount && cached.updated == album.UpdatedAt:
			counts[album.ID] = cached.images
		case a.gallery.immich.counting[album.ID]:
			counts[album.ID] = album.AssetCount // a count is still running
		default:
			a.gallery.immich.counting[album.ID] = true
			waiting = append(waiting, pending{album: album, done: make(chan int, 1)})
		}
	}
	a.gallery.mu.Unlock()
	limit := make(chan struct{}, 4)
	for _, p := range waiting {
		go func(p pending) {
			limit <- struct{}{}
			defer func() { <-limit }()
			p.done <- a.immichCountAlbum(cfg, p.album, statsBlocked, videos)
		}(p)
	}
	for _, p := range waiting {
		select {
		case images := <-p.done:
			if images < 0 {
				images = p.album.AssetCount
			}
			counts[p.album.ID] = images
		case <-ctx.Done():
			counts[p.album.ID] = p.album.AssetCount
		}
	}
	return counts
}

// immichCountAlbum counts an album's photos and caches the result (-1 when
// Immich could not tell). Search statistics need the asset.statistics
// permission; without it the photos are counted by paging through them.
func (a *API) immichCountAlbum(cfg immichGalleryConfig, album immichAlbum, statsBlocked, videos bool) int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	images, err := 0, errors.New("statistics not available")
	if album.Shared {
		if assets, ok := a.immichWholeAlbum(ctx, cfg, album.ID, true); ok {
			images, err = len(immichShown(assets, videos)), nil
		}
	}
	if err != nil && !statsBlocked {
		var stats struct {
			Total int `json:"total"`
		}
		payload := immichFilter(album.ID)
		if !videos {
			payload["type"] = "IMAGE"
		}
		err = immichCall(ctx, cfg, http.MethodPost, "/search/statistics", payload, &stats)
		images = stats.Total
		if err != nil && !errors.Is(err, errImmichUnreachable) {
			a.gallery.mu.Lock()
			a.gallery.immich.noStatsAt = time.Now()
			a.gallery.mu.Unlock()
		}
	}
	if err != nil && !errors.Is(err, errImmichUnreachable) {
		images, err = immichCountImages(ctx, cfg, album.ID, videos)
	}
	a.gallery.mu.Lock()
	defer a.gallery.mu.Unlock()
	delete(a.gallery.immich.counting, album.ID)
	if err != nil {
		return -1
	}
	if a.gallery.immich.counts == nil {
		a.gallery.immich.counts = map[string]immichImageCount{}
	}
	a.gallery.immich.counts[album.ID] = immichImageCount{
		assets: album.AssetCount, updated: album.UpdatedAt, images: images}
	return images
}

// immichCountImages pages through an album's photos (1000 per request, at
// most 20 000) with the permissions the gallery needs anyway.
func immichCountImages(ctx context.Context, cfg immichGalleryConfig, albumID string, videos bool) (int, error) {
	const size = 1000
	total := 0
	for page := 1; page <= 20; page++ {
		var result immichSearchResult
		payload := immichFilter(albumID)
		payload["page"], payload["size"] = page, size
		if !videos {
			payload["type"] = "IMAGE"
		}
		if err := immichCall(ctx, cfg, http.MethodPost, "/search/metadata", payload, &result); err != nil {
			return 0, err
		}
		for _, asset := range result.Assets.Items {
			if asset.Type == "IMAGE" || videos && asset.Type == "VIDEO" {
				total++
			}
		}
		if !immichHasMore(result.Assets.NextPage, len(result.Assets.Items), size) {
			break
		}
	}
	return total, nil
}

func (a *API) galleryImmichPage(ctx context.Context, id string, page, pageSize int, videos bool) (map[string]any, error) {
	cfg, err := a.galleryImmichConfig()
	if err != nil {
		return nil, err
	}
	if !gallerySafeName(id) || !immichAllowed(cfg, id) {
		return nil, errors.New("album not shared with this box")
	}
	var result immichSearchResult
	if id == immichMemoriesID {
		assets, err := a.immichMemories(ctx, cfg, time.Now())
		if err != nil {
			return nil, err
		}
		result = immichAssetPage(assets, page, pageSize, videos)
	} else if assets, ok := a.immichSharedAssets(ctx, cfg, id); ok {
		result = immichAssetPage(assets, page, pageSize, videos)
	} else {
		payload := immichFilter(id)
		payload["page"], payload["size"] = page, pageSize
		if !videos {
			payload["type"] = "IMAGE"
		}
		if err := immichCall(ctx, cfg, http.MethodPost, "/search/metadata", payload, &result); err != nil {
			return nil, err
		}
	}
	photos := make([]galleryPhoto, 0, len(result.Assets.Items))
	for _, asset := range result.Assets.Items {
		video := videos && asset.Type == "VIDEO"
		if !gallerySafeName(asset.ID) || asset.Type != "IMAGE" && !video {
			continue
		}
		title := asset.OriginalFileName
		if title == "" {
			title = "Foto"
		}
		item := galleryPhoto{Title: title, URL: immichPhotoURL(cfg, id, asset.ID, "preview")}
		if video {
			item.Video, item.Poster, item.URL = true, item.URL, immichPhotoURL(cfg, id, asset.ID, "video")
		}
		photos = append(photos, item)
	}
	return map[string]any{"photos": photos, "page": page,
		"has_more": immichHasMore(result.Assets.NextPage, len(result.Assets.Items), pageSize)}, nil
}

func (a *API) serveImmichPhoto(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.galleryImmichConfig()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	albumID, assetID, size := r.PathValue("album"), r.PathValue("asset"), r.URL.Query().Get("size")
	if !gallerySafeName(albumID) || !gallerySafeName(assetID) ||
		!immichAllowed(cfg, albumID) || (size != "preview" && size != "thumbnail" && size != "face" && (size != "video" || !a.galleryVideos())) ||
		!hmac.Equal([]byte(r.URL.Query().Get("sig")),
			[]byte(immichSignature(cfg.Key, albumID, assetID, size))) {
		http.NotFound(w, r)
		return
	}
	path := "/assets/" + url.PathEscape(assetID) + "/thumbnail?size=" + url.QueryEscape(size)
	switch size {
	case "video":
		path = "/assets/" + url.PathEscape(assetID) + "/video/playback"
	case "face":
		path = "/people/" + url.PathEscape(assetID) + "/thumbnail"
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, strings.TrimRight(cfg.URL, "/")+"/api"+path, nil)
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	request.Header.Set("x-api-key", cfg.Key)
	if size == "video" {
		streamGalleryVideo(w, r, request, http.DefaultTransport)
		return
	}
	if a.galleryKept(w, r) {
		return
	}
	response, err := immichClient().Do(request)
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("Immich preview unavailable"))
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		problem(w, http.StatusBadGateway, fmt.Errorf("Immich preview HTTP %d", response.StatusCode))
		return
	}
	contentType := strings.ToLower(strings.Split(response.Header.Get("Content-Type"), ";")[0])
	if contentType != "image/jpeg" && contentType != "image/png" && contentType != "image/webp" {
		problem(w, http.StatusBadGateway, errors.New("unexpected Immich preview format"))
		return
	}
	if contentType == "image/webp" {
		writeGalleryPicture(w, r, response.Body)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = io.Copy(w, io.LimitReader(response.Body, 16<<20))
}

func (a *API) registerGalleryImmichRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gallery/immich/album/{album}", a.galleryOrKept("immich", func(w http.ResponseWriter, r *http.Request) {
		page, size, ok := galleryPageParams(r)
		if !ok {
			problem(w, http.StatusBadRequest, errors.New("page too large"))
			return
		}
		result, err := a.galleryImmichPage(r.Context(), r.PathValue("album"), page, size, a.galleryWantsVideos(r))
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, result)
	}))
	mux.HandleFunc("GET /api/gallery/immich/image/{album}/{asset}", a.serveImmichPhoto)
	mux.HandleFunc("GET /api/admin/gallery/immich/albums", func(w http.ResponseWriter, r *http.Request) {
		cfg, err := a.galleryImmichConfig()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		albums, err := a.immichAlbumList(r.Context(), cfg)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		// People and memories need their own permissions; without them the
		// page says so and the albums work all the same.
		people, peopleErr := immichPeople(r.Context(), cfg)
		var memories []immichMemory
		memoriesErr := immichCall(r.Context(), cfg, http.MethodGet, "/memories?for="+time.Now().Format("2006-01-02"), nil, &memories)
		jsonResponse(w, http.StatusOK, map[string]any{"albums": albums, "people": people,
			"people_allowed": peopleErr == nil, "memories_allowed": immichStatus(memoriesErr) != http.StatusForbidden && immichStatus(memoriesErr) != http.StatusNotFound})
	})
	mux.HandleFunc("GET /api/admin/gallery/immich/status", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("settings unavailable"))
			return
		}
		_, configured, err := a.Store.LoadGalleryImmichKey()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"key_configured": configured})
	})
	mux.HandleFunc("PUT /api/admin/gallery/immich/key", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Store == nil {
			problem(w, 503, errors.New("settings unavailable"))
			return
		}
		var data struct {
			Key string `json:"key"`
		}
		if err := decode(w, r, &data); err != nil {
			problem(w, 400, err)
			return
		}
		if strings.TrimSpace(data.Key) == "" {
			problem(w, 400, errors.New("API key missing"))
			return
		}
		if err := a.Store.SaveGalleryImmichKey(data.Key); err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"key_configured": true})
	})
	mux.HandleFunc("DELETE /api/admin/gallery/immich/key", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Store == nil {
			problem(w, 503, errors.New("settings unavailable"))
			return
		}
		if err := a.Store.SaveGalleryImmichKey(""); err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"key_configured": false})
	})
	// Connection test validates the endpoint and credentials, without
	// enabling any albums or changing persistent settings.
	mux.HandleFunc("POST /api/admin/gallery/immich/test", func(w http.ResponseWriter, r *http.Request) {
		cfg, err := a.galleryImmichConfig()
		if err != nil {
			problem(w, 503, err)
			return
		}
		albums, err := a.immichAlbumList(r.Context(), cfg)
		if err != nil {
			problem(w, 503, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"connected": true, "albums": len(albums)})
	})
}
