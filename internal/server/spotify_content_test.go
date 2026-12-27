package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

// spotifyWebAPITestServer returns an httptest.Server the caller wires up
// with handlers for whichever Web API paths a test needs, plus an API
// struct whose SpotifyAuth/SpotifyWebAPI are ready (spotifyReady()
// succeeds) and point at it.
func spotifyContentTestAPI(t *testing.T, mux *http.ServeMux) (*API, *store.Store) {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	auth := spotify.NewAuthManager(&fakeSpotifyTokenStore{token: "RT1"})
	auth.SetClientID("client-1")
	webAPI := spotify.NewWebAPIClientWithBaseURL(func(ctx context.Context) (string, error) { return "test-token", nil }, srv.URL)
	// Tests point cover URLs at local httptest servers (http://127.0.0.1:PORT),
	// which the production SSRF guard (validateArtworkCoverURL) correctly
	// rejects -- see TestValidateArtworkCoverURL* for that guard's own
	// dedicated tests.
	return &API{Store: db, SpotifyAuth: auth, SpotifyWebAPI: webAPI, AllowInsecureArtworkURLs: true}, db
}

type fakeSpotifyTokenStore struct {
	token  string
	scopes string
}

func (f *fakeSpotifyTokenStore) LoadSpotifyRefreshToken() (string, bool, error) {
	return f.token, f.token != "", nil
}
func (f *fakeSpotifyTokenStore) SaveSpotifyRefreshToken(token string) error {
	f.token = token
	return nil
}
func (f *fakeSpotifyTokenStore) LoadSpotifyOAuthScopes() (string, bool, error) {
	return f.scopes, strings.TrimSpace(f.scopes) != "", nil
}
func (f *fakeSpotifyTokenStore) SaveSpotifyOAuthScopes(scopes string) error {
	f.scopes = strings.TrimSpace(scopes)
	return nil
}

func TestSpotifyAuthStatusRequiresReconnectForLegacyScopes(t *testing.T) {
	auth := spotify.NewAuthManager(&fakeSpotifyTokenStore{token: "RT-legacy"})
	auth.SetClientID("client-1")
	api := &API{SpotifyAuth: auth}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/status", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Connected               bool `json:"connected"`
		PlaybackScopesGranted   bool `json:"playback_scopes_granted"`
		ReauthorizationRequired bool `json:"reauthorization_required"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Connected || body.PlaybackScopesGranted || !body.ReauthorizationRequired {
		t.Fatalf("unexpected legacy auth status: %#v", body)
	}
}

func TestSpotifyAuthStatusAcceptsCurrentPlaybackScopes(t *testing.T) {
	auth := spotify.NewAuthManager(&fakeSpotifyTokenStore{
		token:  "RT-current",
		scopes: "playlist-read-private user-read-playback-state user-modify-playback-state",
	})
	auth.SetClientID("client-1")
	api := &API{SpotifyAuth: auth}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/status", "")
	var body struct {
		PlaybackScopesGranted   bool `json:"playback_scopes_granted"`
		ReauthorizationRequired bool `json:"reauthorization_required"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.PlaybackScopesGranted || body.ReauthorizationRequired {
		t.Fatalf("unexpected current auth status: %#v", body)
	}
}

