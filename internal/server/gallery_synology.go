package server

// Albums of Synology Photos, shown live like those of PhotoPrism. The calls
// follow MuPiBox Classic (MIT, Copyright MuPiBox.de), which tried them on DSM
// 7.3; Synology does not document them. Only pictures: the box could not play
// the clips as they lie on the NAS.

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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

const (
	synologyTimeout    = 12 * time.Second
	synologyRetryAfter = 30 * time.Second
	// DSM blocks an address after a few refused logins.
	synologyRefusedFor = 10 * time.Minute
	synologyAlbumsTTL  = 5 * time.Minute
	synologyMaxAlbums  = 300
)

var (
	errSynologyUnreachable = errors.New("Synology ist nicht erreichbar")
	errSynologyCertificate = errors.New("Synology: Zertifikat wird nicht vertraut")
	errSynologyLogin       = errors.New("Synology: Benutzername oder Passwort abgelehnt")
	errSynologyRight       = errors.New("Synology: Das Konto darf Synology Photos nicht benutzen")
	errSynologyFactor      = errors.New("Synology: Das Konto verlangt eine Anmeldung in zwei Schritten. Lege ein eigenes Konto ohne diese an")
	errSynologyBlocked     = errors.New("Synology: Die Adresse der Box ist nach zu vielen Fehlversuchen gesperrt")
	errSynologyExpired     = errors.New("Synology: Das Passwort ist abgelaufen")
	errSynologyMissing     = errors.New("Synology Photos antwortet unter dieser Adresse nicht")

	synologyID  = regexp.MustCompile(`^[0-9]{1,12}$`)
	synologyKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type synologyRuntime struct {
	login chan struct{} // one login at a time
	once  sync.Once

	mu        sync.Mutex
	key       string // of the login the rest belongs to
	sid       string
	refused   error
	refusedAt time.Time
	albums    []synologyAlbum
	albumsAt  time.Time
	failure   error
	failedAt  time.Time
}

type synologyThumb struct {
	CacheKey string `json:"cache_key"`
	UnitID   int64  `json:"unit_id"`
	XL       string `json:"xl"`
}

type synologyAlbum struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Count      int    `json:"item_count"`
	Passphrase string `json:"passphrase"`
	Additional struct {
		Thumbnail synologyThumb `json:"thumbnail"`
	} `json:"additional"`
	shared bool
}

type synologyItem struct {
	ID         int64  `json:"id"`
	Type       string `json:"type"`
	Filename   string `json:"filename"`
	Additional struct {
		Thumbnail synologyThumb `json:"thumbnail"`
	} `json:"additional"`
}

// cleanSynologyURL accepts the address of DSM, with its usual ports when none
// is given.
func cleanSynologyURL(raw string) (string, error) {
	invalid := errors.New("Synology address must be a http(s) address without credentials or path")
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, " \r\n\t\x00") {
		return "", invalid
	}
	// What the browser shows after signing in is not part of the address.
	u.Path, u.RawPath = "", ""
	if u.Port() == "" {
		u.Host += map[string]string{"https": ":5001", "http": ":5000"}[u.Scheme]
	}
	return u.String(), nil
}

func synologyLoginKey(cfg store.GallerySynology) string {
	sum := sha256.Sum256([]byte(cfg.URL + "\x00" + cfg.Account + "\x00" + cfg.Password + "\x00" + cfg.CertSHA256))
	return hex.EncodeToString(sum[:])
}

// synologyPost sends one request, always as a form: an address with a password
// or a session would end up in logs. Redirects are not followed; without https
// the NAS has to be in the home network.
func synologyPost(ctx context.Context, cfg store.GallerySynology, form url.Values) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/webapi/entry.cgi", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	transport := nextcloudSecure // the same rules for every photo server
	if request.URL.Scheme == "http" {
		transport = nextcloudPlain
	} else if cfg.CertSHA256 != "" {
		transport = nextcloudPinned(cfg.CertSHA256)
	}
	client := &http.Client{Timeout: synologyTimeout, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		switch {
		case certificateRefused(err):
			return nil, errSynologyCertificate
		case errors.Is(err, errNextcloudPlain):
			return nil, errors.New("Synology: ohne https nur im Heimnetz")
		}
		return nil, errSynologyUnreachable
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, errSynologyMissing
	}
	return response, nil
}

