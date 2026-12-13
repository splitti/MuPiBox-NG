package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/store"
)

// ---------------------------------------------------------------------
// PROV-001: deterministic concurrency harness for the podcast/ARD-Sounds
// transfer map. No sleeps for synchronization anywhere in this file --
// every ordering is pinned down with channels so these tests are never
// flaky. A short poll with time.Sleep is only ever used to observe an
// already-released goroutine's eventual, unsynchronized side effect
// (writing the final metadata file), never to coordinate ordering.
// ---------------------------------------------------------------------

// newReleaseGate returns a channel a blockingBody blocks on, plus an
// idempotent function that closes it. The close is also registered via
// t.Cleanup so a test that fails (or Fatals) before explicitly releasing
// its own blocked goroutine can never deadlock api.Shutdown()'s
// WaitGroup.Wait() in a later cleanup step.
func newReleaseGate(t *testing.T) (gate chan struct{}, release func()) {
	t.Helper()
	gate = make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return gate, release
}

// blockingRoundTripper lets a test control exactly when a simulated
// download's HTTP response becomes available and, separately, exactly
// when the response body finishes yielding bytes. started fires the
// moment RoundTrip is about to return the response -- by construction
// this is always strictly after downloadOfflineAudio's own
// begin/reservation step has already run (that step happens before
// client.Do is ever called), so a test blocked on <-started knows the
// transfer map has already reached its "owned" state for this download.
type blockingRoundTripper struct {
	data    []byte
	started chan struct{}
	release chan struct{}
}

func (t *blockingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	body := &blockingBody{data: t.data, release: t.release}
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{"audio/mpeg"}},
		Body:          body,
		ContentLength: int64(len(t.data)),
		Request:       req,
	}
	close(t.started)
	return resp, nil
}

// blockingBody is an io.ReadCloser whose first Read blocks until release
// is closed, then yields all of data and io.EOF on the following call.
type blockingBody struct {
	data     []byte
	release  chan struct{}
	once     sync.Once
	consumed bool
}

func (b *blockingBody) Read(p []byte) (int, error) {
	b.once.Do(func() { <-b.release })
	if b.consumed {
		return 0, io.EOF
	}
	b.consumed = true
	n := copy(p, b.data)
	return n, nil
}

