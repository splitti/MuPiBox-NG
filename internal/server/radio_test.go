package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/artwork"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

func radioTestAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &API{Store: db, AllowInsecureArtworkURLs: true}, db
}

func TestValidateRadioStreamURLAcceptsHTTPAndHTTPS(t *testing.T) {
	for _, raw := range []string{"http://stream.example/live.mp3", "https://stream.example/live.mp3", "http://192.168.1.50:8000/stream"} {
		if err := validateRadioStreamURL(raw); err != nil {
			t.Fatalf("expected %q to be accepted (radio streams intentionally allow LAN hosts), got %v", raw, err)
		}
	}
}

func TestValidateRadioStreamURLRejectsDangerousSchemesAndEmptyHost(t *testing.T) {
	for _, raw := range []string{"file:///etc/passwd", "ftp://example.com/x", "not-a-url", "http://", ""} {
		if err := validateRadioStreamURL(raw); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}

func TestNormalizeRadioBrowserFaviconUpgradesHTTPAndRejectsUnsafeURLs(t *testing.T) {
	if got := normalizeRadioBrowserFavicon("http://example.com/logo.png"); got != "https://example.com/logo.png" {
		t.Fatalf("expected HTTP favicon to upgrade to HTTPS, got %q", got)
	}
	if got := normalizeRadioBrowserFavicon("https://example.com/logo.png"); got != "https://example.com/logo.png" {
		t.Fatalf("unexpected HTTPS favicon normalization %q", got)
	}
	for _, raw := range []string{"", "file:///tmp/logo.png", "https://127.0.0.1/logo.png", "https://localhost/logo.png"} {
		if got := normalizeRadioBrowserFavicon(raw); got != "" {
			t.Fatalf("expected unsafe favicon %q to be rejected, got %q", raw, got)
		}
	}
}

func TestRadioSearchUsesRadioBrowserAndReturnsAddableStations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/stations/search" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("name"); got != "WDR 2" {
			t.Fatalf("unexpected search query %q", got)
		}
		if r.URL.Query().Get("hidebroken") != "true" || r.URL.Query().Get("order") != "clickcount" || r.URL.Query().Get("reverse") != "true" {
			t.Fatalf("missing Radio Browser search quality filters: %s", r.URL.RawQuery)
		}
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "MuPiBox-NG/") {
			t.Fatalf("unexpected user agent %q", got)
		}
		_, _ = w.Write([]byte(`[
			{
				"stationuuid":"station-1",
				"name":"WDR 2 Rhein und Ruhr",
				"url":"http://fallback.example/live",
				"url_resolved":"https://stream.example/wdr2",
				"favicon":"https://example.invalid/wdr2.png",
				"country":"Germany",
				"countrycode":"DE",
				"state":"North Rhine-Westphalia",
				"language":"german",
				"codec":"MP3",
				"bitrate":128,
				"votes":23,
				"clickcount":1200,
				"lastcheckok":1
			},
			{
				"stationuuid":"broken-url",
				"name":"Invalid",
				"url_resolved":"file:///etc/passwd",
				"lastcheckok":1
			}
		]`))
	}))
	defer srv.Close()

	oldBase := radioBrowserAPIBase
	radioBrowserAPIBase = srv.URL
	t.Cleanup(func() { radioBrowserAPIBase = oldBase })

	api, _ := radioTestAPI(t)
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/radio/search?q=WDR+2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Provider string            `json:"provider"`
		Items    []radioSearchItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Provider != "radio-browser" || len(response.Items) != 1 {
		t.Fatalf("unexpected search response: %#v", response)
	}
	item := response.Items[0]
	if item.Name != "WDR 2 Rhein und Ruhr" || item.StreamURL != "https://stream.example/wdr2" ||
		item.CountryCode != "DE" || item.Codec != "MP3" || item.Bitrate != 128 ||
		item.Cover != "https://example.invalid/wdr2.png" {
		t.Fatalf("unexpected station: %#v", item)
	}
}

func TestRadioSearchRejectsTooShortQueries(t *testing.T) {
	api, _ := radioTestAPI(t)
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/radio/search?q=W", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short query, got %d: %s", w.Code, w.Body.String())
	}
}