type synologyAnswer struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   struct {
		Code int `json:"code"`
	} `json:"error"`
}

func synologyDecode(response *http.Response) (synologyAnswer, error) {
	defer response.Body.Close()
	var answer synologyAnswer
	if json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&answer) != nil {
		return answer, errSynologyMissing
	}
	return answer, nil
}

func synologyLoginError(code int) error {
	switch code {
	case 402:
		return errSynologyRight
	case 403, 404, 406:
		return errSynologyFactor
	case 407:
		return errSynologyBlocked
	case 408, 409, 410:
		return errSynologyExpired
	case 400, 401:
		return errSynologyLogin
	}
	return errSynologyMissing
}

// synologySession returns the session, signing in when there is none or when
// old is the one DSM no longer knows.
func (a *API) synologySession(ctx context.Context, cfg store.GallerySynology, old string, again bool) (string, error) {
	rt := &a.gallery.synology
	rt.once.Do(func() { rt.login = make(chan struct{}, 1) })
	select {
	case rt.login <- struct{}{}:
		defer func() { <-rt.login }()
	case <-ctx.Done():
		return "", errSynologyUnreachable
	}
	key := synologyLoginKey(cfg)
	rt.mu.Lock()
	if rt.key != key {
		rt.key, rt.sid, rt.refused, rt.failure, rt.albums = key, "", nil, nil, nil
	}
	sid, refused, refusedAt := rt.sid, rt.refused, rt.refusedAt
	rt.mu.Unlock()
	if sid != "" && sid != old {
		return sid, nil
	}
	if !again && refused != nil && time.Since(refusedAt) < synologyRefusedFor {
		return "", refused
	}
	// "webui": DSM refuses the name of the app to accounts that may use it.
	response, err := synologyPost(ctx, cfg, url.Values{"api": {"SYNO.API.Auth"}, "version": {"7"}, "method": {"login"},
		"account": {cfg.Account}, "passwd": {cfg.Password}, "session": {"webui"}, "format": {"sid"}})
	if err != nil {
		return "", err
	}
	answer, err := synologyDecode(response)
	if err != nil {
		return "", err
	}
	var data struct {
		SID string `json:"sid"`
	}
	if answer.Success {
		_ = json.Unmarshal(answer.Data, &data)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if data.SID == "" {
		err = synologyLoginError(answer.Error.Code)
		if rt.key == key {
			rt.sid, rt.refused, rt.refusedAt = "", err, time.Now()
		}
		return "", err
	}
	if rt.key == key {
		rt.sid, rt.refused = data.SID, nil
	}
	return data.SID, nil
}

// synologyCall asks with a session, and once more with a new one when DSM has
// forgotten it. A picture comes back as it is, everything else decoded.
func (a *API) synologyCall(ctx context.Context, cfg store.GallerySynology, form url.Values) (*http.Response, json.RawMessage, error) {
	sid := ""
	for attempt := 0; ; attempt++ {
		var err error
		if sid, err = a.synologySession(ctx, cfg, sid, false); err != nil {
			return nil, nil, err
		}
		form.Set("_sid", sid)
		response, err := synologyPost(ctx, cfg, form)
		if err != nil {
			return nil, nil, err
		}
		if strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "image/") {
			return response, nil, nil
		}
		answer, err := synologyDecode(response)
		if err != nil {
			return nil, nil, err
		}
		if answer.Success {
			return nil, answer.Data, nil
		}
		switch answer.Error.Code {
		case 106, 107, 119: // timed out, signed in elsewhere, unknown
			if attempt == 0 {
				continue
			}
		case 105, 402:
			return nil, nil, errSynologyRight
		}
		return nil, nil, errSynologyMissing
	}
}

