package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

// Photos kept on the box: if the parents want it, a quiet background run
// copies the previews of the chosen online albums, up to a size they set. The
// box then shows those copies, also without the photo server or the internet.
//
// A copy is only ever handed out by the handler of its source, after that
// handler has checked the source, the album and the signature of the address.
const (
	galleryOfflineEvery    = 6 * time.Hour
	galleryOfflineDownTime = 2 * time.Minute
	galleryOfflineFailures = 5
)

// One picture at a time with a pause, so that music and the Wi-Fi of a small
// Pi do not notice. A variable only for the tests.
var galleryOfflinePause = time.Second

var galleryOfflineSizes = []int{0, 250, 500, 1000, 2000, 5000}

// galleryOnlineIDs are the services whose photos can be kept. Only these names
// become part of a path, never the text of an address.
var galleryOnlineIDs = []string{"immich", "nextcloud", "photoprism", "synology", "icloud"}

type galleryOfflineRuntime struct {
	mu      sync.Mutex
	round   int // counts the changes of the setting; a run of an older one ends
	running bool
	ranAt   time.Time
	down    map[string]time.Time
}

// galleryOnlineSource is a photo service that is switched on. print changes
// with its settings, so copies of a deselected album are not listed.
type galleryOnlineSource struct {
	id, print string
	list      func(ctx context.Context, videos bool) ([]galleryAlbum, error)
}

type galleryOnlineResult struct {
	albums []galleryAlbum
	err    error
}

type galleryKeptSource struct {
	Print  string         `json:"print"`
	Albums []galleryAlbum `json:"albums"`
}

func (a *API) galleryOnlineSources() []galleryOnlineSource {
	enabled, _ := a.gallerySettings()
	if !enabled {
		return nil
	}
	sources := []galleryOnlineSource{}
	add := func(id string, config any, list func(context.Context, bool) ([]galleryAlbum, error)) {
		sources = append(sources, galleryOnlineSource{id, immichSignature(fmt.Sprintf("%+v", config), "kept", id, ""), list})
	}
	if settings, _, err := a.Store.LoadBoxSettings(); err == nil && settings.Services.Gallery.ImmichEnabled {
		cfg, _ := a.galleryImmichConfig()
		add("immich", cfg, func(ctx context.Context, videos bool) ([]galleryAlbum, error) {
			albums, err := a.galleryImmichAlbums(ctx, videos)
			if err != nil {
				return nil, errors.New(immichWarning(err))
			}
			return albums, nil
		})
	}
	if login, active := a.nextcloudActive(); active {
		add("nextcloud", login, func(ctx context.Context, _ bool) ([]galleryAlbum, error) { return a.galleryNextcloudAlbums(ctx, login) })
	}
	if cfg, active := a.photoprismActive(); active {
		add("photoprism", cfg, func(ctx context.Context, _ bool) ([]galleryAlbum, error) { return a.galleryPhotoprismAlbums(ctx, cfg) })
	}
	if cfg, active := a.synologyActive(); active {
		add("synology", cfg, func(ctx context.Context, _ bool) ([]galleryAlbum, error) { return a.gallerySynologyAlbums(ctx, cfg) })
	}
	if cfg, active := a.icloudActive(); active {
		add("icloud", cfg, func(ctx context.Context, _ bool) ([]galleryAlbum, error) { return a.galleryICloudAlbums(ctx, cfg) })
	}
	return sources
}

