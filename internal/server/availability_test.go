package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func TestHomeItemRequirementByProvider(t *testing.T) {
	for _, tc := range []struct {
		item HomeItem
		want string
	}{
		{HomeItem{Provider: "local-library"}, requiresOffline},
		{HomeItem{Provider: "local"}, requiresOffline},
		{HomeItem{Provider: "piano"}, requiresOffline},
		{HomeItem{Provider: "games"}, requiresOffline},
		{HomeItem{Provider: "coloring-book"}, requiresOffline},
		{HomeItem{Provider: "spotify"}, requiresSpotify},
		{HomeItem{Provider: "podcast"}, requiresInternet},
		{HomeItem{Provider: "podcast", OfflineAvailable: true}, requiresOffline},
		{HomeItem{Provider: "audible"}, requiresAudible},
		{HomeItem{Provider: "tidal"}, requiresTIDAL},
		{HomeItem{Provider: "radio"}, requiresInternet},
		{HomeItem{Provider: "ard-sounds"}, requiresInternet},
		{HomeItem{Provider: "nas-library"}, requiresNetwork},
		{HomeItem{Provider: "nas"}, requiresNetwork},
		{HomeItem{Provider: "jellyfin"}, requiresNetwork},
		{HomeItem{Provider: "music-assistant"}, requiresNetwork},
		{HomeItem{Provider: "something-new"}, requiresNetwork},
	} {
		if got := homeItemRequirement(tc.item); got != tc.want {
			t.Errorf("%s offline=%t: requires %q, want %q", tc.item.Provider, tc.item.OfflineAvailable, got, tc.want)
		}
	}
}

func TestCollectionNeedsWhatItsMostAvailableChildNeeds(t *testing.T) {
	api := &API{}
	row := HomeRowConfig{ID: "mixed", Provider: "resume-list"}
	for _, tc := range []struct {
		children []HomeItem
		want     string
	}{
		{[]HomeItem{{Provider: "spotify"}, {Provider: "local"}}, requiresOffline},
		{[]HomeItem{{Provider: "spotify"}, {Provider: "podcast"}}, requiresInternet},
		{[]HomeItem{{Provider: "spotify"}, {Provider: "nas"}, {Provider: "radio"}}, requiresNetwork},
		{[]HomeItem{{Provider: "spotify"}}, requiresSpotify},
		{[]HomeItem{{Provider: "audible"}}, requiresAudible},
	} {
		if got := api.collectionHomeItem(row, tc.children).Requires; got != tc.want {
			t.Errorf("children %v: collection requires %q, want %q", tc.children, got, tc.want)
		}
	}
}

func TestHomeMarksEveryItemWithItsRequirement(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	offlineDir := t.TempDir()
	feedURL := "https://example.com/feed.xml"
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "mixed", Labels: map[string]string{"de": "Gemischt"}, SortMode: "manual",
		Rows: []store.Row{
			{ID: "podcast", Labels: map[string]string{"de": "Podcast"}, Provider: "podcast", SourceType: "feed", SourceRef: feedURL},
			{ID: "other-podcast", Labels: map[string]string{"de": "Podcast 2"}, Provider: "podcast", SourceType: "feed", SourceRef: "https://example.com/other.xml"},
		},
	}}}); err != nil {
		t.Fatal(err)
	}
	// One downloaded episode of the first feed: it still plays offline.
	if err := os.WriteFile(filepath.Join(offlineDir, "episode.mp3"), []byte("mp3"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(podcastOfflineMeta{Provider: "podcast", MediaID: "ep-1", ContextID: feedURL, Title: "Folge 1", FileName: "episode.mp3"})
	if err := os.WriteFile(filepath.Join(offlineDir, "episode.json"), meta, 0o600); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, PodcastOfflineDir: offlineDir}

	got := map[string]string{}
	for _, category := range api.Home().Categories {
		for _, row := range category.Rows {
			for _, item := range row.Items {
				got[row.ID] = item.Requires
			}
		}
	}
	want := map[string]string{"podcast": requiresOffline, "other-podcast": requiresInternet}
	for row, requires := range want {
		if got[row] != requires {
			t.Errorf("row %s requires %q, want %q (all: %v)", row, got[row], requires, got)
		}
	}
}

type sessionManager struct {
	spotify.PlaybackManager
	ready bool
}

func (s sessionManager) SessionReady() bool { return s.ready }

func systemStatusOf(t *testing.T, api *API) SystemStatus {
	t.Helper()
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/system", nil))
	var got SystemStatus
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("status=%d body=%s: %v", response.Code, response.Body.String(), err)
	}
	return got
}

func TestSystemStatusReportsInternetAndSpotifySession(t *testing.T) {
	online := true
	api := &API{System: func() SystemStatus { return SystemStatus{Online: online} }}

	// Without a monitor (tests, tools) internet follows the interface state.
	if got := systemStatusOf(t, api); !got.Internet || got.SpotifyReady {
		t.Fatalf("unmonitored: %+v, want internet without a Spotify player", got)
	}

	api.internet.Store(internetUnknown)
	if got := systemStatusOf(t, api); got.Internet {
		t.Fatal("internet reported before the first check finished")
	}
	api.internet.Store(internetOnline)
	api.Spotify = sessionManager{ready: false}
	if got := systemStatusOf(t, api); !got.Internet || got.SpotifyReady {
		t.Fatalf("Soloist without a session: %+v", got)
	}
	api.Spotify = sessionManager{ready: true}
	if got := systemStatusOf(t, api); !got.SpotifyReady {
		t.Fatalf("Soloist logged in with internet: %+v", got)
	}
	online = false
	if got := systemStatusOf(t, api); got.Internet || got.SpotifyReady {
		t.Fatalf("interface down must hide internet content at once: %+v", got)
	}
	online = true
	api.internet.Store(internetOffline)
	if got := systemStatusOf(t, api); got.Internet || got.SpotifyReady {
		t.Fatalf("Wi-Fi without internet: %+v", got)
	}
}

