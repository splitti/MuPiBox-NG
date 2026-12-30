package server

// Albums of the Nextcloud app "Photos", own and shared ones, shown live: the
// box keeps no copies and lists no videos.

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mupibox/internal/store"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	nextcloudTimeout    = 12 * time.Second
	nextcloudRetryAfter = 30 * time.Second
	nextcloudAlbumsTTL  = time.Minute
	nextcloudPhotosTTL  = 2 * time.Minute
	nextcloudMaxAlbums  = 300
	nextcloudMaxPhotos  = 5000
	nextcloudMaxCached  = 4
	nextcloudMaxAnswer  = 32 << 20
)

var (
	errNextcloudUnreachable = errors.New("Nextcloud ist nicht erreichbar")
	errNextcloudCertificate = errors.New("Nextcloud: Zertifikat wird nicht vertraut")
	errNextcloudLogin       = errors.New("Nextcloud: Anmeldung abgelehnt")
	errNextcloudMissing     = errors.New("Nextcloud: nicht gefunden (ist die App Fotos eingeschaltet?)")
)

var errNextcloudPlain = errors.New("Nextcloud: ohne https nur im Heimnetz")

// nextcloudPlainAllowed limits unencrypted requests, which carry the password,
// to the home network. Replaced by tests that run a local fake server.
var nextcloudPlainAllowed = func(ip netip.Addr) bool { return ip.Unmap().IsPrivate() }

// The address is checked when the connection is made, so a name cannot point
// somewhere else afterwards.
func nextcloudTransport(plain bool) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if plain {
		dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			target, err := netip.ParseAddrPort(address)
			if err != nil || !nextcloudPlainAllowed(target.Addr()) {
				return errNextcloudPlain
			}
			return nil
		}}
		transport.DialContext = dialer.DialContext
	}
	return transport
}

var nextcloudSecure, nextcloudPlain = nextcloudTransport(false), nextcloudTransport(true)

var nextcloudPinnedCache sync.Map // fingerprint -> *http.Transport

func nextcloudPinned(fingerprint string) *http.Transport {
	if kept, ok := nextcloudPinnedCache.Load(fingerprint); ok {
		return kept.(*http.Transport)
	}
	transport := nextcloudTransport(false)
	transport.TLSClientConfig = pinnedTLS(fingerprint)
	kept, _ := nextcloudPinnedCache.LoadOrStore(fingerprint, transport)
	return kept.(*http.Transport)
}

type nextcloudLogin struct {
	store.GalleryNextcloud
	password string
}

type nextcloudAlbum struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Shared bool   `json:"shared"`
	Count  int    `json:"count"`
	path   string // "albums/<name>/", escaped
	cover  string
}

type nextcloudPhoto struct {
	id, title string
	taken     int64
}

// nextcloudRuntime caches what was listed; a PROPFIND always returns a whole
// album, so pages are cut from the cached list.
type nextcloudRuntime struct {
	mu       sync.Mutex
	key      string
	albums   []nextcloudAlbum
	albumsAt time.Time
	failure  error
	failedAt time.Time
	photos   map[string]nextcloudPhotoList
}

type nextcloudPhotoList struct {
	items []nextcloudPhoto
	at    time.Time
}

// cleanNextcloudURL accepts the address as typed into a browser, with the
// sub-folder many installations use.
func cleanNextcloudURL(raw string) (string, error) {
	invalid := errors.New("Nextcloud address must be a http(s) address without credentials or query")
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, " \r\n\t\x00") {
		return "", invalid
	}
	clean := strings.TrimSuffix(path.Clean("/"+u.Path), "/")
	clean = strings.TrimSuffix(clean, "/index.php")
	u.Path, u.RawPath = clean, ""
	return u.String(), nil
}

// nextcloudDo sends one signed-in request. Redirects are not followed, so the
// password only reaches the address the parent typed.
func nextcloudDo(ctx context.Context, login nextcloudLogin, method, requestPath, body string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, login.URL+requestPath, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.SetBasicAuth(login.Account, login.password)
	request.Header.Set("OCS-APIRequest", "true")
	if method == "PROPFIND" {
		request.Header.Set("Depth", "1")
		request.Header.Set("Content-Type", "application/xml")
	}
	transport := nextcloudSecure
	if request.URL.Scheme == "http" {
		transport = nextcloudPlain
	} else if login.CertSHA256 != "" {
		transport = nextcloudPinned(login.CertSHA256)
	}
	client := &http.Client{Timeout: nextcloudTimeout, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		if certificateRefused(err) {
			return nil, errNextcloudCertificate
		}
		if errors.Is(err, errNextcloudPlain) {
			return nil, errNextcloudPlain
		}
		return nil, errNextcloudUnreachable
	}
	switch {
	case response.StatusCode == http.StatusOK || response.StatusCode == http.StatusMultiStatus:
		return response, nil
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		err = errNextcloudLogin
	case response.StatusCode == http.StatusNotFound:
		err = errNextcloudMissing
	default:
		err = fmt.Errorf("Nextcloud HTTP %d", response.StatusCode)
	}
	response.Body.Close()
	return nil, err
}