func TestPrepareRadioSearchArtworkCachesLocalPreview(t *testing.T) {
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("fake-png-bytes"))
	}))
	defer imageServer.Close()

	api, _ := radioTestAPI(t)
	api.ArtworkCache = artwork.New(t.TempDir())
	api.ArtworkCache.Client = imageServer.Client()
	items := []radioSearchItem{{StationUUID: "station-1", Name: "Test Radio", Cover: imageServer.URL + "/logo.png"}}
	api.prepareRadioSearchArtwork(context.Background(), items)
	if !strings.HasPrefix(items[0].CoverPreview, "/api/artwork/") {
		t.Fatalf("expected local cached preview, got %#v", items[0])
	}
	served := ttsRequest(t, api.Handler(), http.MethodGet, items[0].CoverPreview, "")
	if served.Code != http.StatusOK || served.Body.Len() == 0 {
		t.Fatalf("cached preview not servable: status=%d body=%q", served.Code, served.Body.String())
	}
}

func TestRadioHomepageIconCandidatesResolveRelativeIcons(t *testing.T) {
	body := []byte(`<html><head><link rel="stylesheet" href="/style.css"><link rel="icon" type="image/png" href="/assets/icon-192.png"><link rel="apple-touch-icon" href="icons/touch.png"></head></html>`)
	got := radioHomepageIconCandidates("https://radio.example/path/page", body)
	want := []string{"https://radio.example/assets/icon-192.png", "https://radio.example/path/icons/touch.png"}
	if len(got) != len(want) {
		t.Fatalf("unexpected icon candidates %#v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidate %d=%q want %q", i, got[i], want[i])
		}
	}
}

func TestRadioStationCRUDViaHTTP(t *testing.T) {
	api, _ := radioTestAPI(t)
	create := `{"row_id":"radio-row","name":"wdr2","display_name":"WDR 2","stream_url":"http://stream.example/live"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations", create)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var station store.RadioStation
	if err := json.Unmarshal(w.Body.Bytes(), &station); err != nil {
		t.Fatal(err)
	}

	wl := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/radio/stations?row_id=radio-row", "")
	if wl.Code != 200 || !strings.Contains(wl.Body.String(), "WDR 2") {
		t.Fatalf("list: %d %s", wl.Code, wl.Body.String())
	}

	wr := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/radio/stations/"+station.ID, `{"display_name":"WDR 2 Renamed","stream_url":"http://stream.example/live2"}`)
	if wr.Code != 200 {
		t.Fatalf("rename: %d %s", wr.Code, wr.Body.String())
	}
	wl2 := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/radio/stations?row_id=radio-row", "")
	if !strings.Contains(wl2.Body.String(), "WDR 2 Renamed") || !strings.Contains(wl2.Body.String(), "live2") {
		t.Fatalf("rename must apply: %s", wl2.Body.String())
	}

	wd := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/radio/stations/"+station.ID, "")
	if wd.Code != 200 {
		t.Fatalf("delete: %d %s", wd.Code, wd.Body.String())
	}
	wl3 := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/radio/stations?row_id=radio-row", "")
	if !strings.Contains(wl3.Body.String(), `"items":[]`) {
		t.Fatalf("expected empty list after delete: %s", wl3.Body.String())
	}
}

func TestRadioStationCreateRejectsInvalidStreamURL(t *testing.T) {
	api, _ := radioTestAPI(t)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations",
		`{"row_id":"radio-row","display_name":"Bad","stream_url":"file:///etc/passwd"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an invalid stream url, got %d: %s", w.Code, w.Body.String())
	}
}

func TestRadioStationCreateRejectsOversizedBody(t *testing.T) {
	api, _ := radioTestAPI(t)
	huge := strings.Repeat("a", maxJSONRequestBody+1)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations",
		`{"row_id":"radio-row","display_name":"`+huge+`","stream_url":"http://stream.example/live"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an oversized body, got %d", w.Code)
	}
}

func TestRadioStationUpdateRejectsInvalidStreamURL(t *testing.T) {
	api, db := radioTestAPI(t)
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/radio/stations/"+station.ID,
		`{"display_name":"WDR 2","stream_url":"file:///etc/passwd"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an invalid stream url, got %d: %s", w.Code, w.Body.String())
	}
}

func TestRadioStationCreateRegistersLowPriorityTTSJob(t *testing.T) {
	api, db := radioTestAPI(t)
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
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations",
		`{"row_id":"radio-row","display_name":"WDR 2","stream_url":"http://stream.example/live"}`)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	// As with TestSpotifyContentItemRegistersLowPriorityTTSJob: without a
	// configured TTS generation EnsureText silently no-ops -- this only
	// asserts the create call site never errors from wiring in the call.
}