// fakeNetwork replaces networkState for one test.
func fakeNetwork(t *testing.T, up bool, fingerprint string) *atomic.Value {
	t.Helper()
	var current atomic.Value
	current.Store([2]any{up, fingerprint})
	restore := networkState
	networkState = func() (bool, string) {
		v := current.Load().([2]any)
		return v[0].(bool), v[1].(string)
	}
	t.Cleanup(func() { networkState = restore })
	return &current
}

type fakeProbe struct {
	reachable atomic.Bool
	probes    atomic.Int32
}

func (f *fakeProbe) probe(context.Context) bool {
	f.probes.Add(1)
	return f.reachable.Load()
}

func waitForInternetState(t *testing.T, api *API, want int32, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for api.internet.Load() != want {
		if time.Now().After(deadline) {
			t.Fatalf("internet state %d, want %d within %s", api.internet.Load(), want, within)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestInternetMonitorFollowsTheProbe(t *testing.T) {
	fakeNetwork(t, true, "wlan0=192.168.249.85/23")
	probe := &fakeProbe{}
	api := &API{InternetProbe: probe.probe}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.StartInternetMonitor(ctx)

	waitForInternetState(t, api, internetOffline, 2*time.Second)
	// Offline checks repeat quickly so content appears soon after Wi-Fi works.
	probe.reachable.Store(true)
	waitForInternetState(t, api, internetOnline, internetCheckWake+time.Second)
	if !api.internetAvailable(true) || api.internetAvailable(false) {
		t.Fatal("internetAvailable must need both a check and an interface")
	}
}

func TestInternetMonitorChecksAtOnceWhenAStreamStalls(t *testing.T) {
	fakeNetwork(t, true, "wlan0=192.168.249.85/23")
	probe := &fakeProbe{}
	probe.reachable.Store(true)
	api := &API{InternetProbe: probe.probe}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.StartInternetMonitor(ctx)
	waitForInternetState(t, api, internetOnline, 2*time.Second)

	// Right after a check a request waits for the 3 s minimum gap ...
	probe.reachable.Store(false)
	api.RequestInternetCheck()
	time.Sleep(500 * time.Millisecond)
	if api.internet.Load() != internetOnline || probe.probes.Load() != 1 {
		t.Fatalf("checked again within the minimum gap: state %d, %d probes", api.internet.Load(), probe.probes.Load())
	}
	// ... and then runs long before the 30 s online check would.
	waitForInternetState(t, api, internetOffline, internetCheckWake+time.Second)

	// Once the gap has passed a request is served at once.
	probe.reachable.Store(true)
	waitForInternetState(t, api, internetOnline, internetCheckWake+time.Second)
	time.Sleep(internetCheckWake + 200*time.Millisecond)
	probe.reachable.Store(false)
	before := probe.probes.Load()
	api.RequestInternetCheck()
	waitForInternetState(t, api, internetOffline, 500*time.Millisecond)
	if probe.probes.Load() != before+1 {
		t.Fatalf("%d probes for one request", probe.probes.Load()-before)
	}
}

func TestInternetMonitorChecksWhenTheNetworkChanges(t *testing.T) {
	network := fakeNetwork(t, true, "wlan0=192.168.249.85/23")
	probe := &fakeProbe{}
	probe.reachable.Store(true)
	api := &API{InternetProbe: probe.probe}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.StartInternetMonitor(ctx)
	waitForInternetState(t, api, internetOnline, 2*time.Second)

	// Wi-Fi reconnected to a router without uplink and got a new lease.
	probe.reachable.Store(false)
	network.Store([2]any{true, "wlan0=192.168.178.20/24"})
	waitForInternetState(t, api, internetOffline, internetCheckWake+time.Second)
}

func TestInternetMonitorSendsNothingWithoutANetwork(t *testing.T) {
	fakeNetwork(t, false, "")
	probe := &fakeProbe{}
	probe.reachable.Store(true)
	api := &API{InternetProbe: probe.probe}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.StartInternetMonitor(ctx)
	waitForInternetState(t, api, internetOffline, 2*time.Second)
	api.RequestInternetCheck()
	time.Sleep(200 * time.Millisecond)
	if probe.probes.Load() != 0 {
		t.Fatalf("%d probes without a network address", probe.probes.Load())
	}
}

func TestInternetCheckDelayIsCheapOnceSettled(t *testing.T) {
	for _, tc := range []struct {
		state      int32
		offlineFor time.Duration
		want       time.Duration
	}{
		{internetOnline, 0, internetCheckOnlineEvery},
		{internetOffline, 10 * time.Second, internetCheckWake},
		{internetOffline, 5 * time.Minute, internetCheckSlowEvery},
	} {
		if got := internetCheckDelay(tc.state, tc.offlineFor); got != tc.want {
			t.Errorf("state %d offline for %s: next check in %s, want %s", tc.state, tc.offlineFor, got, tc.want)
		}
	}
}

func TestRequestInternetCheckWithoutMonitorIsHarmless(t *testing.T) {
	(&API{}).RequestInternetCheck()
}

func TestTIDALLegacyFavoriteRequirement(t *testing.T) {
	item := HomeItem{Provider: "tidal", Requires: requiresInternet}
	setHomeItemRequirement(&item)
	if item.Requires != requiresTIDAL {
		t.Fatalf("requirement %q", item.Requires)
	}
}
