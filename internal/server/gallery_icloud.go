package server

// Shared albums of iCloud, read the way Apple's own web page reads them for a
// visitor. The calls follow MuPiBox Classic (MIT, Copyright MuPiBox.de); Apple
// does not document them and may change them at any time. No Apple account: the
// link of an album with its public website switched on is all there is, and the
// owner's name in Apple's answers is never kept. Only pictures, in the JPEG
// versions Apple makes.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

const (
	icloudCloudKit   = "https://ckdatabasews.icloud.com"
	icloudContainer  = "/database/1/com.apple.photos.cloud/production"
	icloudTimeout    = 15 * time.Second
	icloudReadLimit  = 90 * time.Second
	icloudFreshFor   = 15 * time.Minute
	icloudRetryAfter = time.Minute
	icloudMaxAlbums  = 10
	icloudMaxPhotos  = 2000
	icloudMaxPages   = 60
)

var (
	errICloudUnreachable = errors.New("iCloud ist nicht erreichbar")
	errICloudLoading     = errors.New("iCloud: Die Alben werden noch geladen")
	errICloudGone        = errors.New("iCloud: Dieses Album gibt es nicht mehr oder seine öffentliche Website ist ausgeschaltet")
	errICloudChanged     = errors.New("iCloud antwortet anders als erwartet")
	errICloudOldLink     = errors.New("iCloud: Das ist ein Link der früheren Art. Teile das Album in der App „Fotos“ neu")
	errICloudLink        = errors.New("iCloud: Das ist kein Link zu einem geteilten Album")
	errICloudFull        = errors.New("iCloud: Mehr als zehn Alben sind nicht möglich")
	// The short-lived access of an album was refused before its time.
	errICloudAccess = errors.New("icloud access refused")

	icloudOldLink   = regexp.MustCompile(`(?i)^(?:https://)?(?:www\.)?icloud\.com/sharedalbum/#?B`)
	icloudLink      = regexp.MustCompile(`^(?i:(?:https://)?(?:photos\.|www\.)?icloud\.com/(?:photos/)?shared/album/)([A-Za-z0-9_-]{10,40})/?(?:[?#].*)?$`)
	icloudKey       = regexp.MustCompile(`^[A-Za-z0-9_-]{10,40}$`)
	icloudRef       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
	icloudPartition = regexp.MustCompile(`^https://[a-z0-9-]+\.icloud\.com(?::443)?$`)

	// Replaced in tests.
	icloudTransport http.RoundTripper = nextcloudSecure
)

type icloudRuntime struct {
	saving sync.Mutex // one change of the settings at a time
	mu     sync.Mutex
	albums map[string]*icloudAlbum // by key
}

// icloudAlbum is what is known of an album. A read replaces photos and refs as
// a whole, so they can be used without the lock.
type icloudAlbum struct {
	title    string
	photos   []icloudPhoto
	refs     map[string]icloudPhoto
	readAt   time.Time
	until    time.Time // when the first of Apple's addresses runs out
	err      error
	failedAt time.Time
	reading  chan struct{} // closed when the running read has ended
}

type icloudPhoto struct {
	ref, thumb, full string
	taken            float64
}

type icloudField struct {
	Value json.RawMessage `json:"value"`
}

type icloudRecord struct {
	Name    string                 `json:"recordName"`
	Type    string                 `json:"recordType"`
	Deleted bool                   `json:"deleted"`
	Fields  map[string]icloudField `json:"fields"`
}

func (r icloudRecord) number(field string) float64 {
	var v float64
	_ = json.Unmarshal(r.Fields[field].Value, &v)
	return v
}

func (r icloudRecord) text(field string) string {
	var v string
	_ = json.Unmarshal(r.Fields[field].Value, &v)
	return v
}

func (r icloudRecord) video() bool {
	kind := strings.ToLower(r.text("itemType"))
	return r.number("dataClassType") == 2 || strings.Contains(kind, "movie") || strings.Contains(kind, "video") || strings.Contains(kind, "mpeg-4")
}

// rendition returns the address of one of Apple's versions of a picture and
// when it runs out. "${f}" in it stands for a file name.
func (r icloudRecord) rendition(field string) (string, time.Time) {
	var v struct {
		URL string `json:"downloadURL"`
	}
	if json.Unmarshal(r.Fields[field].Value, &v) != nil {
		return "", time.Time{}
	}
	address := strings.ReplaceAll(v.URL, "${f}", "photo.jpg")
	u, err := url.Parse(address)
	if err != nil || !icloudPictureHost(u) {
		return "", time.Time{}
	}
	if seconds, err := strconv.ParseInt(u.Query().Get("e"), 10, 64); err == nil && seconds > 0 {
		return address, time.Unix(seconds, 0)
	}
	return address, time.Now().Add(30 * time.Minute)
}

