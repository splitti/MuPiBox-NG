package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"mupibox/internal/store"
)

const (
	ppAlbum = "as1234567890abcd"
	ppPhoto = "0123456789012345678901234567890123456789"
)

// fakePhotoprism answers like PhotoPrism; token is what thumbnails need now.
// videosAsked tells the fake server what the next page request is for.
var videosAsked bool

func fakePhotoprism(t *testing.T, token *string) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/t/") {
			if r.Header.Get("Authorization") != "" {
				t.Error("the password went along with a preview")
			}
			if !strings.Contains(r.URL.Path, "/"+*token+"/") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("picture"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/videos/") {
			if !strings.HasSuffix(r.URL.Path, "/"+*token+"/avc") || r.Header.Get("Authorization") != "" {
				t.Error(r.URL.Path)
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("clip"))
			return
		}
		if r.Header.Get("Authorization") != "Bearer app-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/albums":
			_, _ = w.Write([]byte(`[{"UID":"` + ppAlbum + `","Title":"Sommer","PhotoCount":2,"Thumb":"` + ppPhoto + `"},{"UID":"bs1234567890abcd","Title":"Geheim","PhotoCount":1}]`))
		case "/api/v1/config":
			_, _ = w.Write([]byte(`{"previewToken":"` + *token + `"}`))
		case "/api/v1/photos":
			// Without videos PhotoPrism is asked for photos only.
			if (r.URL.Query().Get("photo") == "true") == videosAsked {
				t.Error("photo filter:", r.URL.RawQuery)
			}
			if r.URL.Query().Get("public") != "true" || r.URL.Query().Get("s") != ppAlbum {
				t.Error(r.URL.RawQuery)
			}
			// Three files of two photos, one of them a video.
			w.Header().Set("X-Count", "3")
			_, _ = w.Write([]byte(`[{"UID":"p1","Type":"image","Hash":"` + ppPhoto + `"},{"UID":"p1","Type":"image","Hash":"` + ppPhoto + `"},{"UID":"p2","Type":"video","Hash":"` + ppPhoto + `","Files":[{"Hash":"` + ppPhoto + `","Video":false},{"Hash":"ffffffffffffffffffffffffffffffffffffffff","Video":true}]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestPhotoprismShowsOnlyChosenAlbumsAndKeepsSecrets(t *testing.T) {
	old := nextcloudPlainAllowed
	nextcloudPlainAllowed = func(netip.Addr) bool { return true }
	t.Cleanup(func() { nextcloudPlainAllowed = old })
	token := "tok1"
	server := fakePhotoprism(t, &token)
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	mux := http.NewServeMux()
	a.registerGalleryPhotoprismRoutes(mux)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	ctx := context.Background()
	in := photoprismInput{Enabled: true, URL: server.URL + "/library/browse", Password: "wrong"}
	if err := a.savePhotoprism(ctx, in); err != errPhotoprismLogin {
		t.Fatal(err)
	}
	in.Password = "app-secret"
	if err := a.savePhotoprism(ctx, in); err != nil {
		t.Fatal(err)
	}
	// Choosing albums keeps the password.
	in.Password, in.Albums = "", []string{ppAlbum}
	if err := a.savePhotoprism(ctx, in); err != nil {
		t.Fatal(err)
	}
	cfg, active := a.photoprismActive()
	if !active || cfg.URL != server.URL {
		t.Fatal(cfg.URL, active)
	}
	albums, err := a.galleryPhotoprismAlbums(ctx, cfg)
	if err != nil || len(albums) != 1 || albums[0].Name != "Sommer" {
		t.Fatal(albums, err)
	}
	page := get(albums[0].PhotosURL + "?size=3")
	body := page.Body.String()
	if page.Code != 200 || strings.Count(body, "/image/") != 1 || !strings.Contains(body, `"has_more":true`) ||
		strings.Contains(body, "app-secret") || strings.Contains(body, token) {
		t.Fatal(page.Code, body)
	}
	if w := get("/api/gallery/photoprism/album/bs1234567890abcd"); w.Code != 404 {
		t.Fatal("an album that was not chosen:", w.Code)
	}
	if w := get(albums[0].Cover); w.Code != 200 || w.Body.String() != "picture" {
		t.Fatal(w.Code, w.Body)
	}
	videoRuntime(t, true)
	if err := a.Store.SaveGalleryVideos(store.GalleryVideos{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	videosAsked = true
	t.Cleanup(func() { videosAsked = false })
	with := get(albums[0].PhotosURL + "?size=3&videos=1").Body.String()
	var listed struct{ Photos []galleryPhoto }
	if err := json.Unmarshal([]byte(with), &listed); err != nil || len(listed.Photos) != 2 || !listed.Photos[1].Video || listed.Photos[1].Poster == "" {
		t.Fatal(with)
	}
	if w := get(listed.Photos[1].URL); w.Code != 200 || w.Body.String() != "clip" {
		t.Fatal(w.Code, w.Body)
	}
	if err := a.Store.SaveGalleryVideos(store.GalleryVideos{}); err != nil {
		t.Fatal(err)
	}
	if w := get(listed.Photos[1].URL); w.Code != 404 {
		t.Fatal("videos are off:", w.Code)
	}
	token = "tok2" // renewed in PhotoPrism
	if w := get(albums[0].Cover); w.Code != 200 {
		t.Fatal("token not read again:", w.Code)
	}
	if w := get(strings.Replace(albums[0].Cover, "sig=", "sig=0", 1)); w.Code != 404 {
		t.Fatal("forged address:", w.Code)
	}
	// It can be switched off while the server is away.
	server.Close()
	if err := a.savePhotoprism(ctx, photoprismInput{Enabled: false, URL: server.URL, Albums: []string{ppAlbum}}); err != nil {
		t.Fatal(err)
	}
	// Another address does not get the stored password.
	other := fakePhotoprism(t, &token)
	if err := a.savePhotoprism(ctx, photoprismInput{Enabled: true, URL: other.URL}); err == nil {
		t.Fatal("password moved along")
	}
}