// galleryStartOnline asks all services at once. The returned function collects
// their answers; a service that does not answer is replaced by its copies.
func (a *API) galleryStartOnline(ctx context.Context, videos bool) func() (albums []galleryAlbum, warnings []string, unavailable bool) {
	sources := a.galleryOnlineSources()
	results := make([]chan galleryOnlineResult, len(sources))
	for i, source := range sources {
		results[i] = make(chan galleryOnlineResult, 1)
		go func() {
			albums, err := source.list(ctx, videos)
			results[i] <- galleryOnlineResult{albums, err}
		}()
	}
	return func() (albums []galleryAlbum, warnings []string, unavailable bool) {
		for i, source := range sources {
			result := <-results[i]
			a.galleryMarkDown(source.id, result.err != nil)
			if result.err != nil {
				warnings = append(warnings, result.err.Error())
				kept := a.galleryKeptAlbums(source)
				unavailable = unavailable || len(kept) == 0
				for _, album := range kept {
					if !slices.ContainsFunc(result.albums, func(have galleryAlbum) bool { return have.PhotosURL == album.PhotosURL }) {
						result.albums = append(result.albums, album)
					}
				}
			}
			albums = append(albums, result.albums...)
		}
		return albums, warnings, unavailable
	}
}

func (a *API) galleryMarkDown(source string, down bool) {
	rt := &a.gallery.offline
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !down {
		delete(rt.down, source)
		return
	}
	if rt.down == nil {
		rt.down = map[string]time.Time{}
	}
	rt.down[source] = time.Now()
}

func (a *API) galleryOfflineDir() string {
	if a.NASIndexDir == "" {
		return ""
	}
	return filepath.Join(a.NASIndexDir, "gallery-offline")
}

// galleryOfflineLimit is what the copies may take, 0 while switched off.
func (a *API) galleryOfflineLimit() int64 {
	if a.Store == nil || a.galleryOfflineDir() == "" {
		return 0
	}
	setting, err := a.Store.LoadGalleryOffline()
	if err != nil {
		return 0
	}
	return int64(setting.MB) << 20
}

// galleryKeptPath says where the album or the picture behind an address of
// the gallery is kept: /api/gallery/<source>/<album|image>/<album>/...
func (a *API) galleryKeptPath(u *url.URL) (folder, name string) {
	part := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/api/gallery/"), "/")
	if len(part) < 3 {
		return "", ""
	}
	source := slices.Index(galleryOnlineIDs, part[0])
	if source < 0 {
		return "", ""
	}
	hash := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:16])
	}
	return filepath.Join(a.galleryOfflineDir(), galleryOnlineIDs[source], hash(part[2])), hash(u.EscapedPath() + "?" + u.Query().Encode())
}

func (a *API) galleryKeptFile(address string) (string, int64, bool) {
	u, err := url.Parse(address)
	if err != nil {
		return "", 0, false
	}
	folder, name := a.galleryKeptPath(u)
	if folder == "" {
		return "", 0, false
	}
	path := filepath.Join(folder, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return path, 0, false
	}
	return path, info.Size(), true
}

// galleryKept answers with the copy of a picture, if there is one. Handlers
// call it after their own checks.
func (a *API) galleryKept(w http.ResponseWriter, r *http.Request) bool {
	if a.galleryOfflineLimit() == 0 {
		return false
	}
	path, _, ok := a.galleryKeptFile(r.URL.String())
	if !ok {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil || !galleryWholePicture(data) {
		return false
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(data)
	return true
}

// galleryWholePicture tells a complete picture from one whose transfer broke.
func galleryWholePicture(data []byte) bool {
	switch http.DetectContentType(data) {
	case "image/jpeg":
		return bytes.Contains(data[max(0, len(data)-4096):], []byte{0xff, 0xd9})
	case "image/png":
		return bytes.Contains(data[max(0, len(data)-64):], []byte("IEND"))
	}
	return false
}

func galleryReadKept(path string, out any) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, out) == nil
}

// galleryKeptPhotos lists the pictures of an album that really are there.
func (a *API) galleryKeptPhotos(photosURL string) []galleryPhoto {
	u, err := url.Parse(photosURL)
	if err != nil {
		return nil
	}
	folder, _ := a.galleryKeptPath(u)
	var photos []galleryPhoto
	if folder == "" || !galleryReadKept(filepath.Join(folder, "list.json"), &photos) {
		return nil
	}
	return slices.DeleteFunc(photos, func(photo galleryPhoto) bool {
		_, _, ok := a.galleryKeptFile(photo.URL)
		return !ok
	})
}