func icloudPictureHost(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && (u.Port() == "" || u.Port() == "443") &&
		(strings.HasSuffix(host, ".icloud-content.com") || strings.HasSuffix(host, ".icloud.com"))
}

// icloudKeyOf reads the album's key from its link.
func icloudKeyOf(link string) (string, error) {
	link = strings.TrimSpace(link)
	if icloudOldLink.MatchString(link) {
		return "", errICloudOldLink
	}
	match := icloudLink.FindStringSubmatch(link)
	if match == nil {
		return "", errICloudLink
	}
	return match[1], nil
}

// icloudID names an album towards the display and the admin page.
func icloudID(key string) string {
	sum := sha256.Sum256([]byte("icloud-album\x00" + key))
	return hex.EncodeToString(sum[:12])
}

func icloudClient() *http.Client {
	return &http.Client{Timeout: icloudTimeout, Transport: icloudTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// icloudPost sends one question. Its address carries the key of the album, so
// no error may repeat it.
func icloudPost(ctx context.Context, address string, query url.Values, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return errICloudChanged
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address+"?"+query.Encode(), bytes.NewReader(raw))
	if err != nil {
		return errICloudChanged
	}
	request.Header.Set("Content-Type", "text/plain")
	response, err := icloudClient().Do(request)
	if err != nil {
		return errICloudUnreachable
	}
	defer response.Body.Close()
	switch code := response.StatusCode; {
	case code == http.StatusOK:
	case code == http.StatusNotFound || code == http.StatusGone:
		return errICloudGone
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return errICloudAccess
	case code == http.StatusTooManyRequests || code >= 500:
		return errICloudUnreachable
	default:
		return errICloudChanged
	}
	if json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(out) != nil {
		return errICloudChanged
	}
	return nil
}

type icloudAccess struct {
	zone             json.RawMessage
	partition, token string
	title            string
}

// icloudResolve asks Apple where the album is and for a short-lived access.
func icloudResolve(ctx context.Context, key string) (icloudAccess, error) {
	var answer struct {
		Results []struct {
			Error  string          `json:"serverErrorCode"`
			ZoneID json.RawMessage `json:"zoneID"`
			Access struct {
				Token     string `json:"token"`
				Partition string `json:"databasePartition"`
			} `json:"anonymousPublicAccess"`
			Share icloudRecord `json:"share"`
		} `json:"results"`
	}
	query := url.Values{"remapEnums": {"true"}, "getCurrentSyncToken": {"true"}, "sharing_url_key": {key}}
	body := map[string]any{"shortGUIDs": []any{map[string]string{"value": key}}}
	if err := icloudPost(ctx, icloudCloudKit+icloudContainer+"/public/records/resolve", query, body, &answer); err != nil {
		if errors.Is(err, errICloudAccess) {
			err = errICloudGone
		}
		return icloudAccess{}, err
	}
	if len(answer.Results) == 0 {
		return icloudAccess{}, errICloudChanged
	}
	result := answer.Results[0]
	switch result.Error {
	case "":
	case "NOT_FOUND", "ACCESS_DENIED", "ZONE_NOT_FOUND", "SHARE_NOT_FOUND":
		return icloudAccess{}, errICloudGone
	default:
		return icloudAccess{}, errICloudUnreachable
	}
	if len(result.ZoneID) == 0 || result.Access.Token == "" {
		return icloudAccess{}, errICloudGone // there, but no longer public
	}
	if !icloudPartition.MatchString(result.Access.Partition) {
		return icloudAccess{}, errICloudChanged
	}
	title := []rune(strings.TrimSpace(result.Share.text("cloudkit.title")))
	if len(title) > 80 {
		title = title[:80]
	}
	return icloudAccess{zone: result.ZoneID, partition: result.Access.Partition, token: result.Access.Token, title: string(title)}, nil
}

// icloudRecords reads everything the album holds.
func icloudRecords(ctx context.Context, key string, access icloudAccess) ([]icloudRecord, error) {
	query := url.Values{"remapEnums": {"true"}, "getCurrentSyncToken": {"true"}, "sharing_url_key": {key}, "publicAccessAuthToken": {access.token}}
	var all []icloudRecord
	next := ""
	for page := 0; page < icloudMaxPages && len(all) < 3*icloudMaxPhotos; page++ {
		zone := map[string]any{"zoneID": access.zone, "reverse": false}
		if next != "" {
			zone["syncToken"] = next
		}
		var answer struct {
			Zones []struct {
				Error   string          `json:"serverErrorCode"`
				Records *[]icloudRecord `json:"records"`
				Next    string          `json:"syncToken"`
				More    bool            `json:"moreComing"`
			} `json:"zones"`
		}
		if err := icloudPost(ctx, access.partition+icloudContainer+"/shared/changes/zone", query, map[string]any{"zones": []any{zone}}, &answer); err != nil {
			return nil, err
		}
		// An error of the zone is not an empty album.
		if len(answer.Zones) == 0 || answer.Zones[0].Error != "" || answer.Zones[0].Records == nil {
			if len(answer.Zones) > 0 && answer.Zones[0].Error == "ACCESS_DENIED" {
				return nil, errICloudAccess
			}
			return nil, errICloudChanged
		}
		all = append(all, *answer.Zones[0].Records...)
		if next = answer.Zones[0].Next; !answer.Zones[0].More || next == "" {
			break
		}
	}
	return all, nil
}

// icloudRead fetches an album as a whole.
func icloudRead(ctx context.Context, key string) (icloudAlbum, error) {
	var access icloudAccess
	var records []icloudRecord
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if access, err = icloudResolve(ctx, key); err != nil {
			return icloudAlbum{}, err
		}
		if records, err = icloudRecords(ctx, key, access); !errors.Is(err, errICloudAccess) {
			break
		}
	}
	if errors.Is(err, errICloudAccess) {
		err = errICloudUnreachable
	}
	if err != nil {
		return icloudAlbum{}, err
	}
	masters := map[string]icloudRecord{}
	for _, record := range records {
		if record.Type == "CPLMaster" && !record.Deleted {
			masters[record.Name] = record
		}
	}
	album := icloudAlbum{title: access.title, refs: map[string]icloudPhoto{}, readAt: time.Now(), until: time.Now().Add(time.Hour)}
	for _, asset := range records {
		if asset.Type != "CPLAsset" || asset.Deleted || !icloudRef.MatchString(asset.Name) || asset.number("isHidden") != 0 || asset.number("trashReason") != 0 {
			continue
		}
		var link struct {
			Name string `json:"recordName"`
		}
		_ = json.Unmarshal(asset.Fields["masterRef"].Value, &link)
		master, ok := masters[link.Name]
		if !ok || master.video() || len(album.photos) >= icloudMaxPhotos {
			continue
		}
		if _, twice := album.refs[asset.Name]; twice {
			continue
		}
		// The asset has versions of its own only after an edit.
		version := func(field string) string {
			address, until := asset.rendition(field)
			if address == "" {
				address, until = master.rendition(field)
			}
			if address != "" && until.Before(album.until) {
				album.until = until
			}
			return address
		}
		photo := icloudPhoto{ref: asset.Name, full: version("resJPEGMedRes"), taken: asset.number("assetDate")}
		if photo.full == "" {
			continue
		}
		if photo.thumb = version("resJPEGThumbRes"); photo.thumb == "" {
			photo.thumb = photo.full
		}
		album.photos = append(album.photos, photo)
		album.refs[photo.ref] = photo
	}
	slices.SortStableFunc(album.photos, func(x, y icloudPhoto) int { return cmp.Compare(x.taken, y.taken) })
	return album, nil
}