func (b *blockingBody) Close() error { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func closedChan() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// raceTestFeed builds a single-episode feed for direct (non-HTTP) calls
// to schedulePodcastAutoCache/downloadPodcastEpisode.
func raceTestFeed(feedURL, episodeID, audioURL string, published time.Time) podcastprovider.Feed {
	return podcastprovider.Feed{
		URL: feedURL, Title: "Race Feed",
		Episodes: []podcastprovider.Episode{{ID: episodeID, Title: "Episode", AudioURL: audioURL, Published: published}},
	}
}

// newRaceTestHTTPAPI builds an API wired for the manual HTTP download
// route: a real httptest feed server (fast, never blocks -- only the
// actual audio byte stream is ever blocked in these tests) plus
// navigation permitting manual child downloads, and audioClient as the
// transport for the simulated audio download itself. Returns the API,
// the feed's real fetchable URL (a fake "https://example.invalid/..."
// address would hit real DNS and fail, since only PodcastDownloadHTTP
// gets a custom, network-free transport here), and the freshly-fetched
// feed itself -- its episode ID is a derived hash (stableEpisodeID), not
// the raw GUID, so callers must use feed.Episodes[0].ID, never a
// hand-picked string, to match what the manual HTTP handler's own fresh
// fetch will resolve to.
func newRaceTestHTTPAPI(t *testing.T, audioClient *http.Client) (api *API, feedURL string, feed podcastprovider.Feed) {
	t.Helper()
	feedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<rss><channel><title>Race Feed</title>
<item><title>Episode</title><guid>race-episode-guid</guid><pubDate>Mon, 28 Sep 2026 12:00:00 GMT</pubDate>
<enclosure url="https://example.invalid/ep.mp3" type="audio/mpeg"/></item></channel></rss>`))
	}))
	t.Cleanup(feedServer.Close)
	feedURL = feedServer.URL + "/feed.xml"
	feedClient := podcastprovider.NewClientWithHTTP(feedServer.Client(), time.Hour)

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{
			ID: "race-feed", Labels: map[string]string{"de": "Race Feed"},
			Provider: "podcast", SourceType: "feed", SourceRef: feedURL,
			OfflineCacheMode: "off", ChildOfflineDownloads: true,
		}},
	}}}); err != nil {
		t.Fatal(err)
	}

	feed, err = feedClient.FetchFresh(context.Background(), feedURL)
	if err != nil {
		t.Fatalf("fetch race test feed: %v", err)
	}
	if len(feed.Episodes) != 1 {
		t.Fatalf("expected exactly one episode in the race test feed, got %d", len(feed.Episodes))
	}

	api = &API{
		Store:               db,
		Podcast:             feedClient,
		PodcastDownloadHTTP: audioClient,
		PodcastOfflineDir:   t.TempDir(),
	}
	t.Cleanup(api.Shutdown)
	return api, feedURL, feed
}

// readTransferState is a small test-only accessor into the shared,
// package-internal transfer map -- lets assertions check the exact state
// string without depending on the (partly-derived) public status API.
func (a *API) readTransferState(mediaID string) (podcastOfflineTransfer, bool) {
	key := podcastOfflineKey(mediaID)
	a.podcastOfflineMu.Lock()
	defer a.podcastOfflineMu.Unlock()
	t, ok := a.podcastOfflineTransfers[key]
	return t, ok
}

func waitForOfflineMeta(t *testing.T, api *API, mediaID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := api.readPodcastOfflineMeta(mediaID); ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("download for %s never completed", mediaID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------
// Direct proof of the ownership gap: schedulePodcastAutoCache's download
// path (downloadOfflineAudio -> beginPodcastTransfer) never calls
// reservePodcastTransfer first, and beginPodcastTransfer's own guard only
// ever checks for State=="downloading" -- not "queued". A caller that
// already holds a queued reservation (the manual path, synchronously, at
// the HTTP-handler level) can therefore have its reservation silently
// taken over by a second, entirely unrelated caller that never reserved
// anything at all. This is deterministic and needs no goroutines: it is
// a logic/ordering defect in the guard conditions, not a true data race.
// ---------------------------------------------------------------------

func TestPodcastQueuedReservationCanBeStolenByUnreservedBegin(t *testing.T) {
	api := &API{PodcastOfflineDir: t.TempDir()}
	mediaID := "media-123"

	// Manual path, step 1: reserve. This is the real, current
	// reservePodcastTransfer -- exactly what the HTTP handler calls
	// synchronously before ever launching its background goroutine.
	token, owned := api.reservePodcastTransfer(mediaID)
	if !owned {
		t.Fatal("expected the first reservation to succeed")
	}
	state, ok := api.readTransferState(mediaID)
	if !ok || state.State != "queued" || state.Owner != token {
		t.Fatalf("expected a queued reservation owned by %d, got %+v (ok=%v)", token, state, ok)
	}

	// Auto-cache path (pre-fix): schedulePodcastAutoCache used to call
	// beginPodcastTransfer directly, without ever reserving -- i.e. with
	// no token of its own. Reproduced directly here: a second, completely
	// independent caller presenting no valid token (0 is never issued;
	// reservePodcastTransfer's sequence starts at 1) calls
	// beginPodcastTransfer for the SAME media ID while the first caller's
	// reservation is still only "queued".
	//
	// PROV-001 (fixed): beginPodcastTransfer now requires the exact owner
	// token reservePodcastTransfer minted; a caller with no token (or the
	// wrong one) can never take over someone else's reservation, queued
	// or downloading.
	if stole := api.beginPodcastTransfer(mediaID, 0, 0); stole {
		t.Fatal("an unreserved caller (no valid owner token) must never be able to take over a transfer someone else " +
			"already queued")
	}

	// The legitimate owner's reservation must remain completely intact,
	// and only its own token may advance it.
	state, ok = api.readTransferState(mediaID)
	if !ok || state.State != "queued" || state.Owner != token {
		t.Fatalf("expected the original queued reservation to survive untouched, got %+v (ok=%v)", state, ok)
	}
	if began := api.beginPodcastTransfer(mediaID, token, 0); !began {
		t.Fatal("the legitimate owner must still be able to begin its own reservation")
	}
}

// ---------------------------------------------------------------------
// Full end-to-end reproduction via the real, asynchronous call paths:
// auto-cache begins a real (simulated) download and blocks mid-transfer;
// while it is blocked, a manual HTTP request for the SAME episode must
// be rejected cleanly AND must never touch the auto-cache owner's
// tracking entry. This exercises schedulePodcastAutoCache and the real
// POST /api/podcast/offline/download handler exactly as production does.
// ---------------------------------------------------------------------

func TestPodcastManualRequestNeverClobbersRunningAutoCacheOwner(t *testing.T) {
	audio := []byte("fake-audio-bytes-owned-by-autocache")

	release, releaseNow := newReleaseGate(t)
	started := make(chan struct{})
	audioClient := &http.Client{Transport: &blockingRoundTripper{data: audio, started: started, release: release}}

	api, feedURL, feed := newRaceTestHTTPAPI(t, audioClient)
	mediaID := feed.Episodes[0].ID

	// Goroutine 1 (auto-cache): starts for real and blocks mid-download.
	api.schedulePodcastAutoCache(feed, "1")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("auto-cache download never started")
	}

	before, ok := api.readTransferState(mediaID)
	if !ok || before.State != "downloading" {
		t.Fatalf("expected auto-cache to own a downloading transfer, got %+v (ok=%v)", before, ok)
	}

	// Goroutine 2: a manual request for the SAME episode via the real
	// HTTP handler, while goroutine 1 is still blocked mid-download.
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/podcast/offline/download",
		`{"feed_url":"`+feedURL+`","episode_id":"`+mediaID+`"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("manual request status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if startedFlag, _ := resp["started"].(bool); startedFlag {
		t.Fatal("manual request must not start a second download while auto-cache already owns this transfer")
	}

	// The critical assertion from the original finding: the rejected
	// manual request must not have touched -- let alone deleted -- the
	// still-running owner's tracking entry.
	after, ok := api.readTransferState(mediaID)
	if !ok {
		t.Fatal("auto-cache owner's transfer entry was removed by the rejected manual request")
	}
	if after.State != "downloading" {
		t.Fatalf("auto-cache owner's transfer status was overwritten by the rejected manual request: %+v", after)
	}

	// Let the owner finish and verify it completes normally.
	releaseNow()
	waitForOfflineMeta(t, api, mediaID)
	if _, ok := api.readTransferState(mediaID); ok {
		t.Fatal("transfer entry should be cleared after the owner's successful completion")
	}
}

// ---------------------------------------------------------------------
// Scenario B: a third attempt while the owner is still running must also
// be rejected, without disturbing the owner.
// ---------------------------------------------------------------------

func TestPodcastThirdConcurrentAttemptNeverStartsSecondWriter(t *testing.T) {
	audio := []byte("owner-audio")

	release, releaseNow := newReleaseGate(t)
	started := make(chan struct{})
	audioClient := &http.Client{Transport: &blockingRoundTripper{data: audio, started: started, release: release}}
	api, feedURL, feed := newRaceTestHTTPAPI(t, audioClient)
	mediaID := feed.Episodes[0].ID

	api.schedulePodcastAutoCache(feed, "1")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("owner download never started")
	}

	handler := api.Handler()
	var wg sync.WaitGroup
	results := make([]bool, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := ttsRequest(t, handler, http.MethodPost, "/api/podcast/offline/download",
				`{"feed_url":"`+feedURL+`","episode_id":"`+mediaID+`"}`)
			var resp map[string]any
			_ = json.Unmarshal(w.Body.Bytes(), &resp)
			startedFlag, _ := resp["started"].(bool)
			results[i] = startedFlag
		}(i)
	}
	wg.Wait()

	for i, startedFlag := range results {
		if startedFlag {
			t.Fatalf("concurrent attempt %d must not start a second writer while the owner is active", i)
		}
	}
	if state, ok := api.readTransferState(mediaID); !ok || state.State != "downloading" {
		t.Fatalf("owner's transfer must remain intact after two rejected concurrent attempts, got %+v (ok=%v)", state, ok)
	}

	releaseNow()
	waitForOfflineMeta(t, api, mediaID)
}