func nextcloudUserID(ctx context.Context, login nextcloudLogin) (string, error) {
	response, err := nextcloudDo(ctx, login, http.MethodGet, "/ocs/v2.php/cloud/user?format=json", "")
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	var answer struct {
		OCS struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		} `json:"ocs"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&answer) != nil ||
		answer.OCS.Data.ID == "" || answer.OCS.Data.ID == "." || answer.OCS.Data.ID == ".." {
		return "", errors.New("Nextcloud: keine Nextcloud unter dieser Adresse")
	}
	return answer.OCS.Data.ID, nil
}

type davResponse struct {
	Href     string `xml:"DAV: href"`
	PropStat []struct {
		Status string `xml:"DAV: status"`
		Prop   struct {
			Items      string `xml:"http://nextcloud.org/ns nbItems"`
			LastPhoto  string `xml:"http://nextcloud.org/ns last-photo"`
			HasPreview string `xml:"http://nextcloud.org/ns has-preview"`
			Taken      string `xml:"http://nextcloud.org/ns metadata-photos-original_date_time"`
			FileID     string `xml:"http://owncloud.org/ns fileid"`
			Type       string `xml:"DAV: getcontenttype"`
		} `xml:"DAV: prop"`
	} `xml:"DAV: propstat"`
}

const (
	davNamespaces   = `xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns"`
	nextcloudAlbumQ = `<?xml version="1.0"?><d:propfind ` + davNamespaces + `><d:prop><nc:nbItems/><nc:last-photo/></d:prop></d:propfind>`
	nextcloudPhotoQ = `<?xml version="1.0"?><d:propfind ` + davNamespaces + `><d:prop><oc:fileid/><d:getcontenttype/><nc:has-preview/><nc:metadata-photos-original_date_time/></d:prop></d:propfind>`
)

// nextcloudList reads a PROPFIND answer element by element.
func nextcloudList(ctx context.Context, login nextcloudLogin, folder, query string, each func(davResponse) bool) error {
	response, err := nextcloudDo(ctx, login, "PROPFIND", "/remote.php/dav/photos/"+url.PathEscape(login.UserID)+"/"+folder, query)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	decoder := xml.NewDecoder(io.LimitReader(response.Body, nextcloudMaxAnswer))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.New("Nextcloud: Antwort nicht lesbar")
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "response" || start.Name.Space != "DAV:" {
			continue
		}
		var item davResponse
		if err := decoder.DecodeElement(&item, &start); err != nil {
			return errors.New("Nextcloud: Antwort nicht lesbar")
		}
		if !each(item) {
			return nil
		}
	}
}

func nextcloudFileID(v string) bool {
	n, err := strconv.ParseUint(v, 10, 63)
	return err == nil && n > 0
}

func nextcloudAlbumsOf(ctx context.Context, login nextcloudLogin) ([]nextcloudAlbum, error) {
	out := []nextcloudAlbum{}
	for _, kind := range []string{"albums", "sharedalbums"} {
		err := nextcloudList(ctx, login, kind+"/", nextcloudAlbumQ, func(item davResponse) bool {
			// The folder itself is listed too; it is named like the kind.
			parts := strings.Split(strings.TrimSuffix(item.Href, "/"), "/")
			if len(parts) < 2 || parts[len(parts)-2] != kind {
				return true
			}
			name, err := url.PathUnescape(parts[len(parts)-1])
			if err != nil || name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
				return true
			}
			sum := sha1.Sum([]byte(kind + "/" + name))
			album := nextcloudAlbum{ID: hex.EncodeToString(sum[:]), Name: name, Shared: kind == "sharedalbums",
				path: kind + "/" + url.PathEscape(name) + "/"}
			for _, stat := range item.PropStat {
				if !strings.Contains(stat.Status, " 200 ") {
					continue
				}
				album.Count, _ = strconv.Atoi(stat.Prop.Items)
				if nextcloudFileID(stat.Prop.LastPhoto) {
					album.cover = stat.Prop.LastPhoto
				}
			}
			out = append(out, album)
			return len(out) < nextcloudMaxAlbums
		})
		// Older servers have no shared albums.
		if err != nil && !(kind == "sharedalbums" && errors.Is(err, errNextcloudMissing)) {
			return nil, err
		}
	}
	return out, nil
}

