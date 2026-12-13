package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
)

// ---------------------------------------------------------------------
// SRV-001: deterministic concurrency harness for the Spotify/local
// playback arbitration. No sleeps for synchronization anywhere in this
// file -- every ordering is pinned down with channels. The confirmation
// poll's own cadence (a real, bounded production retry loop, not a test
// synchronization primitive) is driven down to a millisecond via
// API.SpotifyPauseConfirmPollInterval/SpotifyPauseTimeout so tests stay
// fast without being flaky.
// ---------------------------------------------------------------------

// fakeSpotifyClient implements spotify.PlaybackClient with fully
// controllable Pause/FetchStatus behavior.
type fakeSpotifyClient struct {
	mu            sync.Mutex
	pauseFunc     func(ctx context.Context) error
	volumeWrites  chan int
	pauseCalls    int
	fetchStatuses []spotify.Status
	fetchIndex    int
	fetchErr      error
	fetchCalls    int
}

func (f *fakeSpotifyClient) Pause(ctx context.Context) error {
	f.mu.Lock()
	f.pauseCalls++
	fn := f.pauseFunc
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}

func (f *fakeSpotifyClient) FetchStatus(ctx context.Context) (spotify.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetchCalls++
	if f.fetchErr != nil {
		return spotify.Status{}, f.fetchErr
	}
	if len(f.fetchStatuses) == 0 {
		return spotify.Status{}, nil
	}
	idx := f.fetchIndex
	if idx >= len(f.fetchStatuses) {
		idx = len(f.fetchStatuses) - 1
	} else {
		f.fetchIndex++
	}
	return f.fetchStatuses[idx], nil
}

func (f *fakeSpotifyClient) Play(context.Context, string, string) error { return nil }
func (f *fakeSpotifyClient) Resume(context.Context) error               { return nil }
func (f *fakeSpotifyClient) Next(context.Context) error                 { return nil }
func (f *fakeSpotifyClient) Previous(context.Context) error             { return nil }
func (f *fakeSpotifyClient) Seek(context.Context, int64) error          { return nil }
func (f *fakeSpotifyClient) SetVolume(_ context.Context, volume int) error {
	if f.volumeWrites != nil {
		f.volumeWrites <- volume
	}
	return nil
}

func (f *fakeSpotifyClient) pauseCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pauseCalls
}

// fakeSpotifyManager implements spotify.PlaybackManager. deliver lets a
// test simulate a real WebSocket event (or the 1s periodic poll) arriving
// and being handed to the registered WireSpotifyArbitration handler,
// exactly mirroring internal/providers/spotify.Manager.refresh's real
// sequence: update the cached status, then invoke the handler with it.
type fakeSpotifyManager struct {
	mu      sync.Mutex
	status  spotify.Status
	client  *fakeSpotifyClient
	handler func(string, spotify.Status)
}

func (f *fakeSpotifyManager) Client() spotify.PlaybackClient { return f.client }
func (f *fakeSpotifyManager) Status() spotify.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}
func (f *fakeSpotifyManager) OnEvent(h func(string, spotify.Status)) {
	f.mu.Lock()
	f.handler = h
	f.mu.Unlock()
}
func (f *fakeSpotifyManager) Run(ctx context.Context) {}

func (f *fakeSpotifyManager) setStatus(s spotify.Status) {
	f.mu.Lock()
	f.status = s
	f.mu.Unlock()
}

func (f *fakeSpotifyManager) deliver(eventType string, s spotify.Status) {
	f.setStatus(s)
	f.mu.Lock()
	h := f.handler
	f.mu.Unlock()
	if h != nil {
		h(eventType, s)
	}
}

// externallyPlaying/ownPlaying/pausedStatus build the three Status shapes
// arbitration cares about. PlayOrigin "your_library" mirrors a real
// Spotify-app-initiated context (see Status.ExternallyOriginated);
// "go-librespot" is literally what our own REST calls report.
func externallyPlaying() spotify.Status {
	return spotify.Status{Connected: true, PlayOrigin: "your_library"}
}
func ownOriginPlaying() spotify.Status {
	return spotify.Status{Connected: true, PlayOrigin: "go-librespot"}
}
func pausedStatus() spotify.Status {
	return spotify.Status{Connected: true, PlayOrigin: "your_library", Paused: true}
}