// synologyAlbums lists the albums of the account and those shared with it.
func (a *API) synologyAlbums(ctx context.Context, cfg store.GallerySynology, fresh bool) ([]synologyAlbum, error) {
	rt, key := &a.gallery.synology, synologyLoginKey(cfg)
	rt.mu.Lock()
	if !fresh && rt.key == key && rt.albums != nil && time.Since(rt.albumsAt) < synologyAlbumsTTL {
		defer rt.mu.Unlock()
		return rt.albums, nil
	}
	rt.mu.Unlock()
	all := []synologyAlbum{}
	seen := map[int64]bool{}
	for _, list := range []struct{ api, method string }{
		{"SYNO.Foto.Browse.Album", "list"}, {"SYNO.Foto.Sharing.Misc", "list_shared_with_me_album"}} {
		_, raw, err := a.synologyCall(ctx, cfg, url.Values{"api": {list.api}, "method": {list.method}, "version": {"2"},
			"offset": {"0"}, "limit": {strconv.Itoa(synologyMaxAlbums)}, "additional": {`["thumbnail"]`}})
		if err != nil {
			return nil, err
		}
		var data struct {
			List []synologyAlbum `json:"list"`
		}
		if json.Unmarshal(raw, &data) != nil {
			return nil, errSynologyMissing
		}
		for _, album := range data.List {
			if album.ID <= 0 || seen[album.ID] {
				continue
			}
			seen[album.ID] = true
			album.shared = list.method != "list"
			all = append(all, album)
		}
	}
	rt.mu.Lock()
	if rt.key == key {
		rt.albums, rt.albumsAt = all, time.Now()
	}
	rt.mu.Unlock()
	return all, nil
}

// synologyWhere names an album in a request: an own one by its number, a
// shared one by its passphrase.
func (a *API) synologyWhere(ctx context.Context, cfg store.GallerySynology, id string) (url.Values, error) {
	for _, fresh := range []bool{false, true} {
		albums, err := a.synologyAlbums(ctx, cfg, fresh)
		if err != nil {
			return nil, err
		}
		for _, album := range albums {
			if strconv.FormatInt(album.ID, 10) != id {
				continue
			}
			if album.shared && album.Passphrase != "" {
				return url.Values{"passphrase": {album.Passphrase}}, nil
			}
			return url.Values{"album_id": {id}}, nil
		}
	}
	return nil, errSynologyMissing
}

func (a *API) synologyActive() (store.GallerySynology, bool) {
	if a.Store == nil {
		return store.GallerySynology{}, false
	}
	cfg, err := a.Store.LoadGallerySynology()
	return cfg, err == nil && cfg.Enabled && cfg.URL != "" && cfg.Password != ""
}

func synologyPhotoURL(cfg store.GallerySynology, album string, thumb synologyThumb, size string) string {
	unit := strconv.FormatInt(thumb.UnitID, 10)
	return "/api/gallery/synology/image/" + album + "/" + unit + "/" + thumb.CacheKey + "?size=" + size +
		"&sig=" + immichSignature(cfg.Password, album, unit+"/"+thumb.CacheKey, size)
}

func synologyThumbUsable(thumb synologyThumb) bool {
	return thumb.UnitID > 0 && synologyKey.MatchString(thumb.CacheKey)
}

func (a *API) gallerySynologyAlbums(ctx context.Context, cfg store.GallerySynology) ([]galleryAlbum, error) {
	rt := &a.gallery.synology
	rt.mu.Lock()
	failure, failedAt := rt.failure, rt.failedAt
	if rt.key != synologyLoginKey(cfg) {
		failure = nil
	}
	rt.mu.Unlock()
	if failure != nil && time.Since(failedAt) < synologyRetryAfter {
		return nil, failure
	}
	remote, err := a.synologyAlbums(ctx, cfg, false)
	rt.mu.Lock()
	rt.failure, rt.failedAt = nil, time.Now()
	if errors.Is(err, errSynologyUnreachable) {
		rt.failure = err
	}
	rt.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []galleryAlbum{}
	for _, album := range remote {
		id := strconv.FormatInt(album.ID, 10)
		if !slices.Contains(cfg.Albums, id) || album.Count <= 0 {
			continue
		}
		cover := ""
		if synologyThumbUsable(album.Additional.Thumbnail) {
			cover = synologyPhotoURL(cfg, id, album.Additional.Thumbnail, "thumbnail")
		}
		out = append(out, galleryAlbum{Source: "synology", SourceName: "Synology Photos", Name: album.Name, ID: id,
			Count: album.Count, Cover: cover, Photos: []galleryPhoto{}, Paged: true, PhotosURL: "/api/gallery/synology/album/" + id})
	}
	return out, nil
}