// ---------------------------------------------------------------------
// Different media IDs must never be serialized against each other.
// ---------------------------------------------------------------------

func TestPodcastDifferentMediaIDsDownloadInParallel(t *testing.T) {
	audio := []byte("parallel-ok")
	releaseA, releaseANow := newReleaseGate(t)
	startedA := make(chan struct{})

	// media-b must be able to complete independently of media-a, so it
	// gets its own, already-closed release gate -- its simulated download
	// never blocks at all.
	releaseB := closedChan()

	api := &API{PodcastOfflineDir: t.TempDir()}
	t.Cleanup(api.Shutdown)

	apiA := &http.Client{Transport: &blockingRoundTripper{data: audio, started: startedA, release: releaseA}}
	apiB := &http.Client{Transport: &blockingRoundTripper{data: audio, started: make(chan struct{}), release: releaseB}}

	feedA := raceTestFeed("https://example.invalid/a.xml", "media-a", "https://example.invalid/a.mp3", time.Now())
	feedB := raceTestFeed("https://example.invalid/b.xml", "media-b", "https://example.invalid/b.mp3", time.Now())

	api.PodcastDownloadHTTP = apiA
	api.schedulePodcastAutoCache(feedA, "1")
	select {
	case <-startedA:
	case <-time.After(5 * time.Second):
		t.Fatal("media-a never started")
	}

	// media-a is now blocked mid-download. media-b must still be able to
	// start and finish, even though it shares the same API instance and
	// mutex-protected transfer map. Safe to reassign PodcastDownloadHTTP
	// here: downloadOfflineAudio for media-a has already read the field
	// once (happens-before established by the <-startedA channel receive
	// above, since the write to the field only happened-before the Do()
	// call, which happened-before RoundTrip's close(started)).
	api.PodcastDownloadHTTP = apiB
	api.schedulePodcastAutoCache(feedB, "1")
	waitForOfflineMeta(t, api, "media-b")

	// media-a must still be exactly where it was left -- untouched by
	// media-b's independent completion.
	if state, ok := api.readTransferState("media-a"); !ok || state.State != "downloading" {
		t.Fatalf("media-a's transfer must be unaffected by media-b's completion, got %+v (ok=%v)", state, ok)
	}
	releaseANow()
	waitForOfflineMeta(t, api, "media-a")
}