// icloudAlbumOf returns an album. What is known is used at once while a newer
// state is read; one read serves everybody who waits for it, and it goes on
// when they stop waiting.
func (a *API) icloudAlbumOf(ctx context.Context, key string, renew bool) (icloudAlbum, error) {
	rt := &a.gallery.icloud
	rt.mu.Lock()
	if rt.albums == nil {
		rt.albums = map[string]*icloudAlbum{}
	}
	album := rt.albums[key]
	if album == nil {
		album = &icloudAlbum{}
		rt.albums[key] = album
	}
	usable := !renew && album.refs != nil && time.Until(album.until) > 2*time.Minute
	fresh := usable && time.Since(album.readAt) < icloudFreshFor
	resting := album.err != nil && time.Since(album.failedAt) < icloudRetryAfter
	if album.reading == nil && !fresh && !resting {
		album.reading = make(chan struct{})
		go a.icloudRefresh(key, album)
	}
	known, reading := *album, album.reading
	rt.mu.Unlock()
	if usable {
		return known, nil
	}
	if reading == nil {
		return icloudAlbum{}, known.err
	}
	select {
	case <-reading:
	case <-ctx.Done():
		return icloudAlbum{}, errICloudLoading
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if album.err != nil {
		return icloudAlbum{}, album.err
	}
	return *album, nil
}

// Two albums at a time are enough for a Pi.
var icloudSlots = make(chan struct{}, 2)

func (a *API) icloudRefresh(key string, album *icloudAlbum) {
	icloudSlots <- struct{}{}
	defer func() { <-icloudSlots }()
	ctx, cancel := context.WithTimeout(context.Background(), icloudReadLimit)
	defer cancel()
	read, err := icloudRead(ctx, key)
	rt := &a.gallery.icloud
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if done := album.reading; err != nil {
		album.err, album.failedAt, album.reading = err, time.Now(), nil
		if errors.Is(err, errICloudGone) {
			album.photos, album.refs = nil, nil // no longer shared: not shown either
		}
		close(done)
	} else {
		*album = read
		close(done)
	}
}

func (a *API) icloudActive() (store.GalleryICloud, bool) {
	if a.Store == nil {
		return store.GalleryICloud{}, false
	}
	cfg, err := a.Store.LoadGalleryICloud()
	return cfg, err == nil && cfg.Enabled && len(cfg.Albums) > 0
}

// icloudByID finds the key of a chosen album.
func icloudByID(cfg store.GalleryICloud, id string) (string, bool) {
	for _, album := range cfg.Albums {
		if icloudID(album.Key) == id && icloudKey.MatchString(album.Key) {
			return album.Key, true
		}
	}
	return "", false
}

func icloudPhotoURL(key, ref, size string) string {
	id := icloudID(key)
	return "/api/gallery/icloud/image/" + id + "/" + ref + "?size=" + size + "&sig=" + immichSignature(key, id, ref, size)
}

func (a *API) galleryICloudAlbums(ctx context.Context, cfg store.GalleryICloud) ([]galleryAlbum, error) {
	type answer struct {
		album icloudAlbum
		err   error
	}
	answers := make([]answer, len(cfg.Albums))
	var wait sync.WaitGroup
	for i, chosen := range cfg.Albums {
		wait.Go(func() { answers[i].album, answers[i].err = a.icloudAlbumOf(ctx, chosen.Key, false) })
	}
	wait.Wait()
	out := []galleryAlbum{}
	var failure error
	for i, chosen := range cfg.Albums {
		album := answers[i].album
		if answers[i].err != nil {
			failure = answers[i].err
			continue
		}
		if len(album.photos) == 0 {
			continue
		}
		out = append(out, galleryAlbum{Source: "icloud", SourceName: "iCloud", Name: firstText(album.title, chosen.Title, "iCloud"),
			ID: icloudID(chosen.Key), Count: len(album.photos), Cover: icloudPhotoURL(chosen.Key, album.photos[0].ref, "thumbnail"),
			Photos: []galleryPhoto{}, Paged: true, PhotosURL: "/api/gallery/icloud/album/" + icloudID(chosen.Key)})
	}
	return out, failure // some albums can be there while others are not
}

func (a *API) serveICloudPhoto(w http.ResponseWriter, r *http.Request) {
	id, ref, size := r.PathValue("album"), r.PathValue("photo"), r.URL.Query().Get("size")
	cfg, active := a.icloudActive()
	key, known := icloudByID(cfg, id)
	if !active || !known || size != "preview" && size != "thumbnail" || !icloudRef.MatchString(ref) ||
		!hmac.Equal([]byte(r.URL.Query().Get("sig")), []byte(immichSignature(key, id, ref, size))) {
		http.NotFound(w, r)
		return
	}
	if a.galleryKept(w, r) {
		return
	}
	// Apple's addresses last about an hour; one refused early is read anew.
	for _, renew := range []bool{false, true} {
		album, err := a.icloudAlbumOf(r.Context(), key, renew)
		if err != nil {
			break
		}
		photo, ok := album.refs[ref]
		if !ok {
			http.NotFound(w, r)
			return
		}
		address := photo.full
		if size == "thumbnail" {
			address = photo.thumb
		}
		request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, address, nil)
		if err != nil {
			break
		}
		response, err := icloudClient().Do(request)
		if err != nil {
			break
		}
		if response.StatusCode == http.StatusOK {
			defer response.Body.Close()
			writeGalleryPicture(w, r, response.Body)
			return
		}
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden && response.StatusCode != http.StatusGone {
			break
		}
	}
	problem(w, http.StatusBadGateway, errors.New("iCloud preview unavailable"))
}

