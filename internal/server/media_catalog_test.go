package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

const catalogPath = "/api/library/search?scope=catalog&source="

func catalogBody(t *testing.T, w *httptest.ResponseRecorder) (items []ProviderContentItem, code string) {
	t.Helper()
	var data struct {
		Items []ProviderContentItem `json:"items"`
		Code  string                `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatalf("%v: %s", err, w.Body.String())
	}
	return data.Items, data.Code
}

// Nothing is asked at the provider unless every rule allows it.
func TestMediaCatalogNeedsApproval(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"albums":{"items":[{"id":"a1","name":"Folge 1","uri":"spotify:album:a1","images":[],"artists":[{"name":"Hedda Hex"}]}]}}`))
	})
	api, db := spotifyContentTestAPI(t, mux)
	h := api.Handler()
	query := 0
	// A new query each time: a cached answer must not hide a missing check.
	search := func() (int, string) {
		query++
		w := ttsRequest(t, h, http.MethodGet, fmt.Sprintf("%sspotify&q=hedda%d", catalogPath, query), "")
		_, code := catalogBody(t, w)
		return w.Code, code
	}
	denied := func(name string, wantStatus int, wantCode string) {
		t.Helper()
		before := calls.Load()
		if status, code := search(); status != wantStatus || code != wantCode {
			t.Errorf("%s: got %d %q, want %d %q", name, status, code, wantStatus, wantCode)
		}
		if calls.Load() != before {
			t.Errorf("%s: the provider was asked", name)
		}
		if w := ttsRequest(t, h, http.MethodGet, "/api/library/spotify/search?q=hedda+hex", ""); w.Code != http.StatusForbidden {
			t.Errorf("%s: open Spotify search answered %d", name, w.Code)
		}
	}
	allowed := func(name string) {
		t.Helper()
		if status, code := search(); status != http.StatusOK {
			t.Errorf("%s: got %d %q", name, status, code)
		}
	}
	selectProfile := func(id string) {
		t.Helper()
		if _, err := api.changeParentProfile(parentProfileInput{Action: "select", ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	approve := func(profile string, ids string) int {
		return ttsRequest(t, h, http.MethodPut, "/api/admin/media-search/catalogs", `{"profile":"`+profile+`","catalogs":[`+ids+`]}`).Code
	}

	denied("search switched off", http.StatusForbidden, "")
	enableLibrarySearchTest(t, db)
	denied("default", http.StatusForbidden, "not_approved")

	runtime := store.NormalizeParentalRuntime(store.ParentalRuntimeState{})
	runtime.Profiles = map[string]store.ParentalProfile{
		"kid":   store.NormalizeParentalProfile(store.ParentalProfile{Name: "Kid"}),
		"picky": store.NormalizeParentalProfile(store.ParentalProfile{Name: "Picky", SpotifyRestricted: true}),
	}
	if err := db.SaveParentalRuntime(runtime); err != nil {
		t.Fatal(err)
	}
	api.parentalRuntimeMu.Lock()
	api.parentalRuntimeLoaded = false
	api.parentalRuntimeMu.Unlock()

	if code := approve("", `"spotify"`); code != http.StatusOK {
		t.Fatalf("approve: %d", code)
	}
	allowed("box approved")
	selectProfile("kid")
	denied("approval of the box does not count for a profile", http.StatusForbidden, "not_approved")
	for _, id := range []string{"kid", "picky"} {
		if code := approve(id, `"spotify","radio"`); code != http.StatusOK {
			t.Fatalf("approve %s: %d", id, code)
		}
	}
	allowed("profile approved")
	selectProfile("picky")
	denied("selected Spotify items only", http.StatusForbidden, "not_approved")

	selectProfile("kid")
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl = store.ParentalControlSettings{Enabled: true, AllowedStart: "00:00", AllowedEnd: "23:59", BlockedProviders: []string{"spotify"}}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	denied("provider blocked", http.StatusForbidden, "not_approved")

	if code := approve("", `"nonsense"`); code != http.StatusBadRequest {
		t.Errorf("unknown catalogue accepted: %d", code)
	}
	if code := approve("ghost", `"spotify"`); code != http.StatusNotFound {
		t.Errorf("unknown profile accepted: %d", code)
	}

	// In the bin a child keeps its approvals and nobody else gets its ID. Once
	// it is gone for good, so are they.
	selectProfile("")
	if _, err := api.changeParentProfile(parentProfileInput{Action: "delete", ID: "kid"}); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LoadMediaSearchCatalogs("kid"); err != nil || len(got) != 2 {
		t.Errorf("approvals lost in the bin: %v %v", got, err)
	}
	if _, err := api.changeParentProfile(parentProfileInput{Action: "upsert", ID: "kid", Name: "Other"}); err == nil || !strings.Contains(err.Error(), "in the bin") {
		t.Error("the ID of a child in the bin was given away")
	}
	if _, err := api.changeChild(childInput{Action: "purge", ID: "kid"}); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LoadMediaSearchCatalogs("kid"); err != nil || len(got) != 0 {
		t.Errorf("approvals survived the profile: %v %v", got, err)
	}
	if got, err := db.LoadMediaSearchCatalogs("picky"); err != nil || len(got) != 2 {
		t.Errorf("approvals of another profile lost: %v %v", got, err)
	}
}

func approvedSpotifyAPI(t *testing.T, search http.HandlerFunc) *API {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search", search)
	api, db := spotifyContentTestAPI(t, mux)
	enableLibrarySearchTest(t, db)
	if err := db.SaveMediaSearchCatalogs("", []string{"spotify"}); err != nil {
		t.Fatal(err)
	}
	return api
}

func TestMediaCatalogCachesAndKeepsQueriesOutOfTheDatabase(t *testing.T) {
	var calls atomic.Int32
	api := approvedSpotifyAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"artists":{"items":[{"id":"x1","name":"Hedda Hex","uri":"spotify:artist:x1"}]},"albums":{"items":[{"id":"a1","name":"Folge 1","uri":"spotify:album:a1","images":[],"artists":[{"name":"Hedda Hex"}]}]}}`))
	})
	h := api.Handler()
	for _, q := range []string{"Hedda+Hex", "hedda++hex", "HEDDA+HEX"} {
		w := ttsRequest(t, h, http.MethodGet, catalogPath+"spotify&q="+q, "")
		items, _ := catalogBody(t, w)
		if w.Code != http.StatusOK || len(items) != 2 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
		if items[0].BrowseTarget == nil || items[0].GroupKey != "artist|heddahex|" {
			t.Errorf("artist: %+v", items[0])
		}
		if items[1].PlaybackTarget == nil || items[1].PlaybackTarget.URI != "spotify:album:a1" || items[1].Creator != "Hedda Hex" || items[1].SearchKey != "spotify:play:spotify:album:a1" {
			t.Errorf("album: %+v", items[1])
		}
	}
	if calls.Load() != 1 {
		t.Errorf("repeated query asked %d times", calls.Load())
	}
	if _, found, _, _ := api.Store.GetSpotifyCache("search", "hedda hex"); found {
		t.Error("the display search stored the query")
	}
}

// Typing on must stop the request that is already running at the provider,
// and must not count as a failure of the provider.
func TestMediaCatalogStopsOutdatedSearch(t *testing.T) {
	started, stopped := make(chan struct{}, 1), make(chan struct{}, 1)
	api := approvedSpotifyAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("q"), "slow") {
			started <- struct{}{}
			<-r.Context().Done()
			stopped <- struct{}{}
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})
	box := httptest.NewServer(api.Handler())
	defer box.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, box.URL+catalogPath+"spotify&q=slow", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	wait := func(c chan struct{}, what string) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal(what)
		}
	}
	wait(started, "search never reached the provider")
	cancel()
	wait(stopped, "the provider request kept running")
	wait(done, "client still waiting")
	if w := ttsRequest(t, api.Handler(), http.MethodGet, catalogPath+"spotify&q=quick", ""); w.Code != http.StatusOK {
		t.Fatalf("next query: %d %s", w.Code, w.Body.String())
	}
}

func TestMediaCatalogPausesAfterErrors(t *testing.T) {
	var calls atomic.Int32
	api := approvedSpotifyAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	h := api.Handler()
	w := ttsRequest(t, h, http.MethodGet, catalogPath+"spotify&q=first", "")
	if _, code := catalogBody(t, w); w.Code != http.StatusBadGateway || code != "unavailable" {
		t.Fatalf("first: %d %s", w.Code, w.Body.String())
	}
	before := calls.Load()
	w = ttsRequest(t, h, http.MethodGet, catalogPath+"spotify&q=second", "")
	if _, code := catalogBody(t, w); w.Code != http.StatusTooManyRequests || code != "busy" {
		t.Fatalf("second: %d %s", w.Code, w.Body.String())
	}
	if calls.Load() != before {
		t.Error("a failing provider was asked again at once")
	}
}

func TestMediaCatalogRadioPlaysByStationID(t *testing.T) {
	const id, lan = "11111111-2222-3333-4444-555555555555", "99999999-2222-3333-4444-555555555555"
	var lookups atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		station := func(id, name, url string) string {
			return `{"stationuuid":"` + id + `","name":"` + name + `","url_resolved":"` + url + `","country":"Germany"}`
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/json/stations/search"):
			_, _ = w.Write([]byte("[" + station(id, "Kinderradio", "https://stream.example.org/kids") + "," + station(lan, "Router", "http://192.168.1.1/reboot") + "]"))
		case strings.HasSuffix(r.URL.Path, id):
			lookups.Add(1)
			_, _ = w.Write([]byte("[" + station(id, "Kinderradio", "https://stream.example.org/kids") + "]"))
		case strings.HasSuffix(r.URL.Path, lan):
			_, _ = w.Write([]byte("[" + station(lan, "Router", "http://192.168.1.1/reboot") + "]"))
		default:
			_, _ = w.Write([]byte("[]"))
		}
	}))
	defer srv.Close()
	oldBase := radioBrowserAPIBase
	radioBrowserAPIBase = srv.URL
	t.Cleanup(func() { radioBrowserAPIBase = oldBase })

	newAPI := func() *API {
		api, db := radioTestAPI(t)
		player, err := core.New(&library.Library{}, &audio.Simulated{}, 60)
		if err != nil {
			t.Fatal(err)
		}
		api.Player = player
		enableLibrarySearchTest(t, db)
		if err := db.SaveMediaSearchCatalogs("", []string{"radio"}); err != nil {
			t.Fatal(err)
		}
		return api
	}
	api := newAPI()
	w := ttsRequest(t, api.Handler(), http.MethodGet, catalogPath+"radio&q=kinder", "")
	items, _ := catalogBody(t, w)
	if len(items) != 1 || items[0].PlaybackTarget == nil || items[0].PlaybackTarget.ID != id {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "stream.example.org") {
		t.Error("the stream address went to the display")
	}
	target, _ := json.Marshal(items[0].PlaybackTarget)
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/content/play", string(target)); w.Code != http.StatusOK {
		t.Fatalf("play: %d %s", w.Code, w.Body.String())
	}
	if st := api.Player.Status(); st.Folder != "Kinderradio" || lookups.Load() != 0 {
		t.Errorf("playing %q after %d lookups", st.Folder, lookups.Load())
	}

	// After a restart, e.g. from a favourite.
	api = newAPI()
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/content/play", string(target)); w.Code != http.StatusOK || lookups.Load() != 1 {
		t.Fatalf("play after restart: %d %s, %d lookups", w.Code, w.Body.String(), lookups.Load())
	}
	for _, bad := range []string{lan, "../../etc", ""} {
		if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/content/play", `{"type":"radio-browser-station","id":"`+bad+`"}`); w.Code == http.StatusOK {
			t.Errorf("%q was played", bad)
		}
	}
	// The provider block also holds for a target without a provider name.
	settings, _, _ := api.Store.LoadBoxSettings()
	settings.ParentalControl = store.ParentalControlSettings{Enabled: true, AllowedStart: "00:00", AllowedEnd: "23:59", BlockedProviders: []string{"radio"}}
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/content/play", `{"type":"radio-browser-station","id":"`+id+`"}`); w.Code != http.StatusForbidden {
		t.Errorf("blocked radio played: %d %s", w.Code, w.Body.String())
	}
}

func TestMediaGroupKeyOnlyJoinsTheSameWork(t *testing.T) {
	item := func(kind, name, creator string) ProviderContentItem {
		return ProviderContentItem{ProviderType: kind, DisplayName: name, Creator: creator}
	}
	same := [][2]ProviderContentItem{
		{item("spotify-album", "Folge 1: Der Zoo", "Hedda Hex"), item("local-metadata-album", "folge 1 - der  zoo", "Hedda  Hex")},
		{item("artist", "Die drei ???", ""), item("local-metadata-artist", "die drei ???", "")},
		{item("show", "Wissen", "ARD"), item("podcast-feed", "Wissen", "ARD")},
	}
	for _, pair := range same {
		if a, b := mediaGroupKey(pair[0]), mediaGroupKey(pair[1]); a == "" || a != b {
			t.Errorf("not joined: %q %q", a, b)
		}
	}
	apart := [][2]ProviderContentItem{
		{item("album", "Folge 1", "Hedda Hex"), item("album", "Folge 10", "Hedda Hex")},
		{item("album", "Folge 1", "Hedda Hex"), item("album", "Folge 1", "Benno")},
		{item("album", "Folge 1", "Hedda Hex"), item("track", "Folge 1", "Hedda Hex")},
		{item("artist", "Die drei ???", ""), item("artist", "Die drei !!!", "")},
	}
	for _, pair := range apart {
		if a, b := mediaGroupKey(pair[0]), mediaGroupKey(pair[1]); a == b {
			t.Errorf("wrongly joined: %q", a)
		}
	}
	for _, alone := range []ProviderContentItem{item("album", "Folge 1", ""), item("playlist", "Kinder", "X"), item("local-folder", "Folge 1", ""), item("radio-station", "WDR", "")} {
		if key := mediaGroupKey(alone); key != "" {
			t.Errorf("must stay alone: %q", key)
		}
	}
}

// A provider that gives up by itself still gets an answer to the display.
func TestMediaCatalogAnswersWhenProviderCancels(t *testing.T) {
	w := httptest.NewRecorder()
	mediaCatalogProblem(w, "spotify", context.Canceled)
	if _, code := catalogBody(t, w); w.Code != http.StatusBadGateway || code != "unavailable" {
		t.Fatalf("%d %q", w.Code, code)
	}
}