// nextcloudKey changes with the login, so nothing cached outlives it.
func nextcloudKey(login nextcloudLogin) string {
	sum := sha256.Sum256([]byte(login.URL + "\x00" + login.Account + "\x00" + login.password))
	return hex.EncodeToString(sum[:])
}

func (a *API) nextcloudAlbums(ctx context.Context, login nextcloudLogin) ([]nextcloudAlbum, error) {
	rt, key := &a.gallery.nextcloud, nextcloudKey(login)
	rt.mu.Lock()
	if rt.key != key {
		rt.key, rt.albums, rt.albumsAt, rt.failure, rt.photos = key, nil, time.Time{}, nil, nil
	}
	if rt.failure != nil && time.Since(rt.failedAt) < nextcloudRetryAfter {
		defer rt.mu.Unlock()
		return nil, rt.failure
	}
	if time.Since(rt.albumsAt) < nextcloudAlbumsTTL {
		defer rt.mu.Unlock()
		return rt.albums, nil
	}
	rt.mu.Unlock()
	albums, err := nextcloudAlbumsOf(ctx, login)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.key != key {
		return albums, err
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		// The page was left; that says nothing about the server.
		return nil, context.Canceled
	}
	if err != nil {
		// A rejected login is not retried at once either: Nextcloud slows
		// down and finally blocks addresses that keep failing.
		rt.failure, rt.failedAt = err, time.Now()
		return nil, err
	}
	rt.albums, rt.albumsAt, rt.failure = albums, time.Now(), nil
	return albums, nil
}

func (a *API) nextcloudPhotos(ctx context.Context, login nextcloudLogin, id string) ([]nextcloudPhoto, error) {
	if !slices.Contains(login.Albums, id) {
		return nil, errors.New("album not shared with this box")
	}
	albums, err := a.nextcloudAlbums(ctx, login)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(albums, func(x nextcloudAlbum) bool { return x.ID == id })
	if index < 0 {
		return nil, errNextcloudMissing
	}
	rt, key := &a.gallery.nextcloud, nextcloudKey(login)
	rt.mu.Lock()
	cached, ok := rt.photos[id]
	rt.mu.Unlock()
	if ok && time.Since(cached.at) < nextcloudPhotosTTL {
		return cached.items, nil
	}
	items := []nextcloudPhoto{}
	err = nextcloudList(ctx, login, albums[index].path, nextcloudPhotoQ, func(item davResponse) bool {
		for _, stat := range item.PropStat {
			p := stat.Prop
			// Without a preview there is nothing the display could load quickly.
			if !strings.Contains(stat.Status, " 200 ") || !nextcloudFileID(p.FileID) ||
				!strings.HasPrefix(p.Type, "image/") || p.HasPreview != "true" {
				continue
			}
			title, err := url.PathUnescape(path.Base(item.Href))
			if err != nil {
				title = "Foto"
			}
			// Nextcloud puts the file id in front of the name.
			title = strings.TrimPrefix(title, p.FileID+"-")
			taken, _ := strconv.ParseInt(p.Taken, 10, 64)
			items = append(items, nextcloudPhoto{id: p.FileID, title: title, taken: taken})
		}
		return len(items) < nextcloudMaxPhotos
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].taken != items[j].taken {
			return items[i].taken < items[j].taken
		}
		return items[i].title < items[j].title
	})
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.key == key {
		if rt.photos == nil || len(rt.photos) >= nextcloudMaxCached {
			rt.photos = map[string]nextcloudPhotoList{}
		}
		rt.photos[id] = nextcloudPhotoList{items: items, at: time.Now()}
	}
	return items, nil
}

// nextcloudSignature makes image URLs that only the box can issue. The key is
// new with every start and unrelated to the password.
func (a *API) nextcloudSignature(album, file, size string) string {
	mac := hmac.New(sha256.New, []byte(a.localStreamKey()))
	_, _ = io.WriteString(mac, "nextcloud\x00"+album+"\x00"+file+"\x00"+size)
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *API) nextcloudPhotoURL(album, file, size string) string {
	return "/api/gallery/nextcloud/image/" + album + "/" + file + "?size=" + size + "&sig=" + a.nextcloudSignature(album, file, size)
}