func (a *API) galleryKeptAlbums(source galleryOnlineSource) []galleryAlbum {
	var kept galleryKeptSource
	if a.galleryOfflineLimit() == 0 || !galleryReadKept(filepath.Join(a.galleryOfflineDir(), source.id, "albums.json"), &kept) || kept.Print != source.print {
		return nil
	}
	albums := []galleryAlbum{}
	for _, album := range kept.Albums {
		photos := a.galleryKeptPhotos(album.PhotosURL)
		if len(photos) == 0 {
			continue
		}
		album.Count = len(photos)
		if _, _, ok := a.galleryKeptFile(album.Cover); !ok {
			album.Cover = photos[0].URL
		}
		albums = append(albums, album)
	}
	return albums
}

// galleryHeld holds an answer back until it is clear that it is needed.
type galleryHeld struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (h *galleryHeld) Header() http.Header { return h.header }
func (h *galleryHeld) WriteHeader(status int) {
	if h.status == 0 {
		h.status = status
	}
}
func (h *galleryHeld) Write(data []byte) (int, error) {
	h.WriteHeader(http.StatusOK)
	if h.body.Len()+len(data) > galleryPictureLimit {
		return 0, errors.New("answer too large")
	}
	return h.body.Write(data)
}

func galleryAsk(handler http.Handler, r *http.Request) *galleryHeld {
	held := &galleryHeld{header: http.Header{}}
	handler.ServeHTTP(held, r)
	held.WriteHeader(http.StatusOK)
	return held
}

// galleryOrKept serves the pages of an album, from the copies while its
// service does not answer.
func (a *API) galleryOrKept(source string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.galleryOfflineLimit() == 0 {
			handler(w, r)
			return
		}
		rt := &a.gallery.offline
		rt.mu.Lock()
		down := time.Since(rt.down[source]) < galleryOfflineDownTime
		rt.mu.Unlock()
		if down && a.serveKeptPage(w, r, source) {
			return
		}
		held := galleryAsk(handler, r)
		if held.status >= 500 && a.serveKeptPage(w, r, source) {
			return
		}
		for key, values := range held.header {
			w.Header()[key] = values
		}
		w.WriteHeader(held.status)
		_, _ = w.Write(held.body.Bytes())
	}
}

func (a *API) serveKeptPage(w http.ResponseWriter, r *http.Request, id string) bool {
	page, size, ok := galleryPageParams(r)
	sources := a.galleryOnlineSources()
	i := slices.IndexFunc(sources, func(source galleryOnlineSource) bool { return source.id == id })
	if !ok || i < 0 {
		return false
	}
	wanted, _ := a.galleryKeptPath(r.URL)
	for _, album := range a.galleryKeptAlbums(sources[i]) {
		u, err := url.Parse(album.PhotosURL)
		if err != nil {
			continue
		}
		if folder, _ := a.galleryKeptPath(u); folder != wanted {
			continue
		}
		photos := a.galleryKeptPhotos(album.PhotosURL)
		start, end := galleryPageBounds(page, size, len(photos))
		jsonResponse(w, http.StatusOK, map[string]any{"photos": photos[start:end], "page": page, "total": len(photos), "has_more": end < len(photos)})
		return true
	}
	return false
}

// galleryOfflineStart begins a run unless one is on its way or the last one
// was recent. now is for a changed setting.
func (a *API) galleryOfflineStart(now bool) {
	limit := a.galleryOfflineLimit()
	rt := &a.gallery.offline
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if limit == 0 || rt.running || !now && time.Since(rt.ranAt) < galleryOfflineEvery {
		return
	}
	rt.running = true
	round := rt.round
	go func() {
		a.galleryOfflineRun(limit, round)
		rt.mu.Lock()
		rt.running, rt.ranAt = false, time.Now()
		changed := rt.round != round
		rt.mu.Unlock()
		if changed {
			a.galleryOfflineStart(true)
		}
	}()
}

var errGalleryOfflineEnd = errors.New("gallery offline: setting changed")

