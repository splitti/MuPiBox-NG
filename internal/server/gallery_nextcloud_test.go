package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

type fakeNextcloud struct {
	noShared, redirect bool
	listings           int
}

// The box is installed in a sub-folder, the account's id differs from the name
// used to sign in.
func (f *fakeNextcloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.redirect {
		http.Redirect(w, r, "http://127.0.0.1:1/steal", http.StatusFound)
		return
	}
	if user, password, ok := r.BasicAuth(); !ok || user != "box@example.org" || password != "app-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	multi := func(items ...string) {
		w.WriteHeader(http.StatusMultiStatus)
		fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns">`+strings.Join(items, "")+`</d:multistatus>`)
	}
	entry := func(href, props string) string {
		return `<d:response><d:href>` + href + `</d:href><d:propstat><d:prop>` + props + `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
	}
	const base = "/cloud/remote.php/dav/photos/box-id/"
	photo := func(id, name, contentType, preview string, taken int) string {
		return entry(base+"albums/Ferien%202026/"+id+"-"+name, `<oc:fileid>`+id+`</oc:fileid><d:getcontenttype>`+contentType+`</d:getcontenttype><nc:has-preview>`+preview+`</nc:has-preview>`+fmt.Sprintf(`<nc:metadata-photos-original_date_time>%d</nc:metadata-photos-original_date_time>`, taken))
	}
	switch r.URL.EscapedPath() {
	case "/cloud/ocs/v2.php/cloud/user":
		fmt.Fprint(w, `{"ocs":{"data":{"id":"box-id"}}}`)
	case base + "albums/":
		multi(entry(base+"albums/", ""),
			entry(base+"albums/Ferien%202026/", `<nc:nbItems>4</nc:nbItems><nc:last-photo>12</nc:last-photo>`),
			entry(base+"albums/Privat/", `<nc:nbItems>1</nc:nbItems><nc:last-photo>99</nc:last-photo>`))
	case base + "sharedalbums/":
		if f.noShared {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		multi(entry(base+"sharedalbums/Oma%20%28Lena%29/", `<nc:nbItems>2</nc:nbItems><nc:last-photo>31</nc:last-photo>`))
	case base + "albums/Ferien%202026/":
		f.listings++
		multi(entry(base+"albums/Ferien%202026/", ""),
			photo("12", "zwei.jpg", "image/jpeg", "true", 200),
			photo("11", "eins.jpg", "image/jpeg", "true", 100),
			photo("13", "film.mp4", "video/mp4", "true", 150),
			photo("14", "raw.cr2", "image/x-canon", "false", 160))
	case "/cloud/index.php/apps/photos/api/v1/preview/11":
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprint(w, "jpeg")
	case "/cloud/index.php/apps/photos/api/v1/preview/12":
		w.Header().Set("Content-Type", "image/webp")
		fmt.Fprint(w, "webp")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestGalleryNextcloudAlbums(t *testing.T) {
	allowed := nextcloudPlainAllowed
	defer func() { nextcloudPlainAllowed = allowed }()
	nextcloudPlainAllowed = func(netip.Addr) bool { return true }
	fake := &fakeNextcloud{}
	remote := httptest.NewServer(fake)
	api, db := enabledGalleryAPI(t)
	t.Cleanup(func() { db.Close(); remote.Close() })
	api.GalleryDir = t.TempDir()
	handler := api.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	listed := func() []galleryAlbum {
		var out struct {
			Albums []galleryAlbum `json:"albums"`
		}
		if err := json.Unmarshal(get("/api/gallery/albums").Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		found := []galleryAlbum{}
		for _, album := range out.Albums {
			if album.Source == "nextcloud" {
				found = append(found, album)
			}
		}
		return found
	}
	ctx := context.Background()
	input := nextcloudInput{Enabled: true, URL: remote.URL + "/cloud/index.php", Account: "box@example.org", Password: "wrong"}
	if api.saveNextcloud(ctx, input) == nil {
		t.Fatal("wrong password stored")
	}
	input.Password = "app-secret"
	if err := api.saveNextcloud(ctx, input); err != nil {
		t.Fatal(err)
	}
	login, err := api.nextcloudStored()
	if err != nil || login.UserID != "box-id" || login.URL != remote.URL+"/cloud" {
		t.Fatal(err, login.UserID, login.URL)
	}
	if len(listed()) != 0 {
		t.Fatal("albums shown before any was chosen")
	}
	all, err := nextcloudAlbumsOf(ctx, login)
	if err != nil || len(all) != 3 || !all[2].Shared || all[2].Name != "Oma (Lena)" {
		t.Fatal(err, all)
	}
	// Keeping the stored password while choosing albums.
	input.Password, input.Albums = "", []string{all[0].ID}
	if err := api.saveNextcloud(ctx, input); err != nil {
		t.Fatal(err)
	}
	albums := listed()
	if len(albums) != 1 || albums[0].Name != "Ferien 2026" || albums[0].Count != 4 {
		t.Fatalf("%+v", albums)
	}
	page := get(albums[0].PhotosURL + "?size=1")
	var first struct {
		Photos []galleryPhoto `json:"photos"`
		More   bool           `json:"has_more"`
	}
	if page.Code != 200 || json.Unmarshal(page.Body.Bytes(), &first) != nil || len(first.Photos) != 1 || !first.More || first.Photos[0].Title != "eins.jpg" {
		t.Fatal(page.Code, page.Body.String())
	}
	get(albums[0].PhotosURL + "?size=1&page=2")
	if fake.listings != 1 {
		t.Fatal("the album was listed again for the next page", fake.listings)
	}
	if now := listed(); now[0].Count != 2 {
		t.Fatal("videos and pictures without preview are still counted", now[0].Count)
	}
	if image := get(first.Photos[0].URL); image.Code != 200 || image.Body.String() != "jpeg" {
		t.Fatal(image.Code, image.Body.String())
	}
	if get(api.nextcloudPhotoURL(all[0].ID, "12", "preview")).Code == 200 {
		t.Fatal("WebP passed to the display")
	}
	if get(strings.Replace(first.Photos[0].URL, "/11?", "/12?", 1)).Code != 404 {
		t.Fatal("another file with the same signature")
	}
	if get("/api/gallery/nextcloud/album/"+all[1].ID).Code == 200 || get(api.nextcloudPhotoURL(all[1].ID, "99", "preview")).Code == 200 {
		t.Fatal("an album that was not chosen is reachable")
	}
	if strings.Contains(get("/api/gallery/albums").Body.String(), "app-secret") {
		t.Fatal("password leaked")
	}
	for _, path := range []string{"/api/admin/gallery/nextcloud", "/api/admin/gallery/nextcloud/albums"} {
		if response := get(path); response.Code == 200 || strings.Contains(response.Body.String(), "app-secret") {
			t.Fatal("admin route open", path, response.Code)
		}
	}
	// A new address or account needs the password again and forgets the albums.
	moved := input
	moved.URL = remote.URL + "/other"
	if api.saveNextcloud(ctx, moved) == nil {
		t.Fatal("stored password sent to a new address")
	}
	fake.noShared = true
	if found, err := nextcloudAlbumsOf(ctx, login); err != nil || len(found) != 2 {
		t.Fatal("older servers without shared albums", err, found)
	}
	fake.redirect = true
	if _, err := nextcloudAlbumsOf(ctx, login); err == nil {
		t.Fatal("redirect followed")
	}
	api.gallery.nextcloud.albumsAt = time.Time{}
	if warnings := get("/api/gallery/albums").Body.String(); !strings.Contains(warnings, "Nextcloud HTTP 302") {
		t.Fatal("no warning for the parent", warnings)
	}
}

// Without https the password only goes to the home network.
func TestNextcloudPlainOnlyAtHome(t *testing.T) {
	asked := false
	remote := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer remote.Close()
	login := nextcloudLogin{password: "app-secret"}
	login.URL, login.Account = remote.URL, "box"
	if _, err := nextcloudUserID(context.Background(), login); !errors.Is(err, errNextcloudPlain) || asked {
		t.Fatal(err, asked)
	}
}

func TestCleanNextcloudURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://cloud.example.org/":            "https://cloud.example.org",
		"http://nas.local:8080/nextcloud/":      "http://nas.local:8080/nextcloud",
		"https://example.org/a/../b/index.php/": "https://example.org/b",
	} {
		if got, err := cleanNextcloudURL(raw); err != nil || got != want {
			t.Error(raw, got, err)
		}
	}
	for _, raw := range []string{"ftp://x", (&url.URL{Scheme: "https", User: url.UserPassword("u", "p"), Host: "x.org"}).String(), "https://x.org?a=1", "https://x.org/#f", "cloud.example.org", ""} {
		if _, err := cleanNextcloudURL(raw); err == nil {
			t.Error("accepted", raw)
		}
	}
}