func localRadioCommand() core.Command {
	return core.Command{Action: "radio", StreamURL: "http://stream.example/live.mp3", Title: "Test Station", TrackID: "radio-1"}
}

func newArbitrationTestAPI(t *testing.T, manager *fakeSpotifyManager) (*API, *core.Controller) {
	t.Helper()
	player := testPlayer(t)
	api := &API{
		Spotify:                         manager,
		Player:                          player,
		SpotifyPauseConfirmPollInterval: time.Millisecond,
		SpotifyPauseTimeout:             2 * time.Second,
	}
	// No PipeWire in unit tests: the volume gate has nothing to switch.
	api.spotifyStreamGate.find = func(context.Context) (int, error) { return 0, errors.New("no PipeWire in tests") }
	return api, player
}

// ---------------------------------------------------------------------
// Test A (owner instructions §5): local wins, no pingpong, even while
// Spotify's own pause is still slowly taking effect and a stale "still
// playing" status is delivered in that exact window.
// ---------------------------------------------------------------------

func TestSpotifyArbitrationLocalWinsDuringSlowPauseWithoutPingpong(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	client := &fakeSpotifyClient{
		pauseFunc: func(ctx context.Context) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		// Two stale "still playing" snapshots (what a slow pause plus the
		// 1s periodic poll would legitimately observe), then confirmed paused.
		fetchStatuses: []spotify.Status{externallyPlaying(), externallyPlaying(), pausedStatus()},
	}
	manager := &fakeSpotifyManager{status: externallyPlaying(), client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.WireSpotifyArbitration()

	done := make(chan struct{})
	go func() {
		api.pauseSpotifyIfPlaying("radio")
		close(done)
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Pause was never called")
	}

	// The race, reproduced: a status refresh (WS event or periodic poll)
	// legitimately observes "still playing, externally originated" while
	// our own pause is still in flight. Local has NOT started yet at this
	// point (we are still blocked inside pauseSpotifyIfPlaying) -- this
	// must be a provably safe no-op.
	manager.deliver("poll", externallyPlaying())
	if player.Status().State == "paused" {
		t.Fatal("a stale mid-transition event must never touch local state before local has even started")
	}

	close(release) // let the (slow) Pause call finally return

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pauseSpotifyIfPlaying never returned")
	}

	// pauseSpotifyIfPlaying deliberately polls the client's uncached
	// FetchStatus directly (never the Manager's own cached Status(), which
	// -- exactly like the real go-librespot Manager -- is only ever
	// updated by an actual WS/poll event, not by Pause/FetchStatus calls
	// themselves). Reaching the third, final fetchStatuses entry
	// (pausedStatus()) is the proof that it waited for confirmation
	// instead of returning after the first (stale "still playing") poll.
	if client.fetchCalls < 3 {
		t.Fatalf("expected pauseSpotifyIfPlaying to poll until confirmed paused, got %d FetchStatus calls", client.fetchCalls)
	}

	// Only now, exactly as execute() does, does local actually start.
	if err := player.Execute(localRadioCommand()); err != nil {
		t.Fatal(err)
	}
	if player.Status().State != "playing" {
		t.Fatalf("expected local to be playing, got %+v", player.Status())
	}
}

// ---------------------------------------------------------------------
// Test B (owner instructions §6): external Spotify Connect takeover must
// still correctly pause local -- the fix must never block real external
// control.
// ---------------------------------------------------------------------