// galleryOfflineChange runs a change of the copies, unless the setting was
// changed since the run began.
func (a *API) galleryOfflineChange(round int, change func() error) error {
	rt := &a.gallery.offline
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.round != round {
		return errGalleryOfflineEnd
	}
	return change()
}

func galleryWriteKept(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := ensureFreeSpace(filepath.Dir(path), uint64(len(data))); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// galleryRemoveOthers deletes what is in folder but not in keep.
func galleryRemoveOthers(folder string, keep map[string]bool) error {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, entry := range entries {
		if !keep[entry.Name()] {
			err = errors.Join(err, os.RemoveAll(filepath.Join(folder, entry.Name())))
		}
	}
	return err
}

func galleryFolderSize(folder string) (bytes int64, files int) {
	_ = filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			bytes += info.Size()
			if filepath.Ext(path) == "" {
				files++
			}
		}
		return nil
	})
	return bytes, files
}

func (a *API) galleryOfflineRun(limit int64, round int) {
	mux := http.NewServeMux()
	a.registerGalleryRoutes(mux)
	type answered struct {
		galleryOnlineSource
		albums []galleryAlbum
	}
	reached, active, left := []answered{}, map[string]bool{}, 0
	for _, source := range a.galleryOnlineSources() {
		active[source.id] = true
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		albums, err := source.list(ctx, false)
		cancel()
		a.galleryMarkDown(source.id, err != nil)
		if err != nil {
			continue // its copies stay as they are
		}
		reached = append(reached, answered{source, albums})
		left += len(albums)
	}
	var used int64
	if enabled, _ := a.gallerySettings(); !enabled {
		return
	}
	err := a.galleryOfflineChange(round, func() error { return galleryRemoveOthers(a.galleryOfflineDir(), active) })
	for id := range active {
		if !slices.ContainsFunc(reached, func(source answered) bool { return source.id == id }) {
			bytes, _ := galleryFolderSize(filepath.Join(a.galleryOfflineDir(), id))
			used += bytes
		}
	}
	for _, source := range reached {
		if err != nil {
			break
		}
		folder := filepath.Join(a.galleryOfflineDir(), source.id)
		keep := map[string]bool{"albums.json": true}
		for _, album := range source.albums {
			if u, parseErr := url.Parse(album.PhotosURL); parseErr == nil {
				albumFolder, _ := a.galleryKeptPath(u)
				keep[filepath.Base(albumFolder)] = true
			}
		}
		data, jsonErr := json.Marshal(galleryKeptSource{Print: source.print, Albums: source.albums})
		err = errors.Join(jsonErr, a.galleryOfflineChange(round, func() error {
			return errors.Join(galleryRemoveOthers(folder, keep), galleryWriteKept(filepath.Join(folder, "albums.json"), data))
		}))
		for _, album := range source.albums {
			if err != nil {
				break
			}
			// What one album does not need is left for the others.
			var bytes int64
			bytes, err = a.galleryOfflineAlbum(mux, album, (limit-used)/int64(left), round)
			used += bytes
			left--
		}
	}
	if err != nil && !errors.Is(err, errGalleryOfflineEnd) {
		log.Printf("gallery: photos not kept on the box: %v", err)
	}
}

func galleryRequest(ctx context.Context, address string) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
}