// TestRadioStationCreationSucceedsDespiteTTSFailure covers "TTS-Fehler
// dürfen das Speichern der Station nicht verhindern", mirroring
// TestSpotifyContentItemCreationSucceedsDespiteTTSFailure: a TTSManager
// with no configured generation makes EnsureText fail internally, but the
// station must still be created and listed.
func TestRadioStationCreationSucceedsDespiteTTSFailure(t *testing.T) {
	api, db := radioTestAPI(t)
	manager := tts.NewManager(db, &fakeTTSEngine{}, t.TempDir(), nil, nil)
	manager.Start()
	t.Cleanup(manager.Stop)
	api.TTSManager = manager
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations",
		`{"row_id":"radio-row","display_name":"No TTS Yet","stream_url":"http://stream.example/live"}`)
	if w.Code != 200 {
		t.Fatalf("expected the station to be created despite no tts generation configured, got %d: %s", w.Code, w.Body.String())
	}
	list := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/radio/stations?row_id=radio-row", "")
	if !strings.Contains(list.Body.String(), "No TTS Yet") {
		t.Fatalf("expected the station to be persisted: %s", list.Body.String())
	}
}

func TestRadioStationCachesArtworkOnInsertAndServesIt(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("fake-logo-bytes"))
	}))
	defer imgSrv.Close()

	api, _ := radioTestAPI(t)
	api.ArtworkCache = artwork.New(t.TempDir())
	api.ArtworkCache.Client = imgSrv.Client()
	create := `{"row_id":"radio-row","display_name":"WDR 2","stream_url":"http://stream.example/live","cover":"` + imgSrv.URL + `"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations", create)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var view map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	cachePath, _ := view["artwork_cache_path"].(string)
	if !strings.HasPrefix(cachePath, "/api/artwork/") {
		t.Fatalf("expected a locally-servable cache path, got %q", cachePath)
	}
	served := ttsRequest(t, api.Handler(), http.MethodGet, cachePath, "")
	if served.Code != 200 || served.Body.String() != "fake-logo-bytes" {
		t.Fatalf("expected the cached artwork to be servable, status=%d body=%q", served.Code, served.Body.String())
	}
}

// TestRadioStationArtworkOptionalAndFailureDoesNotBlockCreation covers two
// cases at once: no cover url at all, and a cover url whose download
// fails -- neither may prevent the station itself from being created.
func TestRadioStationArtworkOptionalAndFailureDoesNotBlockCreation(t *testing.T) {
	api, _ := radioTestAPI(t)
	api.ArtworkCache = artwork.New(t.TempDir())
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations",
		`{"row_id":"radio-row","display_name":"No Cover","stream_url":"http://stream.example/live"}`)
	if w.Code != 200 {
		t.Fatalf("expected creation without a cover to succeed, got %d: %s", w.Code, w.Body.String())
	}
	var view map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view["artwork_cache_path"] != "" {
		t.Fatalf("expected no cache path without a cover url, got %v", view["artwork_cache_path"])
	}

	brokenImgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer brokenImgSrv.Close()
	w2 := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations",
		`{"row_id":"radio-row","display_name":"Broken Cover","stream_url":"http://stream.example/live2","cover":"`+brokenImgSrv.URL+`"}`)
	if w2.Code != 200 {
		t.Fatalf("expected creation despite a broken cover download to succeed, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestRadioStationCoverCanBeUploadedReplacedAndRemoved(t *testing.T) {
	api, db := radioTestAPI(t)
	cacheDir := t.TempDir()
	api.ArtworkCache = artwork.New(cacheDir)
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{
		Name: "oberhausen", DisplayName: "Radio Oberhausen", StreamURL: "https://stream.example/live",
	})
	if err != nil {
		t.Fatal(err)
	}

	upload := func(c color.RGBA) map[string]any {
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		var pngBody bytes.Buffer
		if err := png.Encode(&pngBody, img); err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("cover", "cover.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(pngBody.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/admin/radio/stations/"+station.ID+"/cover", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		rec := httptest.NewRecorder()
		api.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("cover upload: %d %s", rec.Code, rec.Body.String())
		}
		var view map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}

	first := upload(color.RGBA{R: 255, A: 255})
	firstPath, _ := first["artwork_cache_path"].(string)
	if !strings.HasPrefix(firstPath, "/api/artwork/") || !strings.HasSuffix(firstPath, ".png") {
		t.Fatalf("unexpected uploaded artwork path %q", firstPath)
	}
	firstDisk := filepath.Join(cacheDir, filepath.Base(firstPath))
	firstBytes, err := os.ReadFile(firstDisk)
	if err != nil || len(firstBytes) == 0 {
		t.Fatalf("uploaded cover missing: %v", err)
	}

	second := upload(color.RGBA{G: 255, A: 255})
	secondPath, _ := second["artwork_cache_path"].(string)
	if secondPath != firstPath {
		t.Fatalf("same radio station should keep stable artwork path, first=%q second=%q", firstPath, secondPath)
	}
	secondBytes, err := os.ReadFile(firstDisk)
	if err != nil || bytes.Equal(firstBytes, secondBytes) {
		t.Fatalf("expected uploaded cover contents to be replaced, err=%v", err)
	}

	remove := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/radio/stations/"+station.ID+"/cover", "")
	if remove.Code != http.StatusOK {
		t.Fatalf("cover delete: %d %s", remove.Code, remove.Body.String())
	}
	if _, err := os.Stat(firstDisk); !os.IsNotExist(err) {
		t.Fatalf("expected uploaded cover file to be removed, stat err=%v", err)
	}
	stored, ok, err := db.GetRadioStationByID(station.ID)
	if err != nil || !ok {
		t.Fatalf("load station after cover removal: ok=%v err=%v", ok, err)
	}
	if stored.ArtworkURL != "" || stored.ArtworkCachePath != "" {
		t.Fatalf("expected cover fields cleared, got %#v", stored)
	}
}

func TestRadioStationDeleteRemovesCachedArtworkFile(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("logo-bytes"))
	}))
	defer imgSrv.Close()

	api, _ := radioTestAPI(t)
	cacheDir := t.TempDir()
	api.ArtworkCache = artwork.New(cacheDir)
	api.ArtworkCache.Client = imgSrv.Client()
	create := `{"row_id":"radio-row","display_name":"Delete Me","stream_url":"http://stream.example/live","cover":"` + imgSrv.URL + `"}`
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/radio/stations", create)
	var view map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	id, _ := view["id"].(string)
	cachePath, _ := view["artwork_cache_path"].(string)
	diskPath := filepath.Join(cacheDir, filepath.Base(cachePath))
	if _, err := os.Stat(diskPath); err != nil {
		t.Fatalf("expected the cache file to exist before delete: %v", err)
	}

	wd := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/radio/stations/"+id, "")
	if wd.Code != 200 {
		t.Fatalf("delete: %d %s", wd.Code, wd.Body.String())
	}
	if _, err := os.Stat(diskPath); !os.IsNotExist(err) {
		t.Fatalf("expected the cache file to be removed after delete, stat err=%v", err)
	}
}

func TestRadioStationDeleteWithoutArtworkIsSafe(t *testing.T) {
	api, db := radioTestAPI(t)
	api.ArtworkCache = artwork.New(t.TempDir())
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "no-cover", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/radio/stations/"+station.ID, "")
	if w.Code != 200 {
		t.Fatalf("expected delete to succeed for a station with no cached artwork, got %d: %s", w.Code, w.Body.String())
	}
}

// TestHomeRendersRadioRowAsPlayableItems is the /api/home rendering
// contract: title, cover, provider, and the capability matrix from
// CapabilitiesForKind("radio-station") (can_play, never can_browse,
// can_bind_rfid, can_tts) all have to show up exactly like every other
// playable Home item -- see docs "kein radiospezifischer QML-Pfad".
func TestHomeRendersRadioRowAsPlayableItems(t *testing.T) {
	api, db := radioTestAPI(t)
	nav := store.Navigation{Categories: []store.Category{{
		ID: "audio", Labels: map[string]string{"de": "Audio"},
		Rows: []store.Row{{ID: "radio-row", Labels: map[string]string{"de": "Radio"}, Provider: "radio"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"}); err != nil {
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
				if item.Title != "WDR 2" {
					continue
				}
				found = true
				if item.Kind != "radio-station" || item.Provider != "radio" {
					t.Fatalf("unexpected kind/provider: %#v", item)
				}
				if !item.Capabilities.CanPlay || item.Capabilities.CanBrowse || !item.Capabilities.CanBindRFID || !item.Capabilities.CanTTS {
					t.Fatalf("unexpected capability matrix: %#v", item.Capabilities)
				}
				if item.Command.Action != "radio" || item.Command.StreamURL != "http://stream.example/live" {
					t.Fatalf("unexpected command: %#v", item.Command)
				}
				if item.SpeechSourceType != "radio-station" || item.SpeechSourceRef == "" {
					t.Fatalf("expected a tap-to-speak source on the radio home item: %#v", item)
				}
			}
		}
	}
	if !found {
		t.Fatal("radio station did not appear in /api/home")
	}
}