// addICloudAlbum reads the album before it is stored.
func (a *API) addICloudAlbum(ctx context.Context, link string) error {
	key, err := icloudKeyOf(link)
	if err != nil {
		return err
	}
	// Asked by the parent: also shortly after a failure.
	rt := &a.gallery.icloud
	rt.mu.Lock()
	if known := rt.albums[key]; known != nil {
		known.failedAt = time.Time{}
	}
	rt.mu.Unlock()
	album, err := a.icloudAlbumOf(ctx, key, true)
	if err != nil {
		return err
	}
	return a.changeICloud(func(cfg *store.GalleryICloud) error {
		if _, known := icloudByID(*cfg, icloudID(key)); known {
			return nil
		}
		if len(cfg.Albums) >= icloudMaxAlbums {
			return errICloudFull
		}
		cfg.Albums = append(cfg.Albums, store.GalleryICloudAlbum{Key: key, Title: album.title})
		return nil
	})
}

func (a *API) changeICloud(change func(*store.GalleryICloud) error) error {
	rt := &a.gallery.icloud
	rt.saving.Lock()
	defer rt.saving.Unlock()
	cfg, err := a.Store.LoadGalleryICloud()
	if err != nil {
		return err
	}
	if err := change(&cfg); err != nil {
		return err
	}
	return a.Store.SaveGalleryICloud(cfg)
}