func TestSpotifyArbitrationExternalTakeoverPausesLocal(t *testing.T) {
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{status: spotify.Status{}, client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.WireSpotifyArbitration()

	if err := player.Execute(localRadioCommand()); err != nil {
		t.Fatal(err)
	}
	if player.Status().State != "playing" {
		t.Fatal("setup: local should be playing")
	}

	// A genuine external Spotify Connect play arrives.
	manager.deliver("play", externallyPlaying())

	if player.Status().State == "playing" {
		t.Fatal("a genuine external Spotify takeover must pause local")
	}
	if !manager.Status().Playing() {
		t.Fatal("spotify must remain playing")
	}
}

// ---------------------------------------------------------------------
// Test C (owner instructions §7): near-simultaneous local and external
// starts. Verifies -- without changing it -- the existing, preserved
// emergent rule: whichever side's yield-check runs AFTER the other
// side's state is already visible correctly defers, i.e. "last processed
// wins". Both orderings are exercised explicitly.
// ---------------------------------------------------------------------

func TestSpotifyArbitrationNearSimultaneousStart_SpotifyEventProcessedAfterLocalStarts(t *testing.T) {
	// Ordering: local's own arbitration check (spotify not yet playing)
	// and local start both complete BEFORE the external event is
	// delivered -- the external event is "processed last" and wins.
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{status: spotify.Status{}, client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.WireSpotifyArbitration()

	api.pauseSpotifyIfPlaying("radio") // no-op: spotify was not playing
	if err := player.Execute(localRadioCommand()); err != nil {
		t.Fatal(err)
	}
	manager.deliver("play", externallyPlaying())

	if player.Status().State == "playing" {
		t.Fatal("expected the later-processed external event to win")
	}
	if !manager.Status().Playing() {
		t.Fatal("expected spotify to be playing")
	}
}

func TestSpotifyArbitrationNearSimultaneousStart_LocalArbitrationProcessedAfterSpotifyEvent(t *testing.T) {
	// Reverse ordering: the external event is reflected in Spotify's
	// status BEFORE local's own arbitration check runs -- local's check
	// is "processed last" and correctly yields Spotify, then local wins.
	client := &fakeSpotifyClient{fetchStatuses: []spotify.Status{pausedStatus()}}
	manager := &fakeSpotifyManager{status: spotify.Status{}, client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.WireSpotifyArbitration()

	manager.deliver("play", externallyPlaying()) // local isn't playing yet -- handler no-ops
	if player.Status().State == "playing" {
		t.Fatal("local was never started, nothing to pause")
	}

	api.pauseSpotifyIfPlaying("radio") // now sees spotify playing -> pauses it
	if err := player.Execute(localRadioCommand()); err != nil {
		t.Fatal(err)
	}

	if player.Status().State != "playing" {
		t.Fatal("expected the later-processed local request to win")
	}
	if client.pauseCallCount() != 1 {
		t.Fatalf("expected exactly one Spotify pause call, got %d", client.pauseCallCount())
	}
}

// ---------------------------------------------------------------------
// Idempotency (owner instructions §14/§15): repeated identical events
// must never repeat an action or start a counter-arbitration.
// ---------------------------------------------------------------------

func TestSpotifyArbitrationRepeatedPlayingEventsDoNotRepeatedlyActOnLocal(t *testing.T) {
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{status: spotify.Status{}, client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.WireSpotifyArbitration()

	if err := player.Execute(localRadioCommand()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		manager.deliver("playing", externallyPlaying())
	}
	if player.Status().State == "playing" {
		t.Fatal("expected local to be paused after the first playing event")
	}
	// No observable way (nor need) to assert "exactly one Player.Execute
	// pause call" through the real Controller -- the guard itself
	// (`a.Player.Status().State == "playing"`) already makes the second
	// and third identical events no-ops, which is what actually matters:
	// the outcome stays stable and correct across repeats.
}

func TestSpotifyArbitrationRepeatedPausedStatusDoesNotRepeatedlyCallSpotifyPause(t *testing.T) {
	client := &fakeSpotifyClient{fetchStatuses: []spotify.Status{pausedStatus()}}
	manager := &fakeSpotifyManager{status: externallyPlaying(), client: client}
	api, _ := newArbitrationTestAPI(t, manager)

	api.pauseSpotifyIfPlaying("radio")
	if client.pauseCallCount() != 1 {
		t.Fatalf("expected exactly one pause call, got %d", client.pauseCallCount())
	}
	manager.setStatus(pausedStatus()) // reflects the now-confirmed-paused state

	// A second, unrelated local action arrives while Spotify is already paused.
	api.pauseSpotifyIfPlaying("radio")
	if client.pauseCallCount() != 1 {
		t.Fatalf("must not call Pause again while Spotify is already paused, got %d calls", client.pauseCallCount())
	}
}

// ---------------------------------------------------------------------
// No event pingpong (owner instructions §15): a paused/non-playing status
// -- exactly what our own pause produces -- must never itself trigger the
// Spotify-wins-so-local-yields arbitration.
// ---------------------------------------------------------------------

func TestSpotifyArbitrationOwnPauseConfirmationNeverPausesLocal(t *testing.T) {
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{status: externallyPlaying(), client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.WireSpotifyArbitration()

	if err := player.Execute(localRadioCommand()); err != nil {
		t.Fatal(err)
	}

	// Our own pause's resulting confirmation event.
	manager.deliver("pause", pausedStatus())

	if player.Status().State != "playing" {
		t.Fatal("a paused (non-playing) spotify status must never pause local -- it carries no takeover signal")
	}
}

// ---------------------------------------------------------------------
// Spotify pause failure/timeout (owner instructions §12, hardened per
// follow-up): must never hang the caller, and -- unlike the first SRV-001
// cut -- must now abort the local play attempt instead of letting it
// proceed over an unconfirmed-paused Spotify. attemptLocalPlay mirrors
// every real call site's exact shape (execute(), playPodcastEpisode(),
// ExecutePlaybackTarget(), ...): check pauseSpotifyIfPlaying's error
// first, only call Player.Execute if it returned nil.
// ---------------------------------------------------------------------

func attemptLocalPlay(api *API, player *core.Controller) (playCount int, err error) {
	if err := api.pauseSpotifyIfPlaying("radio"); err != nil {
		return 0, err
	}
	if err := player.Execute(localRadioCommand()); err != nil {
		return 0, err
	}
	return 1, nil
}

func TestSpotifyArbitrationPauseFailureAbortsLocalPlay(t *testing.T) {
	client := &fakeSpotifyClient{pauseFunc: func(ctx context.Context) error {
		return errors.New("simulated pause failure")
	}}
	manager := &fakeSpotifyManager{status: externallyPlaying(), client: client}
	api, player := newArbitrationTestAPI(t, manager)

	var playCount int
	var err error
	done := make(chan struct{})
	go func() {
		playCount, err = attemptLocalPlay(api, player)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pauseSpotifyIfPlaying must return promptly when Pause fails, not hang")
	}

	if err == nil {
		t.Fatal("expected a Pause failure to surface as an error")
	}
	if playCount != 0 {
		t.Fatalf("expected local play count 0 when Spotify pause fails, got %d", playCount)
	}
	if player.Status().State == "playing" {
		t.Fatal("local must not start when Spotify could not be paused -- would leave both sources playing")
	}
	if client.fetchCalls != 0 {
		t.Fatal("must not poll for confirmation when the initial Pause call itself failed")
	}
}

func TestSpotifyArbitrationConfirmTimeoutAbortsLocalPlay(t *testing.T) {
	// Pause itself is accepted, but Spotify's status never actually flips
	// to not-playing before the deadline -- e.g. a wedged go-librespot.
	client := &fakeSpotifyClient{fetchStatuses: []spotify.Status{externallyPlaying(), externallyPlaying(), externallyPlaying()}}
	manager := &fakeSpotifyManager{status: externallyPlaying(), client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.SpotifyPauseTimeout = 50 * time.Millisecond
	api.SpotifyPauseConfirmPollInterval = 5 * time.Millisecond

	var playCount int
	var err error
	done := make(chan struct{})
	go func() {
		playCount, err = attemptLocalPlay(api, player)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pauseSpotifyIfPlaying must respect its timeout, not hang forever")
	}

	if err == nil {
		t.Fatal("expected a confirm-timeout to surface as an error")
	}
	if !errors.Is(err, errSpotifyPauseNotConfirmed) {
		t.Fatalf("expected errSpotifyPauseNotConfirmed, got %v", err)
	}
	if playCount != 0 {
		t.Fatalf("expected local play count 0 when Spotify never confirms paused, got %d", playCount)
	}
	if player.Status().State == "playing" {
		t.Fatal("local must not start when Spotify's pause was never confirmed -- would leave both sources playing")
	}
}

func TestSpotifyArbitrationSuccessfulPauseAllowsExactlyOneLocalPlay(t *testing.T) {
	client := &fakeSpotifyClient{fetchStatuses: []spotify.Status{externallyPlaying(), pausedStatus()}}
	manager := &fakeSpotifyManager{status: externallyPlaying(), client: client}
	api, player := newArbitrationTestAPI(t, manager)

	playCount, err := attemptLocalPlay(api, player)
	if err != nil {
		t.Fatalf("expected a confirmed pause to allow local play, got error: %v", err)
	}
	if playCount != 1 {
		t.Fatalf("expected local play count exactly 1, got %d", playCount)
	}
	if player.Status().State != "playing" {
		t.Fatalf("expected local to be playing, got %+v", player.Status())
	}
	if client.pauseCallCount() != 1 {
		t.Fatalf("expected exactly one Spotify pause call, got %d", client.pauseCallCount())
	}
}

func TestSpotifyArbitrationAlreadyPausedStartsImmediatelyWithoutDelay(t *testing.T) {
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{status: pausedStatus(), client: client}
	api, player := newArbitrationTestAPI(t, manager)

	start := time.Now()
	playCount, err := attemptLocalPlay(api, player)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("expected no error when Spotify was already paused, got %v", err)
	}
	if playCount != 1 {
		t.Fatalf("expected local play count exactly 1, got %d", playCount)
	}
	if client.pauseCallCount() != 0 || client.fetchCalls != 0 {
		t.Fatalf("expected no Pause/FetchStatus calls when Spotify was already not playing, got pause=%d fetch=%d",
			client.pauseCallCount(), client.fetchCalls)
	}
	if elapsed > 50*time.Millisecond {
		t.Fatalf("expected an already-paused Spotify to introduce no delay, took %v", elapsed)
	}
}

// ---------------------------------------------------------------------
// Repeated identical Pause confirmation calls from the handler's own
// un-related events never fire an extra Spotify Pause (own-origin status
// is never mistaken for Playing in the first place).
// ---------------------------------------------------------------------

func TestSpotifyArbitrationOwnOriginPlayingNeverTriggersLocalPause(t *testing.T) {
	// ownOriginPlaying mirrors status.ExternallyOriginated()==false (our
	// own REST-triggered play/resume) -- WireSpotifyArbitration must
	// never react to it, exactly the existing feedback-loop guard this
	// file's own doc comment describes.
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{status: spotify.Status{}, client: client}
	api, player := newArbitrationTestAPI(t, manager)
	api.WireSpotifyArbitration()

	if err := player.Execute(localRadioCommand()); err != nil {
		t.Fatal(err)
	}
	manager.deliver("play", ownOriginPlaying())

	if player.Status().State != "playing" {
		t.Fatal("a self-originated (go-librespot) playing status must never pause local")
	}
}

func TestStoppedSpotifySessionDoesNotOverwriteStartupVolume(t *testing.T) {
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{client: client}
	api, player := newArbitrationTestAPI(t, manager)
	if err := player.Execute(core.Command{Action: "volume", Value: 10}); err != nil {
		t.Fatal(err)
	}
	api.WireSpotifyArbitration()

	manager.deliver("poll", spotify.Status{
		Connected: true,
		Stopped:   true,
		Volume:    20,
	})

	if got := player.Status().Volume; got != 10 {
		t.Fatalf("stopped Spotify session overwrote startup/player volume: got %d want 10", got)
	}
}

// Alpha 5 regression: ARD Sounds uses a separate mpv stream and must
// pause an active Spotify Connect session before starting its own audio.
func TestSpotifyArbitrationARDSoundsPausesSpotifyBeforeLocalStart(t *testing.T) {
	client := &fakeSpotifyClient{fetchStatuses: []spotify.Status{externallyPlaying(), pausedStatus()}}
	manager := &fakeSpotifyManager{status: externallyPlaying(), client: client}
	api, _ := newArbitrationTestAPI(t, manager)
	if err := api.pauseSpotifyIfPlaying("ard-sounds"); err != nil {
		t.Fatalf("ARD Sounds must wait for Spotify pause confirmation: %v", err)
	}
	if got := client.pauseCallCount(); got != 1 {
		t.Fatalf("ARD Sounds did not pause Spotify: calls=%d", got)
	}
	if got := client.fetchCalls; got < 2 {
		t.Fatalf("ARD Sounds started without Spotify pause confirmation: polls=%d", got)
	}
}
