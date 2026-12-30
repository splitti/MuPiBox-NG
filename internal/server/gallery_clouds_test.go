package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/store"
)

var (
	testJPEG = "\xff\xd8\xff\xe0picture"
	// One white pixel.
	testWebP, _ = base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
)

func cloudGet(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

// The display cannot show WebP; anything but a picture stays out.
func TestGalleryPicturesArriveAsJPEG(t *testing.T) {
	old := galleryWebPToJPEG
	galleryWebPToJPEG = func(_ context.Context, webp []byte) ([]byte, error) {
		if !bytes.Equal(webp, testWebP) {
			t.Error("another picture was converted")
		}
		return []byte(testJPEG), nil
	}
	t.Cleanup(func() { galleryWebPToJPEG = old })
	for in, code := range map[string]int{testJPEG: 200, string(testWebP): 200, "<html><script>": 502, "": 502} {
		w := httptest.NewRecorder()
		writeGalleryPicture(w, httptest.NewRequest("GET", "/", nil), strings.NewReader(in))
		if w.Code != code || code == 200 && (w.Body.String() != testJPEG || w.Header().Get("Content-Type") != "image/jpeg") {
			t.Fatalf("%.12q: %d %q", in, w.Code, w.Body)
		}
	}
}

type fakeSynology struct {
	mu       sync.Mutex
	sid      string // the session DSM knows
	logins   int
	password string
	refuse   int
}

func (f *fakeSynology) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.URL.Path != "/webapi/entry.cgi" {
		http.Error(w, "secrets belong into the form", http.StatusTeapot)
		return
	}
	reply := func(format string, values ...any) { fmt.Fprintf(w, format, values...) }
	if r.FormValue("api") == "SYNO.API.Auth" {
		f.logins++
		if r.FormValue("passwd") != f.password || f.refuse != 0 {
			reply(`{"success":false,"error":{"code":%d}}`, max(f.refuse, 400))
			return
		}
		f.sid = fmt.Sprintf("sid%d", f.logins)
		reply(`{"success":true,"data":{"sid":%q}}`, f.sid)
		return
	}
	if r.FormValue("_sid") != f.sid {
		reply(`{"success":false,"error":{"code":119}}`)
		return
	}
	switch r.FormValue("api") {
	case "SYNO.Foto.Browse.Album":
		reply(`{"success":true,"data":{"list":[{"id":7,"name":"Sommer","item_count":3,"additional":{"thumbnail":{"cache_key":"11_22","unit_id":11,"xl":"ready"}}},{"id":8,"name":"Geheim","item_count":1}]}}`)
	case "SYNO.Foto.Sharing.Misc":
		reply(`{"success":true,"data":{"list":[{"id":9,"name":"Oma","item_count":1,"passphrase":"Pass-Oma"}]}}`)
	case "SYNO.Foto.Browse.Item":
		if r.FormValue("album_id") == "" && r.FormValue("passphrase") != "Pass-Oma" {
			reply(`{"success":false,"error":{"code":120}}`)
			return
		}
		reply(`{"success":true,"data":{"list":[
			{"id":11,"type":"photo","filename":"a.jpg","additional":{"thumbnail":{"cache_key":"11_22","unit_id":11,"xl":"ready"}}},
			{"id":12,"type":"video","filename":"b.mp4","additional":{"thumbnail":{"cache_key":"12_22","unit_id":12,"xl":"ready"}}},
			{"id":13,"type":"photo","filename":"c.jpg","additional":{"thumbnail":{"cache_key":"13_22","unit_id":13,"xl":"broken"}}}]}}`)
	case "SYNO.Foto.Thumbnail":
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = io.WriteString(w, testJPEG)
	default:
		reply(`{"success":false,"error":{"code":103}}`)
	}
}