func (a *API) gallerySynologyPage(ctx context.Context, cfg store.GallerySynology, album string, page, size int) (map[string]any, error) {
	form, err := a.synologyWhere(ctx, cfg, album)
	if err != nil {
		return nil, err
	}
	for key, value := range map[string]string{"api": "SYNO.Foto.Browse.Item", "method": "list", "version": "1",
		"offset": strconv.Itoa((page - 1) * size), "limit": strconv.Itoa(size), "additional": `["thumbnail"]`} {
		form.Set(key, value)
	}
	_, raw, err := a.synologyCall(ctx, cfg, form)
	if err != nil {
		return nil, err
	}
	var data struct {
		List []synologyItem `json:"list"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return nil, errSynologyMissing
	}
	photos := make([]galleryPhoto, 0, len(data.List))
	for _, item := range data.List {
		thumb := item.Additional.Thumbnail
		if thumb.UnitID == 0 {
			thumb.UnitID = item.ID
		}
		// "live" is a picture with a short clip; one without a preview yet
		// comes later.
		if item.Type != "photo" && item.Type != "live" || thumb.XL != "ready" || !synologyThumbUsable(thumb) {
			continue
		}
		title := item.Filename
		if title == "" {
			title = "Foto"
		}
		photos = append(photos, galleryPhoto{Title: title, URL: synologyPhotoURL(cfg, album, thumb, "preview")})
	}
	return map[string]any{"photos": photos, "page": page, "has_more": len(data.List) >= size}, nil
}

func (a *API) serveSynologyPhoto(w http.ResponseWriter, r *http.Request) {
	album, photo, version, size := r.PathValue("album"), r.PathValue("photo"), r.PathValue("version"), r.URL.Query().Get("size")
	wanted := map[string]string{"preview": "xl", "thumbnail": "sm"}[size]
	cfg, active := a.synologyActive()
	if !active || wanted == "" || !slices.Contains(cfg.Albums, album) || !synologyID.MatchString(photo) || !synologyKey.MatchString(version) ||
		!hmac.Equal([]byte(r.URL.Query().Get("sig")), []byte(immichSignature(cfg.Password, album, photo+"/"+version, size))) {
		http.NotFound(w, r)
		return
	}
	if a.galleryKept(w, r) {
		return
	}
	form, err := a.synologyWhere(r.Context(), cfg, album)
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("Synology preview unavailable"))
		return
	}
	form.Del("album_id") // a picture is asked for by its own number
	for key, value := range map[string]string{"api": "SYNO.Foto.Thumbnail", "method": "get", "version": "2", "mode": "download",
		"id": photo, "type": "unit", "size": wanted, "cache_key": version} {
		form.Set(key, value)
	}
	response, _, err := a.synologyCall(r.Context(), cfg, form)
	if err != nil || response == nil {
		problem(w, http.StatusBadGateway, errors.New("Synology preview unavailable"))
		return
	}
	defer response.Body.Close()
	writeGalleryPicture(w, r, response.Body)
}

type synologyInput struct {
	Enabled  bool     `json:"enabled"`
	URL      string   `json:"url"`
	Account  string   `json:"account"`
	Password string   `json:"password"`
	Albums   []string `json:"albums"`
	// CertSHA256 is sent once, when the parent trusts the certificate shown.
	CertSHA256 string `json:"cert_sha256"`
}

// saveSynology signs in before anything is stored. A password belongs to the
// address and the account it was given for.
func (a *API) saveSynology(ctx context.Context, in synologyInput) error {
	current, err := a.Store.LoadGallerySynology()
	if err != nil {
		return err
	}
	address, err := cleanSynologyURL(in.URL)
	if err != nil {
		return err
	}
	account := strings.TrimSpace(in.Account)
	if account == "" || len(account) > 200 {
		return errors.New("Synology user name is missing")
	}
	next := store.GallerySynology{Enabled: in.Enabled, URL: address, Account: account, Albums: []string{}}
	if address == current.URL {
		next.CertSHA256 = current.CertSHA256
	}
	moved := address != current.URL || account != current.Account
	if !moved {
		next.Password = current.Password
		if len(in.Albums) > synologyMaxAlbums {
			return errors.New("too many albums")
		}
		for _, id := range in.Albums {
			if !synologyID.MatchString(id) {
				return errors.New("invalid album")
			}
			next.Albums = append(next.Albums, id)
		}
	}
	if in.Password != "" {
		if len(in.Password) > 200 {
			return errors.New("Synology password is too long")
		}
		next.Password = in.Password
	}
	if next.Password == "" {
		return errors.New("Synology password is missing")
	}
	if in.CertSHA256 != "" {
		if !fingerprintPattern.MatchString(in.CertSHA256) {
			return errors.New("invalid certificate fingerprint")
		}
		next.CertSHA256 = in.CertSHA256
	}
	// Switching it off must work while the NAS is away.
	if next.Enabled || moved || next.Password != current.Password || next.CertSHA256 != current.CertSHA256 {
		// Asked by the parent: also shortly after a refused login.
		if _, err := a.synologySession(ctx, next, "", true); err != nil {
			return err
		}
		if _, err := a.synologyAlbums(ctx, next, true); err != nil {
			return err
		}
	}
	return a.Store.SaveGallerySynology(next)
}

func (a *API) registerGallerySynologyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gallery/synology/album/{album}", a.galleryOrKept("synology", func(w http.ResponseWriter, r *http.Request) {
		cfg, active := a.synologyActive()
		page, size, ok := galleryPageParams(r)
		album := r.PathValue("album")
		if !active || !ok || !slices.Contains(cfg.Albums, album) {
			http.NotFound(w, r)
			return
		}
		result, err := a.gallerySynologyPage(r.Context(), cfg, album, page, size)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, result)
	}))
	mux.HandleFunc("GET /api/gallery/synology/image/{album}/{photo}/{version}", a.serveSynologyPhoto)
	status := func(w http.ResponseWriter) {
		cfg, err := a.Store.LoadGallerySynology()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		configured := cfg.Password != ""
		cfg.Password = ""
		jsonResponse(w, http.StatusOK, map[string]any{"config": cfg, "password_configured": configured})
	}
	mux.HandleFunc("GET /api/admin/gallery/synology", a.galleryAdmin(func(w http.ResponseWriter, _ *http.Request) { status(w) }))
	mux.HandleFunc("PUT /api/admin/gallery/synology", a.galleryAdmin(func(w http.ResponseWriter, r *http.Request) {
		var in synologyInput
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid input"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*synologyTimeout)
		defer cancel()
		if err := a.saveSynology(ctx, in); err != nil {
			// A certificate of its own: show it, the parent decides.
			if errors.Is(err, errSynologyCertificate) {
				address, _ := cleanSynologyURL(in.URL)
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
	mux.HandleFunc("DELETE /api/admin/gallery/synology", a.galleryAdmin(func(w http.ResponseWriter, _ *http.Request) {
		if err := a.Store.SaveGallerySynology(store.GallerySynology{Albums: []string{}}); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		status(w)
	}))
	mux.HandleFunc("GET /api/admin/gallery/synology/albums", a.galleryAdmin(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := a.Store.LoadGallerySynology()
		if err != nil || cfg.URL == "" || cfg.Password == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("Synology is not configured"))
			return
		}
		albums, err := a.synologyAlbums(r.Context(), cfg, true)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		type choice struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Count  int    `json:"count"`
			Shared bool   `json:"shared"`
		}
		out := make([]choice, 0, len(albums))
		for _, album := range albums {
			out = append(out, choice{strconv.FormatInt(album.ID, 10), album.Name, album.Count, album.shared})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"albums": out})
	}))
}

// galleryAdmin guards the settings of a photo service.
func (a *API) galleryAdmin(handler http.HandlerFunc) http.HandlerFunc {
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