func (a *API) registerGalleryICloudRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gallery/icloud/album/{album}", a.galleryOrKept("icloud", func(w http.ResponseWriter, r *http.Request) {
		cfg, active := a.icloudActive()
		page, size, ok := galleryPageParams(r)
		key, known := icloudByID(cfg, r.PathValue("album"))
		if !active || !ok || !known {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), icloudTimeout)
		defer cancel()
		album, err := a.icloudAlbumOf(ctx, key, false)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		from := min((page-1)*size, len(album.photos))
		to := min(from+size, len(album.photos))
		photos := make([]galleryPhoto, 0, to-from)
		for _, photo := range album.photos[from:to] {
			photos = append(photos, galleryPhoto{Title: "Foto", URL: icloudPhotoURL(key, photo.ref, "preview")})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"photos": photos, "page": page, "has_more": to < len(album.photos)})
	}))
	mux.HandleFunc("GET /api/gallery/icloud/image/{album}/{photo}", a.serveICloudPhoto)
	answer := func(w http.ResponseWriter, err error) {
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		cfg, err := a.Store.LoadGalleryICloud()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		type listed struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		albums := []listed{}
		for _, album := range cfg.Albums {
			albums = append(albums, listed{icloudID(album.Key), album.Title})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"enabled": cfg.Enabled, "albums": albums})
	}
	mux.HandleFunc("GET /api/admin/gallery/icloud", a.galleryAdmin(func(w http.ResponseWriter, _ *http.Request) { answer(w, nil) }))
	mux.HandleFunc("PUT /api/admin/gallery/icloud", a.galleryAdmin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid input"))
			return
		}
		answer(w, a.changeICloud(func(cfg *store.GalleryICloud) error { cfg.Enabled = in.Enabled; return nil }))
	}))
	mux.HandleFunc("POST /api/admin/gallery/icloud/albums", a.galleryAdmin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Link string `json:"link"`
		}
		if err := decode(w, r, &in); err != nil || len(in.Link) > 300 {
			problem(w, http.StatusBadRequest, errors.New("invalid input"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), icloudReadLimit/2)
		defer cancel()
		answer(w, a.addICloudAlbum(ctx, in.Link))
	}))
	mux.HandleFunc("DELETE /api/admin/gallery/icloud/albums/{album}", a.galleryAdmin(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("album")
		answer(w, a.changeICloud(func(cfg *store.GalleryICloud) error {
			cfg.Albums = slices.DeleteFunc(cfg.Albums, func(album store.GalleryICloudAlbum) bool {
				if icloudID(album.Key) != id {
					return false
				}
				a.gallery.icloud.mu.Lock()
				delete(a.gallery.icloud.albums, album.Key)
				a.gallery.icloud.mu.Unlock()
				return true
			})
			return nil
		}))
	}))
}