func (a *API) nextcloudStored() (nextcloudLogin, error) {
	if a.Store == nil {
		return nextcloudLogin{}, errors.New("settings unavailable")
	}
	config, err := a.Store.LoadGalleryNextcloud()
	if err != nil {
		return nextcloudLogin{}, err
	}
	password, err := a.Store.LoadGalleryNextcloudPassword()
	return nextcloudLogin{GalleryNextcloud: config, password: password}, err
}

// nextcloudActive is the login while the gallery shows Nextcloud.
func (a *API) nextcloudActive() (nextcloudLogin, bool) {
	enabled, _ := a.gallerySettings()
	login, err := a.nextcloudStored()
	return login, err == nil && enabled && login.Enabled && login.URL != "" && login.password != ""
}

func (a *API) galleryNextcloudAlbums(ctx context.Context, login nextcloudLogin) ([]galleryAlbum, error) {
	out := []galleryAlbum{}
	if len(login.Albums) == 0 {
		return out, nil
	}
	albums, err := a.nextcloudAlbums(ctx, login)
	if err != nil {
		return nil, err
	}
	rt := &a.gallery.nextcloud
	for _, album := range albums {
		if !slices.Contains(login.Albums, album.ID) {
			continue
		}
		count, cover := album.Count, album.cover
		// Nextcloud's number includes videos; once listed, the photos count.
		rt.mu.Lock()
		if list, ok := rt.photos[album.ID]; ok {
			count = len(list.items)
			if count > 0 {
				cover = list.items[0].id
			}
		}
		rt.mu.Unlock()
		if count <= 0 {
			continue
		}
		if cover != "" {
			cover = a.nextcloudPhotoURL(album.ID, cover, "thumbnail")
		}
		out = append(out, galleryAlbum{Source: "nextcloud", SourceName: "Nextcloud", Name: album.Name,
			ID: album.ID, Count: count, Cover: cover, Photos: []galleryPhoto{}, Paged: true,
			PhotosURL: "/api/gallery/nextcloud/album/" + album.ID})
	}
	return out, nil
}

func (a *API) serveNextcloudPhoto(w http.ResponseWriter, r *http.Request) {
	album, file, size := r.PathValue("album"), r.PathValue("file"), r.URL.Query().Get("size")
	pixels := map[string]string{"preview": "1280", "thumbnail": "384"}[size]
	login, active := a.nextcloudActive()
	if !active || pixels == "" || a.localStreamKey() == "" || !nextcloudFileID(file) || !slices.Contains(login.Albums, album) ||
		!hmac.Equal([]byte(r.URL.Query().Get("sig")), []byte(a.nextcloudSignature(album, file, size))) {
		http.NotFound(w, r)
		return
	}
	if a.galleryKept(w, r) {
		return
	}
	response, err := nextcloudDo(r.Context(), login, http.MethodGet, "/index.php/apps/photos/api/v1/preview/"+file+"?x="+pixels+"&y="+pixels, "")
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("Nextcloud preview unavailable"))
		return
	}
	defer response.Body.Close()
	// The display cannot show WebP.
	contentType := strings.ToLower(strings.Split(response.Header.Get("Content-Type"), ";")[0])
	if contentType == "image/webp" {
		writeGalleryPicture(w, r, response.Body)
		return
	}
	if contentType != "image/jpeg" && contentType != "image/png" {
		problem(w, http.StatusBadGateway, errors.New("unexpected Nextcloud preview format"))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = io.Copy(w, io.LimitReader(response.Body, 16<<20))
}

type nextcloudInput struct {
	Enabled  bool     `json:"enabled"`
	URL      string   `json:"url"`
	Account  string   `json:"account"`
	Password string   `json:"password"`
	Albums   []string `json:"albums"`
	// CertSHA256 is sent once, when the parent trusts the certificate shown.
	CertSHA256 string `json:"cert_sha256"`
}