// ---------------------------------------------------------------------
// Owner failure: the owner's own failed download must release the
// reservation so a later retry can succeed -- no permanent "download
// running" deadlock.
// ---------------------------------------------------------------------

func TestPodcastOwnerFailureReleasesReservationForRetry(t *testing.T) {
	const feedURL = "https://example.invalid/retry.xml"
	const mediaID = "media-retry"

	failingClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("simulated network failure")
	})}
	api := &API{PodcastDownloadHTTP: failingClient, PodcastOfflineDir: t.TempDir()}
	t.Cleanup(api.Shutdown)

	feed := raceTestFeed(feedURL, mediaID, "https://example.invalid/retry.mp3", time.Now())
	token, owned := api.reservePodcastTransfer(mediaID)
	if !owned {
		t.Fatal("expected the first reservation to succeed")
	}
	if err := api.downloadPodcastEpisode(context.Background(), feed, feed.Episodes[0], false, token); err == nil {
		t.Fatal("expected the simulated download failure to surface as an error")
	}
	// The transfer entry is allowed to remain as a diagnostic "error"
	// record (existing, pre-PROV-001 behavior, unrelated to this fix) --
	// but it must not still be "downloading"/"queued", since those are
	// the only two states reservePodcastTransfer treats as "busy".
	if state, ok := api.readTransferState(mediaID); ok && (state.State == "downloading" || state.State == "queued") {
		t.Fatalf("a failed download must not leave a permanent busy state, got %+v", state)
	}
	retryToken, owned := api.reservePodcastTransfer(mediaID)
	if !owned {
		t.Fatal("a retry after a failed download must be able to reserve the transfer again")
	}

	// Retry with a working client must now succeed.
	okClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"audio/mpeg"}},
			Body: &blockingBody{data: []byte("retry-ok"), release: closedChan()}, ContentLength: 8, Request: r}, nil
	})}
	api.PodcastDownloadHTTP = okClient
	if err := api.downloadPodcastEpisode(context.Background(), feed, feed.Episodes[0], false, retryToken); err != nil {
		t.Fatalf("retry after a released reservation should succeed, got: %v", err)
	}
	if _, ok := api.readPodcastOfflineMeta(mediaID); !ok {
		t.Fatal("retry did not produce a downloaded episode")
	}
}