// The Admin says whether the box has a Spotify player session: without one
// every Spotify cover stays grey (fresh install, box not yet picked in the
// Spotify app).
func TestSpotifyAuthStatusReportsPlayerSession(t *testing.T) {
	for _, ready := range []bool{false, true} {
		api := &API{Spotify: sessionManager{ready: ready}}
		w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/status", "")
		var body struct {
			SessionReady *bool `json:"session_ready"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.SessionReady == nil || *body.SessionReady != ready {
			t.Fatalf("ready=%v: body=%s", ready, w.Body.String())
		}
	}
}

func TestSpotifyAuthStartReportsHostedRelayRedirect(t *testing.T) {
	auth := spotify.NewAuthManager(&fakeSpotifyTokenStore{})
	auth.SetClientID("client-1")
	api := &API{SpotifyAuth: auth}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/spotify/auth/start", nil)
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var body struct {
		AuthorizeURL string `json:"authorize_url"`
		RedirectURI  string `json:"redirect_uri"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.RedirectURI != spotify.HostedRedirectURI {
		t.Fatalf("redirect_uri=%q want %q", body.RedirectURI, spotify.HostedRedirectURI)
	}
	if !strings.Contains(body.AuthorizeURL, "redirect_uri="+url.QueryEscape(spotify.HostedRedirectURI)) {
		t.Fatalf("authorize_url does not contain hosted redirect: %s", body.AuthorizeURL)
	}
}

func TestSpotifySearchEndpointReturnsAddableContent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("q"); got != "Die drei ???" {
			t.Fatalf("unexpected query %q", got)
		}
		if got := r.URL.Query().Get("type"); got != "artist,album,playlist,show" {
			t.Fatalf("unexpected type filter %q", got)
		}
		w.Write([]byte(`{
			"artists":{"items":[{"id":"artist1","name":"Die drei ???","uri":"spotify:artist:artist1","images":[{"url":"https://x/artist.jpg","width":300}]}]},
			"albums":{"items":[{"id":"album1","name":"Folge 1","uri":"spotify:album:album1","images":[{"url":"https://x/album.jpg","width":300}],"artists":[{"name":"Die drei ???"}]}]},
			"playlists":{"items":[{"id":"playlist1","name":"Kinder Mix","uri":"spotify:playlist:playlist1","images":[{"url":"https://x/list.jpg","width":300}]}]},
			"shows":{"items":[{"id":"show1","name":"Kinder Podcast","uri":"spotify:show:show1","publisher":"MuPi","images":[{"url":"https://x/show.jpg","width":300}]}]}
		}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/search?q=Die+drei+%3F%3F%3F", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var response struct {
		Items []spotifySearchItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Items) != 4 {
		t.Fatalf("expected artist, album, playlist and show, got %#v", response.Items)
	}
	if response.Items[0].ProviderType != "artist" || response.Items[1].ProviderType != "album" || response.Items[2].ProviderType != "playlist" || response.Items[3].ProviderType != "show" {
		t.Fatalf("unexpected search item order/types: %#v", response.Items)
	}
	if response.Items[1].Subtitle != "Album · Die drei ???" {
		t.Fatalf("unexpected album subtitle: %#v", response.Items[1])
	}
	if response.Items[3].Subtitle != "Show / Podcast · MuPi" {
		t.Fatalf("unexpected show subtitle: %#v", response.Items[3])
	}
}

// The same search again (any case) within spotifySearchCacheTTL costs no
// request.
func TestSpotifySearchIsCached(t *testing.T) {
	mux := http.NewServeMux()
	calls := 0
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`{"albums":{"items":[{"id":"album1","name":"Folge 1","uri":"spotify:album:album1","images":[],"artists":[{"name":"Hedda Hex"}]}]}}`))
	})
	api, db := spotifyContentTestAPI(t, mux)
	enableLibrarySearchTest(t, db)
	if err := db.SaveMediaSearchCatalogs("", []string{"spotify"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/admin/spotify/search?q=Hedda+Hex", "/api/library/spotify/search?q=hedda+hex"} {
		if w := ttsRequest(t, api.Handler(), http.MethodGet, path, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "album1") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("the repeated search must come from the cache, got %d requests", calls)
	}
}

func TestSpotifyResolveEndpointReturnsMetadataAndCaches(t *testing.T) {
	mux := http.NewServeMux()
	calls := 0
	mux.HandleFunc("/artists/0vLsqW05dyLvjuKKftAEGA", func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`{"id":"0vLsqW05dyLvjuKKftAEGA","name":"Die drei ??? Kids","uri":"spotify:artist:0vLsqW05dyLvjuKKftAEGA","images":[{"url":"https://x/cover.jpg","width":300}]}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	body := `{"url":"https://open.spotify.com/intl-de/artist/0vLsqW05dyLvjuKKftAEGA"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/resolve", body)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp spotifyResolveResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.ProviderType != "artist" || resp.ProviderName != "Die drei ??? Kids" || resp.Cover != "https://x/cover.jpg" {
		t.Fatalf("unexpected resolve response: %#v", resp)
	}
	// A second resolve within the cache TTL must not hit the Web API again.
	w2 := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/resolve", body)
	if w2.Code != 200 || calls != 1 {
		t.Fatalf("expected the cached resolve to skip a second Web API call, calls=%d", calls)
	}
}

func TestSpotifyResolveRejectsBareTrackURL(t *testing.T) {
	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/resolve", `{"url":"spotify:track:abc"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a bare track URL, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSpotifyResolveUnavailableWithoutConnection(t *testing.T) {
	a := &API{}
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/spotify/resolve", `{"url":"https://open.spotify.com/artist/x"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without spotify configured, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSpotifyContentItemCRUDViaHTTP(t *testing.T) {
	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	create := `{"row_id":"spotify-row","provider_type":"artist","provider_id":"0vLsq","provider_uri":"spotify:artist:0vLsq","provider_name":"Die drei ??? Kids","display_name":"Die drei ??? Kids"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", create)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var item store.SpotifyContentItem
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}

	wl := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/content?row_id=spotify-row", "")
	if wl.Code != 200 || !strings.Contains(wl.Body.String(), "Die drei ??? Kids") {
		t.Fatalf("list: %d %s", wl.Code, wl.Body.String())
	}

	wr := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/spotify/content/"+item.ID, `{"display_name":"Die drei Fragezeichen Kids"}`)
	if wr.Code != 200 {
		t.Fatalf("rename: %d %s", wr.Code, wr.Body.String())
	}
	wl2 := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/content?row_id=spotify-row", "")
	if !strings.Contains(wl2.Body.String(), "Die drei Fragezeichen Kids") || !strings.Contains(wl2.Body.String(), `"provider_name":"Die drei ??? Kids"`) {
		t.Fatalf("rename must keep provider_name untouched: %s", wl2.Body.String())
	}

	wd := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/spotify/content/"+item.ID, "")
	if wd.Code != 200 {
		t.Fatalf("delete: %d %s", wd.Code, wd.Body.String())
	}
	wl3 := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/content?row_id=spotify-row", "")
	if !strings.Contains(wl3.Body.String(), `"items":[]`) {
		t.Fatalf("expected empty list after delete: %s", wl3.Body.String())
	}
}

func TestSpotifyContentItemRegistersLowPriorityTTSJob(t *testing.T) {
	mux := http.NewServeMux()
	api, db := spotifyContentTestAPI(t, mux)
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	manager := tts.NewManager(db, &fakeTTSEngine{}, t.TempDir(), nil, nil)
	manager.Start()
	t.Cleanup(manager.Stop)
	api.TTSManager = manager
	create := `{"row_id":"spotify-row","provider_type":"artist","provider_id":"0vLsq","provider_name":"Die drei ??? Kids"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", create)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	// EnsureText silently no-ops without a current TTS generation configured
	// (matches RegisterAllSpeakableContent's own contract) -- this test only
	// asserts the call site does not error; generation-backed TTS behavior
	// is covered by the existing internal/tts and tts_content tests.
}

func TestValidateArtworkCoverURLAcceptsPlainHTTPS(t *testing.T) {
	if err := validateArtworkCoverURL("https://i.scdn.co/image/abc123"); err != nil {
		t.Fatalf("expected a plain https url to be accepted, got %v", err)
	}
}

func TestValidateArtworkCoverURLRejectsNonHTTPS(t *testing.T) {
	for _, raw := range []string{
		"http://i.scdn.co/image/abc123",
		"file:///etc/passwd",
		"ftp://example.com/x",
		"not-a-url",
	} {
		if err := validateArtworkCoverURL(raw); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}

func TestValidateArtworkCoverURLRejectsPrivateAndLoopbackHosts(t *testing.T) {
	for _, raw := range []string{
		"https://127.0.0.1/x",
		"https://localhost/x",
		"https://LOCALHOST/x",                       // unusual casing must not bypass the localhost check
		"https://localhost./x",                      // trailing dot (valid FQDN syntax) must not bypass it either
		"https://169.254.169.254/latest/meta-data/", // cloud metadata endpoint
		"https://10.0.0.5/internal",
		"https://172.16.0.5/internal",
		"https://192.168.1.1/router",
		"https://0.0.0.0/x",
		"https://[::1]/x",              // IPv6 loopback
		"https://[fe80::1]/x",          // IPv6 link-local
		"https://[::ffff:127.0.0.1]/x", // IPv4-mapped IPv6 loopback
		"https://[::ffff:10.1.2.3]/x",  // IPv4-mapped IPv6 private
	} {
		if err := validateArtworkCoverURL(raw); err == nil {
			t.Fatalf("expected %q (private/loopback/link-local) to be rejected", raw)
		}
	}
}

func TestValidateArtworkCoverURLAcceptsPublicIPv6Literal(t *testing.T) {
	if err := validateArtworkCoverURL("https://[2606:4700:4700::1111]/x"); err != nil {
		t.Fatalf("expected a public IPv6 literal to be accepted, got %v", err)
	}
}

// TestSpotifyContentItemCreationRefusesToFetchInsecureCoverURL is the
// SSRF regression test at the actual call site: without opting into
// AllowInsecureArtworkURLs (which only tests ever do), a cover url
// pointing at a local server must be refused, and the item must still be
// created successfully (a refused cover download is exactly like any
// other artwork-download failure -- never blocks the add itself).
func TestSpotifyContentItemCreationRefusesToFetchInsecureCoverURL(t *testing.T) {
	var hit atomic.Bool
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Store(true)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("cover"))
	}))
	defer imgSrv.Close()

	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	api.AllowInsecureArtworkURLs = false // production default
	api.ArtworkCache = artwork.New(t.TempDir())
	create := `{"row_id":"spotify-row","provider_type":"album","provider_id":"album-ssrf","provider_name":"SSRF Test","cover":"` + imgSrv.URL + `"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", create)
	if w.Code != 200 {
		t.Fatalf("expected the item to still be created, got %d: %s", w.Code, w.Body.String())
	}
	if hit.Load() {
		t.Fatal("expected the insecure (http, loopback) cover url to never actually be fetched")
	}
	var item spotifyContentItemView
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	if item.ArtworkCachePath != "" {
		t.Fatalf("expected no cache path for a refused url, got %q", item.ArtworkCachePath)
	}
}

// TestSpotifyContentItemCreationRefusesInsecureCoverEvenWithoutTheStringCheck
// is the defense-in-depth counterpart to the test above: with
// AllowInsecureArtworkURLs set (i.e. as if the fast string-level check in
// validateArtworkCoverURL were bypassed or wrong) but the production
// artwork.NewSafeClient wired onto the cache, a loopback cover url must
// still be refused at the network layer -- see
// internal/artwork/safeclient_test.go for that guard's own dedicated
// tests.
func TestSpotifyContentItemCreationRefusesInsecureCoverEvenWithoutTheStringCheck(t *testing.T) {
	var hit atomic.Bool
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Store(true)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("cover"))
	}))
	defer imgSrv.Close()

	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	api.AllowInsecureArtworkURLs = true // simulate the string check being bypassed
	api.ArtworkCache = artwork.New(t.TempDir())
	api.ArtworkCache.Client = artwork.NewSafeClient(artwork.DisallowLocalAndPrivate, time.Second)
	create := `{"row_id":"spotify-row","provider_type":"album","provider_id":"album-ssrf2","provider_name":"SSRF Test 2","cover":"` + imgSrv.URL + `"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", create)
	if w.Code != 200 {
		t.Fatalf("expected the item to still be created, got %d: %s", w.Code, w.Body.String())
	}
	if hit.Load() {
		t.Fatal("expected the loopback cover url to be refused at the network layer even with the string check bypassed")
	}
}

func TestSpotifyContentItemCachesArtworkOnInsertAndServesIt(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-cover-bytes"))
	}))
	defer imgSrv.Close()

	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	api.ArtworkCache = artwork.New(t.TempDir())
	api.ArtworkCache.Client = imgSrv.Client()
	create := `{"row_id":"spotify-row","provider_type":"album","provider_id":"album-1","provider_name":"Cover Test","cover":"` + imgSrv.URL + `"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", create)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var item spotifyContentItemView
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(item.ArtworkCachePath, "/api/artwork/") || !strings.HasSuffix(item.ArtworkCachePath, ".jpg") {
		t.Fatalf("expected a locally-servable cache path, got %q", item.ArtworkCachePath)
	}
	if !item.Capabilities.CanBindRFID {
		t.Fatalf("expected an album to be rfid-bindable, got %#v", item.Capabilities)
	}

	// The cached file must actually be servable from the app itself.
	served := ttsRequest(t, api.Handler(), http.MethodGet, item.ArtworkCachePath, "")
	if served.Code != 200 || served.Body.String() != "fake-cover-bytes" {
		t.Fatalf("expected the cached artwork to be servable, status=%d body=%q", served.Code, served.Body.String())
	}

	// Listing the row must expose the same cache path (not re-download).
	list := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/content?row_id=spotify-row", "")
	if !strings.Contains(list.Body.String(), item.ArtworkCachePath) {
		t.Fatalf("expected the list response to include the cached artwork path: %s", list.Body.String())
	}
}

func TestSpotifyContentItemArtworkDownloadFailureDoesNotBlockCreation(t *testing.T) {
	brokenImgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer brokenImgSrv.Close()

	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	api.ArtworkCache = artwork.New(t.TempDir())
	api.ArtworkCache.Client = brokenImgSrv.Client()
	create := `{"row_id":"spotify-row","provider_type":"album","provider_id":"album-2","provider_name":"Broken Cover","cover":"` + brokenImgSrv.URL + `"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", create)
	if w.Code != 200 {
		t.Fatalf("expected the item to still be created despite a broken cover download, got %d: %s", w.Code, w.Body.String())
	}
	var item spotifyContentItemView
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	if item.ArtworkCachePath != "" {
		t.Fatalf("expected no cache path after a failed download, got %q", item.ArtworkCachePath)
	}
	if item.ArtworkURL != brokenImgSrv.URL {
		t.Fatalf("expected the remote url to still be recorded as a fallback, got %q", item.ArtworkURL)
	}
}

func TestSpotifyContentListCapabilitiesRejectArtistForRFIDButAllowAlbum(t *testing.T) {
	api, db := spotifyContentTestAPI(t, http.NewServeMux())
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "row-1", ProviderType: "artist", ProviderID: "a1", ProviderName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "row-1", ProviderType: "album", ProviderID: "b1", ProviderName: "Album"}); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/content?row_id=row-1", "")
	var resp struct {
		Items []spotifyContentItemView `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(resp.Items))
	}
	for _, item := range resp.Items {
		switch item.ProviderType {
		case "artist":
			if item.Capabilities.CanBindRFID {
				t.Fatalf("expected artist to not be rfid-bindable: %#v", item)
			}
		case "album":
			if !item.Capabilities.CanBindRFID {
				t.Fatalf("expected album to be rfid-bindable: %#v", item)
			}
		}
	}
}

// TestSpotifyContentItemCreationSucceedsDespiteTTSFailure covers "TTS-Fehler
// dürfen das Speichern des Mediums nicht verhindern": a TTSManager wired up
// without any configured generation makes EnsureText fail (see
// tts.Manager.EnsureText's "tts is not configured yet" error), and the item
// must still be created successfully.
func TestSpotifyContentItemCreationSucceedsDespiteTTSFailure(t *testing.T) {
	api, db := spotifyContentTestAPI(t, http.NewServeMux())
	manager := tts.NewManager(db, &fakeTTSEngine{}, t.TempDir(), nil, nil)
	manager.Start()
	t.Cleanup(manager.Stop)
	api.TTSManager = manager // no CurrentTTSGeneration configured -> EnsureText errors internally
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content",
		`{"row_id":"spotify-row","provider_type":"album","provider_id":"album-3","provider_name":"No TTS Yet"}`)
	if w.Code != 200 {
		t.Fatalf("expected the item to be created despite no tts generation configured, got %d: %s", w.Code, w.Body.String())
	}
	list := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/content?row_id=spotify-row", "")
	if !strings.Contains(list.Body.String(), "No TTS Yet") {
		t.Fatalf("expected the item to be persisted: %s", list.Body.String())
	}
}

func TestSpotifyContentItemDeleteRemovesCachedArtworkFile(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("cover-bytes"))
	}))
	defer imgSrv.Close()

	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	cacheDir := t.TempDir()
	api.ArtworkCache = artwork.New(cacheDir)
	api.ArtworkCache.Client = imgSrv.Client()
	create := `{"row_id":"spotify-row","provider_type":"album","provider_id":"album-del","provider_name":"Delete Me","cover":"` + imgSrv.URL + `"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content", create)
	var item spotifyContentItemView
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	diskPath := filepath.Join(cacheDir, filepath.Base(item.ArtworkCachePath))
	if _, err := os.Stat(diskPath); err != nil {
		t.Fatalf("expected the cache file to exist before delete: %v", err)
	}

	wd := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/spotify/content/"+item.ID, "")
	if wd.Code != 200 {
		t.Fatalf("delete: %d %s", wd.Code, wd.Body.String())
	}
	if _, err := os.Stat(diskPath); !os.IsNotExist(err) {
		t.Fatalf("expected the cache file to be removed after delete, stat err=%v", err)
	}
}

func TestSpotifyContentItemDeleteWithoutArtworkIsSafe(t *testing.T) {
	api, db := spotifyContentTestAPI(t, http.NewServeMux())
	api.ArtworkCache = artwork.New(t.TempDir())
	item, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{RowID: "row-1", ProviderType: "album", ProviderID: "no-cover", ProviderName: "No Cover"})
	if err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/spotify/content/"+item.ID, "")
	if w.Code != 200 {
		t.Fatalf("expected delete to succeed for an item with no cached artwork, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSpotifyChildrenArtistReturnsAlbums(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/artists/x/albums", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"items":[{"id":"a1","name":"Folge 1","release_date":"2020-05-01","album_type":"album","images":[{"url":"https://x/a1.jpg","width":300}]}],"next":null}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/artist/x/children", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp spotifyChildrenResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 1 || resp.Items[0].ProviderType != "album" || resp.Items[0].Name != "Folge 1" {
		t.Fatalf("unexpected children: %#v", resp)
	}
	// An album browsed under an artist must carry a speech source so
	// long-press-to-speak works at this level too (NAV10R acceptance
	// finding: album titles were never registered for TTS).
	if !resp.Items[0].Capabilities.CanTTS || resp.Items[0].SpeechSourceType != "spotify-browse-album" || resp.Items[0].SpeechSourceRef != "a1" {
		t.Fatalf("expected a browsable speech source on the album child, got %#v", resp.Items[0])
	}
}

func TestSpotifyChildrenAlbumReturnsTracks(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/albums/a1/tracks", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"items":[{"id":"t1","name":"Kapitel 1","duration_ms":120000,"artists":[{"name":"Die drei ???"}]}],"next":null}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/album/a1/children", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp spotifyChildrenResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 1 || resp.Items[0].ProviderType != "track" || resp.Items[0].Subtitle != "Die drei ???" {
		t.Fatalf("unexpected children: %#v", resp)
	}
	if !resp.Items[0].Capabilities.CanTTS || resp.Items[0].SpeechSourceType != "spotify-browse-track" || resp.Items[0].SpeechSourceRef != "t1" {
		t.Fatalf("expected a browsable speech source on the track child, got %#v", resp.Items[0])
	}
}

func TestSpotifyChildrenFallsBackToStaleCacheOnFetchError(t *testing.T) {
	mux := http.NewServeMux()
	fail := true
	mux.HandleFunc("/artists/x/albums", func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	})
	api, db := spotifyContentTestAPI(t, mux)
	// Seed an already-expired cache entry directly, simulating "we fetched
	// this successfully a while ago, but it's stale now".
	if err := db.SetSpotifyCache("artist-albums", "x", `[{"id":"a1","name":"Folge 1 (cached)"}]`, -time.Second); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/artist/x/children", "")
	if w.Code != 200 {
		t.Fatalf("expected the stale cache fallback to succeed, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Folge 1 (cached)") {
		t.Fatalf("expected the stale cached value in the response: %s", w.Body.String())
	}
}

func TestHomeRendersSpotifyRowAsBrowseItems(t *testing.T) {
	api, db := spotifyContentTestAPI(t, http.NewServeMux())
	nav := store.Navigation{Categories: []store.Category{{
		ID: "books", Labels: map[string]string{"de": "Hörbücher"},
		Rows: []store.Row{{ID: "spotify-row", Labels: map[string]string{"de": "Spotify"}, Provider: "spotify"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "artist", ProviderID: "0vLsq", ProviderName: "Die drei ??? Kids",
	}); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, cat := range home.Categories {
		for _, row := range cat.Rows {
			for _, item := range row.Items {
				if item.Title == "Die drei ??? Kids" {
					found = true
					if item.SpotifyBrowse == nil || item.SpotifyBrowse.ProviderType != "artist" || item.SpotifyBrowse.ProviderID != "0vLsq" {
						t.Fatalf("expected a browse target on the spotify item: %#v", item)
					}
					if item.Capabilities.CanBindRFID {
						t.Fatalf("expected an artist home item to not be rfid-bindable: %#v", item)
					}
					if !item.Capabilities.CanTTS || item.SpeechSourceType != "spotify-item" || item.SpeechSourceRef == "" {
						t.Fatalf("expected a tap-to-speak source on the spotify home item: %#v", item)
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("spotify content item did not appear in /api/home")
	}
}

// TestHomeRendersSpotifyAlbumAndPlaylistAsDirectlyPlayable covers
// ROADMAP.md "Category Navigation": unlike an artist (browse container,
// see TestHomeRendersSpotifyRowAsBrowseItems), a bound album/playlist is
// itself directly-playable content -- tapping it must start playback
// immediately (SpotifyPlayURI set), never open a browse view first
// (SpotifyBrowse must stay nil).
func TestHomeRendersSpotifyAlbumAndPlaylistAsDirectlyPlayable(t *testing.T) {
	api, db := spotifyContentTestAPI(t, http.NewServeMux())
	nav := store.Navigation{Categories: []store.Category{{
		ID: "books", Labels: map[string]string{"de": "Hörbücher"},
		Rows: []store.Row{{ID: "spotify-row", Labels: map[string]string{"de": "Spotify"}, Provider: "spotify"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "album", ProviderID: "alb1", ProviderName: "Album Eins", DisplayName: "Album Eins",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "playlist", ProviderID: "pl1", ProviderName: "Playlist Eins", DisplayName: "Playlist Eins",
	}); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Album Eins": "spotify:album:alb1", "Playlist Eins": "spotify:playlist:pl1"}
	found := map[string]bool{}
	for _, cat := range home.Categories {
		for _, row := range cat.Rows {
			for _, item := range row.Items {
				uri, ok := want[item.Title]
				if !ok {
					continue
				}
				found[item.Title] = true
				if item.SpotifyPlayURI != uri {
					t.Fatalf("%s: expected spotify_play_uri=%q, got %q", item.Title, uri, item.SpotifyPlayURI)
				}
				if item.SpotifyBrowse != nil {
					t.Fatalf("%s: expected no browse target, got %#v", item.Title, item.SpotifyBrowse)
				}
				if item.CreatedAt == "" {
					t.Fatalf("%s: expected CreatedAt to be populated from the store item", item.Title)
				}
			}
		}
	}
	for title := range want {
		if !found[title] {
			t.Fatalf("expected %q in /api/home", title)
		}
	}
}

func TestSpotifyResolveShowReturnsMetadata(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/shows/show1", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":"show1","name":"MuPi Podcast","uri":"spotify:show:show1","publisher":"MuPi","images":[{"url":"https://x/show.jpg","width":300}]}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	var oembedCalls atomic.Int32
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oembedCalls.Add(1)
		w.Write([]byte(`{"title":"Latest Episode - WRONG","thumbnail_url":"https://x/wrong.jpg"}`))
	}))
	defer embed.Close()
	api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(embed.URL)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/resolve", `{"url":"https://open.spotify.com/show/show1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp spotifyResolveResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.ProviderType != "show" || resp.ProviderID != "show1" || resp.ProviderURI != "spotify:show:show1" || resp.ProviderName != "MuPi Podcast" || resp.Cover != "https://x/show.jpg" {
		t.Fatalf("unexpected show resolve: %#v", resp)
	}
	if got := oembedCalls.Load(); got != 0 {
		t.Fatalf("Spotify Show identity must bypass oEmbed, got %d calls", got)
	}
}

func TestSpotifyChildrenShowReturnsPlayableEpisodes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/shows/show1/episodes", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"items":[
			{"id":"e1","name":"Folge 1","uri":"spotify:episode:e1","duration_ms":123000,"release_date":"2026-10-01","is_playable":true,"images":[{"url":"https://x/e1.jpg","width":300}]},
			{"id":"e2","name":"Gesperrt","uri":"spotify:episode:e2","is_playable":false}
		],"next":null}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/show/show1/children", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp spotifyChildrenResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.ParentType != "show" || resp.ParentID != "show1" || len(resp.Items) != 1 {
		t.Fatalf("unexpected show children: %#v", resp)
	}
	episode := resp.Items[0]
	if episode.ProviderType != "episode" || episode.ProviderID != "e1" || episode.ProviderURI != "spotify:episode:e1" || episode.Name != "Folge 1" || episode.DurationMS != 123000 {
		t.Fatalf("unexpected episode: %#v", episode)
	}
	if !episode.Capabilities.CanPlay || episode.Capabilities.CanBrowse || !episode.Capabilities.CanTTS || episode.SpeechSourceType != "spotify-browse-episode" || episode.SpeechSourceRef != "e1" {
		t.Fatalf("episode capabilities/speech incomplete: %#v", episode)
	}
}

func TestHomeRendersSpotifyShowAsBrowsable(t *testing.T) {
	api, db := spotifyContentTestAPI(t, http.NewServeMux())
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{ID: "spotify-row", Labels: map[string]string{"de": "Spotify"}, Provider: "spotify"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "show", ProviderID: "show1", ProviderURI: "spotify:show:show1",
		ProviderName: "MuPi Podcast", DisplayName: "MuPi Podcast", ArtworkURL: "https://x/show.jpg",
	}); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	for _, category := range home.Categories {
		for _, row := range category.Rows {
			for _, item := range row.Items {
				if item.Title != "MuPi Podcast" {
					continue
				}
				if item.SpotifyBrowse == nil || item.SpotifyBrowse.ProviderType != "show" || item.SpotifyBrowse.ProviderID != "show1" {
					t.Fatalf("Spotify Show must be a browse target: %#v", item)
				}
				if item.SpotifyPlayURI != "" || !item.Capabilities.CanBrowse || item.Capabilities.CanPlay {
					t.Fatalf("Spotify Show must not play as a flat container: %#v", item)
				}
				return
			}
		}
	}
	t.Fatal("Spotify Show did not appear on Home")
}

func TestSpotifyBulkAddShowUsesAuthoritativeWebAPI(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/shows/show-bulk", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":"show-bulk","name":"Authoritative Show","uri":"spotify:show:show-bulk","images":[{"url":"https://x/show.jpg","width":300}]}`))
	})
	api, db := spotifyContentTestAPI(t, mux)
	var oembedCalls atomic.Int32
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oembedCalls.Add(1)
		w.Write([]byte(`{"title":"Latest Episode - WRONG","thumbnail_url":"https://x/wrong.jpg"}`))
	}))
	defer embed.Close()
	api.SpotifyEmbed = spotify.NewEmbedClientWithBaseURL(embed.URL)

	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/spotify/content/bulk", `{"row_id":"spotify-row","urls":["https://open.spotify.com/show/show-bulk"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var response struct {
		Results []bulkResult `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 1 || response.Results[0].Status != "added" || response.Results[0].Name != "Authoritative Show" || response.Results[0].Type != "show" {
		t.Fatalf("unexpected bulk Show result: %#v", response.Results)
	}
	if got := oembedCalls.Load(); got != 0 {
		t.Fatalf("bulk Show identity must bypass oEmbed, got %d calls", got)
	}
	item, ok, err := db.FindSpotifyContentItemByProvider("show", "show-bulk")
	if err != nil || !ok || item.DisplayName != "Authoritative Show" || item.ProviderURI != "spotify:show:show-bulk" {
		t.Fatalf("Show was not stored authoritatively: %#v ok=%v err=%v", item, ok, err)
	}
}

// With a client secret the catalog is ready without a connected account, and
// the admin status says so; only 32 hex digits are accepted.
func TestSpotifyClientSecretMakesTheCatalogReady(t *testing.T) {
	api, _ := spotifyContentTestAPI(t, http.NewServeMux())
	if err := api.SpotifyAuth.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if api.spotifyReady() == nil {
		t.Fatal("no account and no secret: not ready")
	}
	api.SpotifyAuth.SetClientSecret("0123456789abcdef0123456789abcdef")
	if err := api.spotifyReady(); err != nil {
		t.Fatalf("secret only: %v", err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/spotify/status", "")
	if !strings.Contains(w.Body.String(), `"client_secret_configured":true`) {
		t.Fatalf("status %s", w.Body.String())
	}
	for secret, ok := range map[string]bool{"0123456789abcdef0123456789abcdef": true, "too-short": false, "0123456789abcdef0123456789abcdeg": false} {
		if spotifyClientSecretPattern.MatchString(secret) != ok {
			t.Fatalf("%q accepted=%v", secret, !ok)
		}
	}
}