// galleryOfflineAlbum copies one album, its first pictures first, and removes
// copies that are no longer part of it.
func (a *API) galleryOfflineAlbum(mux http.Handler, album galleryAlbum, allowed int64, round int) (int64, error) {
	u, err := url.Parse(album.PhotosURL)
	if err != nil {
		return 0, nil
	}
	folder, _ := a.galleryKeptPath(u)
	if folder == "" {
		return 0, nil
	}
	ctx := context.Background()
	photos := []galleryPhoto{}
	for page := 1; len(photos) < galleryMaxPhotosPerAlbum; page++ {
		query := u.Query()
		query.Set("page", strconv.Itoa(page))
		query.Set("size", "200")
		request, err := galleryRequest(ctx, u.EscapedPath()+"?"+query.Encode())
		if err != nil {
			return 0, nil
		}
		held := galleryAsk(mux, request)
		var answer struct {
			Photos  []galleryPhoto `json:"photos"`
			HasMore bool           `json:"has_more"`
		}
		if held.status != http.StatusOK || json.Unmarshal(held.body.Bytes(), &answer) != nil {
			size, _ := galleryFolderSize(folder)
			return size, nil
		}
		photos = append(photos, answer.Photos...)
		if !answer.HasMore {
			break
		}
	}

	var used int64
	failures := 0
	keep := map[string]bool{"list.json": true}
	copied := func(address string) (bool, error) {
		path, size, ok := a.galleryKeptFile(address)
		if path == "" {
			return false, nil
		}
		if !ok {
			time.Sleep(galleryOfflinePause)
			requestCtx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			request, err := galleryRequest(requestCtx, address)
			if err != nil {
				return false, nil
			}
			held := galleryAsk(mux, request)
			if held.status != http.StatusOK || !galleryWholePicture(held.body.Bytes()) {
				failures++
				return false, nil
			}
			failures = 0
			size = int64(held.body.Len())
			if used+size > allowed {
				return false, nil
			}
			if err := a.galleryOfflineChange(round, func() error { return galleryWriteKept(path, held.body.Bytes()) }); err != nil {
				return false, err
			}
		}
		if used+size > allowed {
			return false, nil
		}
		used += size
		keep[filepath.Base(path)] = true
		return true, nil
	}
	if _, err := copied(album.Cover); err != nil {
		return used, err
	}
	kept := []galleryPhoto{}
	for _, photo := range photos {
		if photo.Video {
			continue
		}
		ok, err := copied(photo.URL)
		if err != nil {
			return used, err
		}
		if ok {
			kept = append(kept, photo)
		} else if failures == 0 {
			break // full
		} else if failures >= galleryOfflineFailures {
			size, _ := galleryFolderSize(folder)
			return size, nil // the service went away; try again next time
		}
	}
	data, err := json.Marshal(kept)
	if err != nil {
		return used, err
	}
	return used, a.galleryOfflineChange(round, func() error {
		return errors.Join(galleryWriteKept(filepath.Join(folder, "list.json"), data), galleryRemoveOthers(folder, keep))
	})
}

func (a *API) registerGalleryOfflineRoutes(mux *http.ServeMux) {
	var saving sync.Mutex
	answer := func(w http.ResponseWriter) {
		setting, err := a.Store.LoadGalleryOffline()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		bytes, files := galleryFolderSize(a.galleryOfflineDir())
		a.gallery.offline.mu.Lock()
		running := a.gallery.offline.running
		a.gallery.offline.mu.Unlock()
		jsonResponse(w, http.StatusOK, map[string]any{"mb": setting.MB, "sizes": galleryOfflineSizes, "bytes": bytes, "photos": files, "running": running})
	}
	mux.HandleFunc("GET /api/admin/gallery/offline", a.galleryAdmin(func(w http.ResponseWriter, _ *http.Request) { answer(w) }))
	mux.HandleFunc("PUT /api/admin/gallery/offline", a.galleryAdmin(func(w http.ResponseWriter, r *http.Request) {
		var in store.GalleryOffline
		if err := decode(w, r, &in); err != nil || !slices.Contains(galleryOfflineSizes, in.MB) || a.galleryOfflineDir() == "" {
			problem(w, http.StatusBadRequest, errors.New("invalid input"))
			return
		}
		saving.Lock()
		defer saving.Unlock()
		rt := &a.gallery.offline
		rt.mu.Lock()
		err := a.Store.SaveGalleryOffline(in)
		if err == nil {
			rt.round++
			if in.MB == 0 {
				err = os.RemoveAll(a.galleryOfflineDir())
			}
		}
		rt.mu.Unlock()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.galleryOfflineStart(true)
		answer(w)
	}))
}