func TestSynologyShowsOnlyChosenAlbumsAndKeepsSecrets(t *testing.T) {
	old := nextcloudPlainAllowed
	nextcloudPlainAllowed = func(netip.Addr) bool { return true }
	t.Cleanup(func() { nextcloudPlainAllowed = old })
	nas := &fakeSynology{password: "nas-secret"}
	server := httptest.NewServer(nas)
	t.Cleanup(server.Close)
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	mux := http.NewServeMux()
	a.registerGallerySynologyRoutes(mux)
	ctx := context.Background()

	in := synologyInput{Enabled: true, URL: server.URL + "/#/signin", Account: "box", Password: "wrong"}
	if err := a.saveSynology(ctx, in); err != errSynologyLogin && err == nil {
		t.Fatal(err)
	}
	in.URL = server.URL
	if err := a.saveSynology(ctx, in); err != errSynologyLogin {
		t.Fatal(err)
	}
	in.Password = "nas-secret"
	if err := a.saveSynology(ctx, in); err != nil {
		t.Fatal(err)
	}
	in.Password, in.Albums = "", []string{"7", "9"}
	if err := a.saveSynology(ctx, in); err != nil {
		t.Fatal(err)
	}
	cfg, active := a.synologyActive()
	albums, err := a.gallerySynologyAlbums(ctx, cfg)
	if !active || err != nil || len(albums) != 2 || albums[0].Name != "Sommer" || albums[1].Name != "Oma" {
		t.Fatal(active, albums, err)
	}
	for _, album := range albums {
		w := cloudGet(mux, "GET", album.PhotosURL, "")
		body := w.Body.String()
		// No clip and nothing without a preview.
		if w.Code != 200 || strings.Count(body, "/image/") != 1 {
			t.Fatal(w.Code, body)
		}
		for _, secret := range []string{"nas-secret", "Pass-Oma", "sid"} {
			if strings.Contains(body, secret) {
				t.Fatal("shows", secret)
			}
		}
		var page struct{ Photos []galleryPhoto }
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if w := cloudGet(mux, "GET", page.Photos[0].URL, ""); w.Code != 200 || w.Body.String() != testJPEG {
			t.Fatal(w.Code, w.Body)
		}
	}
	if w := cloudGet(mux, "GET", "/api/gallery/synology/album/8", ""); w.Code != 404 {
		t.Fatal("an album that was not chosen:", w.Code)
	}
	if w := cloudGet(mux, "GET", strings.Replace(albums[0].Cover, "sig=", "sig=0", 1), ""); w.Code != 404 {
		t.Fatal("forged address:", w.Code)
	}
	// DSM forgot the session: one new login, then the picture.
	nas.mu.Lock()
	before := nas.logins
	nas.sid = "gone"
	nas.mu.Unlock()
	if w := cloudGet(mux, "GET", albums[0].Cover, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	// The password changed on the NAS: asked once, then left alone, or DSM
	// would lock the box out.
	nas.mu.Lock()
	nas.sid, nas.password = "gone", "new"
	nas.mu.Unlock()
	for range 5 {
		if w := cloudGet(mux, "GET", albums[0].Cover, ""); w.Code != 502 {
			t.Fatal(w.Code)
		}
	}
	nas.mu.Lock()
	if nas.logins != before+2 {
		t.Fatalf("%d logins", nas.logins-before)
	}
	nas.mu.Unlock()
	// Off, also while the NAS is away; another address needs the password again.
	server.Close()
	in.Enabled = false
	if err := a.saveSynology(ctx, in); err != nil {
		t.Fatal(err)
	}
	in.URL = "http://192.168.1.99:5000"
	if err := a.saveSynology(ctx, in); err == nil || !strings.Contains(err.Error(), "password is missing") {
		t.Fatal("the password went to another address:", err)
	}
}

func TestSynologyAddress(t *testing.T) {
	for in, want := range map[string]string{
		"nas.local": "https://nas.local:5001", "http://192.168.1.5": "http://192.168.1.5:5000",
		"https://nas.example:443/photo/": "https://nas.example:443", " https://nas.local:5001 ": "https://nas.local:5001",
		"ftp://nas": "", "https://user:pw@nas": "", "https://nas/?a=b": "", "": "",
	} {
		if got, err := cleanSynologyURL(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

const icloudTestKey = "0aB-cdEFghiJKLmno_1"

// fakeICloud stands in for Apple's servers.
type fakeICloud struct {
	mu      sync.Mutex
	asked   []string
	zone    int  // answers of the zone so far
	gone    bool // no longer shared
	refuse  int  // so many pictures are refused
	clip    string
	expires time.Time
}

func (f *fakeICloud) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r.URL.Host+r.URL.Path)
	reply := func(code int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	picture := func(host, name string) string {
		return fmt.Sprintf(`{"value":{"downloadURL":"https://%s/%s/${f}?e=%d"}}`, host, name, f.expires.Unix())
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/records/resolve"):
		if r.URL.Query().Get("sharing_url_key") != icloudTestKey || f.gone {
			return reply(200, `{"results":[{"serverErrorCode":"NOT_FOUND"}]}`)
		}
		return reply(200, `{"results":[{"zoneID":{"zoneName":"z"},"anonymousPublicAccess":{"token":"tok-apple","databasePartition":"https://p42-ckdatabasews.icloud.com:443"},
			"ownerIdentity":{"nameComponents":{"givenName":"Erika"}},"share":{"fields":{"cloudkit.title":{"value":"Urlaub"}}}}]}`)
	case strings.HasSuffix(r.URL.Path, "/changes/zone"):
		body, _ := io.ReadAll(r.Body)
		if r.URL.Query().Get("publicAccessAuthToken") != "tok-apple" || !strings.Contains(string(body), `"zoneName":"z"`) {
			return reply(200, `{"zones":[{"serverErrorCode":"ACCESS_DENIED"}]}`)
		}
		f.zone++
		if !strings.Contains(string(body), "next1") {
			return reply(200, `{"zones":[{"syncToken":"next1","moreComing":true,"records":[
				{"recordType":"CPLMaster","recordName":"m1","fields":{"itemType":{"value":"public.heic"},"resJPEGMedRes":`+picture("cvws.icloud-content.com", "full1")+`,"resJPEGThumbRes":`+picture("cvws.icloud-content.com", "thumb1")+`}},
				{"recordType":"CPLMaster","recordName":"m2","fields":{"itemType":{"value":"com.apple.quicktime-movie"},"resJPEGMedRes":`+picture("cvws.icloud-content.com", "clip")+`}},
				{"recordType":"CPLMaster","recordName":"m3","fields":{"resJPEGMedRes":`+picture("evil.example", "x")+`}},
				{"recordType":"CPLAsset","recordName":"LATE","fields":{"assetDate":{"value":2000},"masterRef":{"value":{"recordName":"m1"}}}}]}]}`)
		}
		return reply(200, `{"zones":[{"syncToken":"next2","moreComing":false,"records":[
			{"recordType":"CPLAsset","recordName":"EARLY","fields":{"assetDate":{"value":1000},"masterRef":{"value":{"recordName":"m1"}},"resJPEGMedRes":`+picture("cvws.icloud-content.com", "edited")+`}},
			{"recordType":"CPLAsset","recordName":"CLIP","fields":{"masterRef":{"value":{"recordName":"m2"}}}},
			{"recordType":"CPLAsset","recordName":"FOREIGN","fields":{"masterRef":{"value":{"recordName":"m3"}}}},
			{"recordType":"CPLAsset","recordName":"HIDDEN","fields":{"isHidden":{"value":1},"masterRef":{"value":{"recordName":"m1"}}}},
			{"recordType":"CPLAsset","recordName":"TRASH","fields":{"trashReason":{"value":1},"masterRef":{"value":{"recordName":"m1"}}}}]}]}`)
	case r.URL.Host == "cvws.icloud-content.com":
		if f.refuse > 0 {
			f.refuse--
			return reply(410, "")
		}
		return reply(200, testJPEG+r.URL.Path)
	}
	return reply(404, "")
}

func TestICloudAlbumFromItsLinkOnly(t *testing.T) {
	apple := &fakeICloud{expires: time.Now().Add(time.Hour)}
	old := icloudTransport
	icloudTransport = apple
	t.Cleanup(func() { icloudTransport = old })
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	mux := http.NewServeMux()
	a.registerGalleryICloudRoutes(mux)
	ctx := context.Background()

	if err := a.addICloudAlbum(ctx, "https://photos.icloud.com/shared/album/aaaaaaaaaaaaaaaaa"); err != errICloudGone {
		t.Fatal(err)
	}
	for range 2 { // the same album twice is one
		if err := a.addICloudAlbum(ctx, "https://photos.icloud.com/shared/album/"+icloudTestKey+"#Urlaub"); err != nil {
			t.Fatal(err)
		}
	}
	apple.mu.Lock()
	asked := len(apple.asked)
	apple.mu.Unlock()
	if _, active := a.icloudActive(); active {
		t.Fatal("on without a parent's decision")
	}
	if w := cloudGet(mux, "GET", "/api/gallery/icloud/album/"+icloudID(icloudTestKey), ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if err := a.changeICloud(func(cfg *store.GalleryICloud) error { cfg.Enabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	cfg, active := a.icloudActive()
	albums, err := a.galleryICloudAlbums(ctx, cfg)
	if !active || err != nil || len(albums) != 1 || albums[0].Name != "Urlaub" || albums[0].Count != 2 {
		t.Fatal(active, albums, err)
	}
	w := cloudGet(mux, "GET", albums[0].PhotosURL+"?size=1", "")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "/EARLY?") || strings.Contains(body, "LATE") || !strings.Contains(body, `"has_more":true`) {
		t.Fatal(w.Code, body)
	}
	last := cloudGet(mux, "GET", albums[0].PhotosURL+"?size=1&page=2", "").Body.String()
	if !strings.Contains(last, "/LATE?") || !strings.Contains(last, `"has_more":false`) {
		t.Fatal(last)
	}
	for _, secret := range []string{icloudTestKey, "tok-apple", "icloud-content", "Erika"} {
		if strings.Contains(body+last+albums[0].Cover+albums[0].ID, secret) {
			t.Fatal("shows", secret)
		}
	}
	apple.mu.Lock()
	if len(apple.asked) != asked {
		t.Fatal("asked Apple again:", apple.asked[asked:])
	}
	apple.mu.Unlock()
	photo := func(ref, size string) *httptest.ResponseRecorder {
		return cloudGet(mux, "GET", icloudPhotoURL(icloudTestKey, ref, size), "")
	}
	// The edited version counts; without one the original's.
	if w := photo("EARLY", "preview"); w.Code != 200 || !strings.Contains(w.Body.String(), "/edited/") {
		t.Fatal(w.Code, w.Body)
	}
	if w := photo("LATE", "thumbnail"); w.Code != 200 || !strings.Contains(w.Body.String(), "/thumb1/") {
		t.Fatal(w.Code, w.Body)
	}
	for _, ref := range []string{"CLIP", "FOREIGN", "HIDDEN", "TRASH"} {
		if w := photo(ref, "preview"); w.Code != 404 {
			t.Fatal(ref, w.Code)
		}
	}
	if w := cloudGet(mux, "GET", strings.Replace(albums[0].Cover, "sig=", "sig=0", 1), ""); w.Code != 404 {
		t.Fatal("forged address:", w.Code)
	}
	// An address refused early is read anew, once.
	apple.mu.Lock()
	apple.refuse = 1
	apple.mu.Unlock()
	if w := photo("LATE", "preview"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, address := range apple.asked {
		host, _, _ := strings.Cut(address, "/")
		if host != "ckdatabasews.icloud.com" && host != "p42-ckdatabasews.icloud.com:443" && host != "cvws.icloud-content.com" {
			t.Error("asked", host)
		}
	}
	// The owner stops sharing: gone here as well.
	apple.mu.Lock()
	apple.gone, apple.refuse = true, 1
	apple.mu.Unlock()
	if w := photo("LATE", "preview"); w.Code != 502 {
		t.Fatal(w.Code)
	}
	if albums, err := a.galleryICloudAlbums(ctx, cfg); err != errICloudGone || len(albums) != 0 {
		t.Fatal(albums, err)
	}
}

// Many pictures at once share one read of the album.
func TestICloudReadsAnAlbumOnce(t *testing.T) {
	apple := &fakeICloud{expires: time.Now().Add(time.Hour)}
	old := icloudTransport
	icloudTransport = apple
	t.Cleanup(func() { icloudTransport = old })
	a := &API{}
	var wait sync.WaitGroup
	for range 12 {
		wait.Go(func() {
			if album, err := a.icloudAlbumOf(context.Background(), icloudTestKey, false); err != nil || len(album.photos) != 2 {
				t.Error(len(album.photos), err)
			}
		})
	}
	wait.Wait()
	if apple.zone != 2 {
		t.Fatalf("%d pages read, want 2", apple.zone)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	b := &API{}
	if _, err := b.icloudAlbumOf(stopped, icloudTestKey, false); err != errICloudLoading && err != nil {
		t.Fatal(err)
	}
	// The read goes on for the next one who asks.
	if album, err := b.icloudAlbumOf(context.Background(), icloudTestKey, false); err != nil || len(album.photos) != 2 || apple.zone != 4 {
		t.Fatal(len(album.photos), err, apple.zone)
	}
}

func TestICloudLinks(t *testing.T) {
	for link, want := range map[string]error{
		"https://photos.icloud.com/shared/album/" + icloudTestKey:                nil,
		"icloud.com/photos/shared/album/" + icloudTestKey + "/?l=de":             nil,
		"https://www.icloud.com/sharedalbum/#B0aBcdEFgh":                         errICloudOldLink,
		"https://photos.icloud.com.evil.example/shared/album/" + icloudTestKey:   errICloudLink,
		"https://evil.example/https://photos.icloud.com/shared/album/aaaaaaaaaa": errICloudLink,
		"http://photos.icloud.com/shared/album/" + icloudTestKey:                 errICloudLink,
		"": errICloudLink,
	} {
		if key, err := icloudKeyOf(link); err != want || err == nil && key != icloudTestKey {
			t.Errorf("%s: %q %v", link, key, err)
		}
	}
	for address, want := range map[string]bool{
		"https://cvws.icloud-content.com/a": true, "https://p1.icloud.com:443/a": true, "http://cvws.icloud-content.com/a": false,
		"https://icloud-content.com.evil.example/a": false, "https://x@cvws.icloud-content.com/a": false, "https://127.0.0.1/a": false,
		"https://cvws.icloud-content.com:8080/a": false, "https://evilicloud.com/": false,
	} {
		u, err := url.Parse(address)
		if err != nil || icloudPictureHost(u) != want {
			t.Errorf("%s: %v", address, !want)
		}
	}
}

// The real converter, where ffmpeg is installed.
func TestWebPIsConverted(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	jpeg, err := galleryWebPToJPEG(context.Background(), testWebP)
	if err != nil || http.DetectContentType(jpeg) != "image/jpeg" {
		t.Fatal(len(jpeg), err)
	}
	if jpeg, err := galleryWebPToJPEG(context.Background(), []byte("RIFF....WEBPVP8 broken")); err == nil && len(jpeg) > 0 {
		t.Fatal("a broken file gave a picture")
	}
}