// saveNextcloud signs in before anything is stored. A stored password belongs
// to the address and account it was typed for.
func (a *API) saveNextcloud(ctx context.Context, in nextcloudInput) error {
	current, err := a.nextcloudStored()
	if err != nil {
		return err
	}
	address, err := cleanNextcloudURL(in.URL)
	if err != nil {
		return err
	}
	next := nextcloudLogin{GalleryNextcloud: store.GalleryNextcloud{Enabled: in.Enabled, URL: address,
		Account: strings.TrimSpace(in.Account), UserID: current.UserID, Albums: []string{}}, password: current.password}
	if next.Account == "" || len(next.Account) > 200 || len(in.Password) > 200 {
		return errors.New("Nextcloud user name is missing")
	}
	moved := next.URL != current.URL || next.Account != current.Account
	// A confirmed certificate belongs to its address.
	if next.URL == current.URL {
		next.CertSHA256 = current.CertSHA256
	}
	if in.CertSHA256 != "" {
		if !fingerprintPattern.MatchString(in.CertSHA256) {
			return errors.New("invalid certificate fingerprint")
		}
		next.CertSHA256 = in.CertSHA256
	}
	password := strings.TrimSpace(in.Password)
	if password != "" {
		next.password = password
	}
	if next.password == "" || moved && password == "" {
		return errors.New("Nextcloud app password is missing")
	}
	// With a confirmed certificate the server is asked every time: it may have
	// been renewed, and only the refusal shows the new one.
	if moved || password != "" || next.UserID == "" || next.CertSHA256 != current.CertSHA256 || next.Enabled && next.CertSHA256 != "" {
		if next.UserID, err = nextcloudUserID(ctx, next); err != nil {
			return err
		}
	}
	if !moved {
		if len(in.Albums) > nextcloudMaxAlbums {
			return errors.New("too many albums")
		}
		for _, id := range in.Albums {
			if decoded, err := hex.DecodeString(id); err != nil || len(decoded) != sha1.Size {
				return errors.New("invalid album")
			}
			next.Albums = append(next.Albums, id)
		}
	}
	if err := a.Store.SaveGalleryNextcloudPassword(next.password); err != nil {
		return err
	}
	return a.Store.SaveGalleryNextcloud(next.GalleryNextcloud)
}

func (a *API) registerGalleryNextcloudRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gallery/nextcloud/album/{album}", a.galleryOrKept("nextcloud", func(w http.ResponseWriter, r *http.Request) {
		login, active := a.nextcloudActive()
		page, size, ok := galleryPageParams(r)
		if !active || !ok {
			http.NotFound(w, r)
			return
		}
		album := r.PathValue("album")
		items, err := a.nextcloudPhotos(r.Context(), login, album)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		start := min(max(page-1, 0)*size, len(items))
		end := min(start+size, len(items))
		photos := make([]galleryPhoto, 0, end-start)
		for _, item := range items[start:end] {
			photos = append(photos, galleryPhoto{Title: item.title, URL: a.nextcloudPhotoURL(album, item.id, "preview")})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"photos": photos, "page": page, "has_more": end < len(items)})
	}))
	mux.HandleFunc("GET /api/gallery/nextcloud/image/{album}/{file}", a.serveNextcloudPhoto)
	status := func(w http.ResponseWriter) {
		login, err := a.nextcloudStored()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"config": login.GalleryNextcloud, "password_configured": login.password != ""})
	}
	mux.HandleFunc("GET /api/admin/gallery/nextcloud", func(w http.ResponseWriter, r *http.Request) {
		if a.requireAdminProtected(w, r) {
			status(w)
		}
	})
	mux.HandleFunc("PUT /api/admin/gallery/nextcloud", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var in nextcloudInput
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), nextcloudTimeout)
		defer cancel()
		if err := a.saveNextcloud(ctx, in); err != nil {
			// A certificate of its own: show it, the parent decides.
			if errors.Is(err, errNextcloudCertificate) {
				address, _ := cleanNextcloudURL(in.URL)
				if fingerprint, readErr := serverFingerprint(ctx, address); readErr == nil {
					jsonResponse(w, http.StatusConflict, map[string]string{"error": err.Error(), "fingerprint": fingerprint})
					return
				}
			}
			problem(w, http.StatusBadRequest, err)
			return
		}
		status(w)
	})
	mux.HandleFunc("DELETE /api/admin/gallery/nextcloud", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if err := errors.Join(a.Store.SaveGalleryNextcloudPassword(""), a.Store.SaveGalleryNextcloud(store.GalleryNextcloud{Albums: []string{}})); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		status(w)
	})
	mux.HandleFunc("GET /api/admin/gallery/nextcloud/albums", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		login, err := a.nextcloudStored()
		if err != nil || login.password == "" || login.URL == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("Nextcloud is not configured"))
			return
		}
		// Asked by the parent: always fresh.
		albums, err := nextcloudAlbumsOf(r.Context(), login)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"albums": albums})
	})
}
