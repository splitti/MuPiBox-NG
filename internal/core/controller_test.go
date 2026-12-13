package core

import (
	"context"
	"errors"
	"mupibox/internal/audio"
	"mupibox/internal/library"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fakeAudio struct {
	audio.Simulated
	snapshot  audio.Snapshot
	loadError bool
	loaded    int
	volume    int
	seek      float64
}

func (f *fakeAudio) Load(_ context.Context, p string, v int) error {
	if f.loadError {
		return errors.New("decoder unavailable")
	}
	f.loaded++
	f.volume = v
	return nil
}
func (f *fakeAudio) Snapshot() (audio.Snapshot, error) { return f.snapshot, nil }
func (f *fakeAudio) Volume(v int) error                { f.volume = v; return nil }
func (f *fakeAudio) Seek(v float64) error              { f.seek = v; return nil }
func setup(t *testing.T) (*Controller, *fakeAudio, string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"1.wav", "2.wav"} {
		if e := os.WriteFile(filepath.Join(dir, n), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	l, e := library.Scan(dir)
	if e != nil {
		t.Fatal(e)
	}
	b := &fakeAudio{}
	c, e := New(l, b, 45)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	return c, b, l.Folders[0].ID
}
func TestQueueCommandsAndEOF(t *testing.T) {
	c, b, id := setup(t)
	if e := c.Execute(Command{Action: "play"}); e == nil {
		t.Fatal("empty queue played")
	}
	if e := c.Execute(Command{Action: "folder", FolderID: id}); e != nil {
		t.Fatal(e)
	}
	if e := c.Execute(Command{Action: "volume", Value: 100}); e != nil {
		t.Fatal(e)
	}
	if c.Status().Volume != 45 || b.volume != 45 {
		t.Fatal("volume cap bypassed")
	}
	b.snapshot = audio.Snapshot{Position: 10, Duration: 30}
	c.Tick()
	c.Execute(Command{Action: "pause"})
	if c.Status().State != "paused" {
		t.Fatal("not paused")
	}
	c.Execute(Command{Action: "toggle"})
	if c.Status().State != "playing" {
		t.Fatal("not resumed")
	}
	b.snapshot.Ended = true
	c.Tick()
	if c.Status().Index != 1 || b.loaded != 2 {
		t.Fatal("no auto-next")
	}
	c.Tick()
	if c.Status().State != "stopped" {
		t.Fatal("end of queue not stopped")
	}
	copy := c.Status()
	copy.Queue[0].Title = "changed"
	if c.Status().Queue[0].Title == "changed" {
		t.Fatal("mutable snapshot")
	}
}
func TestRadioActionStartsPlaybackAndSkipsLibraryValidate(t *testing.T) {
	c, b, _ := setup(t)
	if e := c.Execute(Command{Action: "radio", StreamURL: "http://stream.example/live.mp3", Title: "WDR 2", TrackID: "radio-1", Cover: "/api/artwork/x.jpg"}); e != nil {
		t.Fatal(e)
	}
	if c.Status().State != "playing" || c.Status().Folder != "WDR 2" || c.Status().Cover != "/api/artwork/x.jpg" {
		t.Fatalf("unexpected status after radio action: %#v", c.Status())
	}
	if b.loaded != 1 {
		t.Fatalf("expected the stream url to reach the audio backend, loaded=%d", b.loaded)
	}
	if c.Status().Queue[0].Path != "http://stream.example/live.mp3" || c.Status().Queue[0].Provider != "radio" {
		t.Fatalf("unexpected queue entry: %#v", c.Status().Queue[0])
	}
}

// TestTickPropagatesNowPlayingFromBackend (Phase 11 round, FINAL PLAYER
// UX POLISH §2): the backend's best-effort ICY stream-title metadata
// must reach Status() on the very next Tick(), the same way
// Position/Duration already do.
func TestTickPropagatesNowPlayingFromBackend(t *testing.T) {
	c, b, _ := setup(t)
	if e := c.Execute(Command{Action: "radio", StreamURL: "http://stream.example/live.mp3", Title: "WDR 2", TrackID: "radio-1"}); e != nil {
		t.Fatal(e)
	}
	if c.Status().NowPlaying != "" {
		t.Fatalf("expected no NowPlaying before the first tick, got %q", c.Status().NowPlaying)
	}
	// Real Icecast streams can make mpv report a moving/buffer-derived
	// duration. Radio must still stay a true non-seekable live source.
	b.snapshot = audio.Snapshot{Position: 6.9, Duration: 23.7, NowPlaying: "Roxette - The Look"}
	c.Tick()
	status := c.Status()
	if got := status.NowPlaying; got != "Roxette - The Look" {
		t.Fatalf("expected NowPlaying to be propagated, got %q", got)
	}
	if status.Position != 0 || status.Duration != 0 {
		t.Fatalf("radio must normalize live position/duration to zero, got position=%v duration=%v", status.Position, status.Duration)
	}
}

// TestLoadClearsNowPlayingFromPreviousTrack: switching tracks/stations
// must never leave a previous station's stream-title metadata visible
// before the new stream's own metadata (if any) arrives on the next tick.
func TestLoadClearsNowPlayingFromPreviousTrack(t *testing.T) {
	c, b, id := setup(t)
	if e := c.Execute(Command{Action: "folder", FolderID: id}); e != nil {
		t.Fatal(e)
	}
	b.snapshot = audio.Snapshot{Position: 1, Duration: 10, NowPlaying: "stale metadata"}
	c.Tick()
	if c.Status().NowPlaying != "stale metadata" {
		t.Fatalf("setup: expected NowPlaying to be set before switching tracks")
	}
	if e := c.Execute(Command{Action: "next"}); e != nil {
		t.Fatal(e)
	}
	if got := c.Status().NowPlaying; got != "" {
		t.Fatalf("expected NowPlaying to be cleared by load(), got %q", got)
	}
}

func TestStopClearsRadioLiveMetadataAndDuration(t *testing.T) {
	c, b, _ := setup(t)
	if e := c.Execute(Command{Action: "radio", StreamURL: "https://stream.example/live.mp3", Title: "Station", TrackID: "radio-1"}); e != nil {
		t.Fatal(e)
	}
	b.snapshot = audio.Snapshot{Position: 5, Duration: 12, NowPlaying: "Artist - Song"}
	c.Tick()
	if c.Status().NowPlaying == "" {
		t.Fatal("setup: expected radio metadata before stop")
	}
	if e := c.Execute(Command{Action: "stop"}); e != nil {
		t.Fatal(e)
	}
	status := c.Status()
	if status.NowPlaying != "" || status.Position != 0 || status.Duration != 0 {
		t.Fatalf("stop left stale radio state: %#v", status)
	}
}

func TestRadioActionRejectsEmptyStreamURL(t *testing.T) {
	c, _, _ := setup(t)
	if e := c.Execute(Command{Action: "radio", Title: "No URL"}); e == nil {
		t.Fatal("expected an error for a missing stream_url")
	}
}

// TestRadioActionRejectsNonHTTPScheme guards the /api/command entry point
// directly: this Command reaches Execute without ever going through
// server.ExecutePlaybackTarget's Store-backed lookup (see
// validateStreamURL's doc comment), so Execute itself must reject a
// non-http(s) scheme instead of trusting the caller.
func TestRadioActionRejectsNonHTTPScheme(t *testing.T) {
	for _, raw := range []string{"file:///etc/passwd", "ftp://example.com/x", "not-a-url", ""} {
		c, _, _ := setup(t)
		if e := c.Execute(Command{Action: "radio", StreamURL: raw, Title: "Bad Scheme"}); e == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}

func TestRadioActionAcceptsHTTPAndHTTPS(t *testing.T) {
	for _, raw := range []string{"http://stream.example/live.mp3", "https://stream.example/live.mp3"} {
		c, _, _ := setup(t)
		if e := c.Execute(Command{Action: "radio", StreamURL: raw, Title: "Good Scheme"}); e != nil {
			t.Fatalf("expected %q to be accepted, got %v", raw, e)
		}
	}
}

func TestDecoderFailureDoesNotPretendPlayback(t *testing.T) {
	c, b, id := setup(t)
	b.loadError = true
	if c.Execute(Command{Action: "folder", FolderID: id}) == nil {
		t.Fatal("expected error")
	}
	if c.Status().State != "error" || c.Status().Error == "" {
		t.Fatal("false playback state")
	}
}
func TestConcurrentInputs(t *testing.T) {
	c, b, id := setup(t)
	c.Execute(Command{Action: "folder", FolderID: id})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				c.Execute(Command{Action: "volume_delta", Value: 1})
				_ = c.Status()
			}
		}()
	}
	wg.Wait()
	if c.Status().Volume != 45 {
		t.Fatal("cap lost under concurrency")
	}
	// CORE-REL-003: Controller state and the backend's own last-committed
	// volume must never diverge -- both are written from the same `target`
	// inside the same backendMu-held closure, so after every goroutine has
	// returned (wg.Wait()) there can be no backend call still in flight.
	if b.volume != c.Status().Volume {
		t.Fatalf("controller/backend volume diverged: controller=%d backend=%d", c.Status().Volume, b.volume)
	}
}

// TestConcurrentInputsLowerBound is CORE-REL-003's symmetric counterpart to
// TestConcurrentInputs: many parallel volume_delta(-1) must reliably
// converge at the lower bound (0), not just the upper one.
func TestConcurrentInputsLowerBound(t *testing.T) {
	c, b, id := setup(t)
	c.Execute(Command{Action: "folder", FolderID: id})
	c.Execute(Command{Action: "volume", Value: 10})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				c.Execute(Command{Action: "volume_delta", Value: -1})
				_ = c.Status()
			}
		}()
	}
	wg.Wait()
	if c.Status().Volume != 0 {
		t.Fatal("lower bound lost under concurrency")
	}
	if b.volume != c.Status().Volume {
		t.Fatalf("controller/backend volume diverged: controller=%d backend=%d", c.Status().Volume, b.volume)
	}
}

// TestConcurrentInputsMixedAbsoluteAndRelative is CORE-REL-003's mixed case:
// concurrent absolute ("volume") and relative ("volume_delta") commands.
// Genuinely concurrent goroutines give no guarantee about their relative
// execution order, so this deliberately does not assert one specific
// numeric end value -- only properties that must hold for *any* valid
// serialization: the result stays within the configured bounds, and
// Controller state and the backend's own committed value never diverge
// (the actual regression this fix closes).
func TestConcurrentInputsMixedAbsoluteAndRelative(t *testing.T) {
	c, b, id := setup(t)
	c.Execute(Command{Action: "folder", FolderID: id})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				c.Execute(Command{Action: "volume", Value: 20})
				_ = c.Status()
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				c.Execute(Command{Action: "volume_delta", Value: 1})
				_ = c.Status()
			}
		}()
	}
	wg.Wait()
	final := c.Status().Volume
	if final < 0 || final > 45 {
		t.Fatalf("volume out of bounds: %d", final)
	}
	if b.volume != final {
		t.Fatalf("controller/backend volume diverged: controller=%d backend=%d", final, b.volume)
	}
}

type fakeProgress struct {
	position, duration      int64
	found, completed        bool
	puts                    int
	provider, media         string
	title, subtitle, cover  string
	contextTitle, contextID string
}

func (f *fakeProgress) PutProgress(provider, accountID, mediaID string, positionMS, durationMS int64, contextID string, itemIndex int, completed bool) error {
	f.puts++
	f.provider = provider
	f.media = mediaID
	f.position = positionMS
	f.duration = durationMS
	f.completed = completed
	return nil
}
func (f *fakeProgress) PutProgressWithMetadata(provider, accountID, mediaID string, positionMS, durationMS int64, contextID string, itemIndex int, completed bool, title, subtitle, cover, contextTitle string) error {
	f.puts++
	f.provider = provider
	f.media = mediaID
	f.position = positionMS
	f.duration = durationMS
	f.completed = completed
	f.contextID = contextID
	f.title = title
	f.subtitle = subtitle
	f.cover = cover
	f.contextTitle = contextTitle
	return nil
}
func (f *fakeProgress) GetProgress(provider, accountID, mediaID string) (int64, int64, bool, bool, error) {
	f.provider = provider
	f.media = mediaID
	return f.position, f.duration, f.completed, f.found, nil
}

// End-of-album replay must not overwrite a completed checkpoint with the
// previous EOF position. RFID/barcode dispatches Action=folder while touch/HA
// can dispatch Action=play, so both paths must restart at zero.
func TestFolderReplayAfterEOFDoesNotRestoreFinishedPosition(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 30, Duration: 30, Ended: true}
	c.Tick() // first track finished -> next track
	c.Tick() // last track finished -> stopped
	if st := c.Status(); st.State != "stopped" || !repo.completed {
		t.Fatalf("EOF did not persist completion: status=%+v, progress=%+v", st, repo)
	}
	b.seek = -1
	puts := repo.puts
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if !repo.completed || repo.puts != puts {
		t.Fatalf("replay overwrote completed checkpoint: %+v", repo)
	}
	if st := c.Status(); st.State != "playing" || st.Position != 0 || st.Index != 0 {
		t.Fatalf("folder did not restart from beginning: %+v", st)
	}
	if b.seek != -1 || b.loaded != 3 {
		t.Fatalf("replay unexpectedly resumed at EOF: seek=%g loaded=%d", b.seek, b.loaded)
	}
}

func TestLegacyUnfinishedCheckpointAtEOFRestartsFromZero(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{position: 120000, duration: 120000, found: true, completed: false}
	c.SetProgressRepository(repo)
	b.seek = -1
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if b.seek != -1 || c.Status().Position != 0 {
		t.Fatalf("legacy EOF position should be ignored: seek=%g status=%+v", b.seek, c.Status())
	}
}

func TestExplicitResumeForLongSingleTrack(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{position: 6 * 60 * 60 * 1000, duration: 23 * 60 * 60 * 1000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "resume", FolderID: id, ItemIndex: 0}); err != nil {
		t.Fatal(err)
	}
	if b.seek != 6*60*60 || c.Status().Position != 6*60*60 {
		t.Fatalf("explicit resume did not restore long item: seek=%v status=%v", b.seek, c.Status().Position)
	}
	b.snapshot = audio.Snapshot{Position: 6*60*60 + 10, Duration: 23 * 60 * 60}
	c.Tick()
	if err := c.Execute(Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if repo.puts == 0 || repo.provider != "local" || repo.media == "" {
		t.Fatalf("progress not stored: %#v", repo)
	}
}

// TestNextPreviousCommands covers Phase 2 item 12: explicit Next/Previous
// commands (not just EOF-driven auto-advance), including the boundaries --
// Previous at the first track stays there, Next at the last track stops
// cleanly instead of erroring or wrapping around.
func TestNextPreviousCommands(t *testing.T) {
	c, b, id := setup(t)
	if e := c.Execute(Command{Action: "folder", FolderID: id}); e != nil {
		t.Fatal(e)
	}
	// Previous at the first track restarts it (same convention as most media
	// players), which is itself a load -- so loaded goes from 1 to 2 here.
	if e := c.Execute(Command{Action: "previous"}); e != nil {
		t.Fatal(e)
	}
	if c.Status().Index != 0 || b.loaded != 2 {
		t.Fatalf("previous at first track: index=%d loaded=%d", c.Status().Index, b.loaded)
	}
	if e := c.Execute(Command{Action: "next"}); e != nil {
		t.Fatal(e)
	}
	if c.Status().Index != 1 || b.loaded != 3 {
		t.Fatalf("next did not advance: index=%d loaded=%d", c.Status().Index, b.loaded)
	}
	if e := c.Execute(Command{Action: "next"}); e != nil {
		t.Fatal(e)
	}
	if c.Status().State != "stopped" || c.Status().Index != 1 {
		t.Fatalf("next past last track did not stop cleanly: state=%q index=%d", c.Status().State, c.Status().Index)
	}
	if e := c.Execute(Command{Action: "previous"}); e != nil {
		t.Fatal(e)
	}
	if c.Status().Index != 0 || b.loaded != 4 {
		t.Fatalf("previous after stop did not reload prior track: index=%d loaded=%d", c.Status().Index, b.loaded)
	}
}

// TestCloseDuringPlaybackSavesProgressAndStopsCleanly covers Phase 2 item 12
// (server shutdown during playback): Close must persist progress for the
// current track and stop the backend without panicking, regardless of the
// state playback was in.
func TestCloseDuringPlaybackSavesProgressAndStopsCleanly(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{}
	c.SetProgressRepository(repo)
	if e := c.Execute(Command{Action: "folder", FolderID: id}); e != nil {
		t.Fatal(e)
	}
	b.snapshot = audio.Snapshot{Position: 12, Duration: 180}
	c.Tick()
	if e := c.Close(); e != nil {
		t.Fatal(e)
	}
	if repo.puts == 0 || repo.completed {
		t.Fatalf("shutdown mid-playback did not persist an in-progress save: %#v", repo)
	}
	if repo.position != 12000 {
		t.Fatalf("wrong position persisted at shutdown: %d", repo.position)
	}
}
func TestResumeCommandStartsSavedQueueItem(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{position: 120000, duration: 3600000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "resume", FolderID: id, ItemIndex: 1}); err != nil {
		t.Fatal(err)
	}
	if c.Status().Index != 1 || b.seek != 120 {
		t.Fatalf("resume did not start saved item: status=%#v seek=%v", c.Status(), b.seek)
	}
	if err := c.Execute(Command{Action: "resume", FolderID: id, ItemIndex: 99}); err == nil {
		t.Fatal("out-of-range resume item accepted")
	}
}

// Spoken-word episodes resume at their checkpoint on a normal start
// (audit FINDING-005); Command.Restart is the explicit way back to 0:00.
func TestPodcastDirectPlayResumesCheckpoint(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 125000, duration: 3600000, found: true}
	c.SetProgressRepository(repo)
	err := c.Execute(Command{
		Action: "podcast", StreamURL: "https://cdn.example.com/episode.mp3",
		Title: "Episode 42", TrackID: "pod-42", Cover: "https://example.com/cover.jpg",
		ContextID: "https://example.com/feed.xml", ContextTitle: "Space Podcast",
	})
	if err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.State != "playing" || st.FolderID != "https://example.com/feed.xml" || st.Folder != "Space Podcast" {
		t.Fatalf("unexpected podcast status: %#v", st)
	}
	if len(st.Queue) != 1 || st.Queue[0].Provider != "podcast" || st.Queue[0].ResumePolicy != "position" {
		t.Fatalf("unexpected podcast queue: %#v", st.Queue)
	}
	if b.seek != 125 || st.Position != 125 {
		t.Fatalf("direct podcast launch did not resume: seek=%v state=%+v", b.seek, st)
	}
	b.snapshot = audio.Snapshot{Position: 140, Duration: 3600}
	c.Tick()
	if err := c.Execute(Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if repo.puts == 0 || repo.provider != "podcast" || repo.media != "pod-42" {
		t.Fatalf("podcast progress was not persisted: %#v", repo)
	}
	if repo.title != "Episode 42" || repo.contextTitle != "Space Podcast" || repo.contextID != "https://example.com/feed.xml" || repo.cover != "https://example.com/cover.jpg" {
		t.Fatalf("podcast progress metadata was not persisted: %#v", repo)
	}
}

func TestPodcastActionRejectsUnsafeURLAndMissingID(t *testing.T) {
	c, _, _ := setup(t)
	if err := c.Execute(Command{Action: "podcast", StreamURL: "file:///etc/passwd", TrackID: "x"}); err == nil {
		t.Fatal("unsafe podcast URL accepted")
	}
	if err := c.Execute(Command{Action: "podcast", StreamURL: "https://example.com/e.mp3"}); err == nil {
		t.Fatal("podcast without stable track id accepted")
	}
}

// Regression for audit FINDING-001: a normal Audible start (category,
// library, RFID) resumes instead of starting at 0:00 and overwriting the
// listening position.
func TestAudibleDirectPlayResumesCheckpoint(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 38_545_468, duration: 39_180_000, found: true}
	c.SetProgressRepository(repo)
	err := c.Execute(Command{
		Action: "audible", StreamURL: "https://example.com/audible/master.m3u8",
		Title: "Hörbuch", TrackID: "BOOK1", Cover: "https://example.com/cover.jpg",
		ContextID: "BOOK1", ContextTitle: "Hörbuch",
	})
	if err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.State != "playing" || st.FolderID != "BOOK1" || st.Folder != "Hörbuch" {
		t.Fatalf("unexpected Audible status: %#v", st)
	}
	if len(st.Queue) != 1 || st.Queue[0].Provider != "audible" || st.Queue[0].ResumePolicy != "position" {
		t.Fatalf("unexpected Audible queue: %#v", st.Queue)
	}
	if b.seek != 38_545.468 || st.Position != 38_545.468 {
		t.Fatalf("direct Audible launch did not resume: seek=%v state=%+v", b.seek, st)
	}
	b.snapshot = audio.Snapshot{Position: 38_560, Duration: 39_180}
	c.Tick()
	if err := c.Execute(Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if repo.puts == 0 || repo.provider != "audible" || repo.media != "BOOK1" {
		t.Fatalf("Audible progress was not persisted: %#v", repo)
	}
	if repo.title != "Hörbuch" || repo.contextID != "BOOK1" || repo.cover != "https://example.com/cover.jpg" {
		t.Fatalf("Audible progress metadata was not persisted: %#v", repo)
	}
	b.snapshot = audio.Snapshot{Position: 39_180, Duration: 39_180, Ended: true}
	c.Tick()
	if repo.completed {
		t.Fatalf("Audible completion must remain provider-authoritative: %#v", repo)
	}
}

func TestAudibleActionRejectsUnsafeURLAndMissingID(t *testing.T) {
	c, _, _ := setup(t)
	if err := c.Execute(Command{Action: "audible", StreamURL: "file:///etc/passwd", TrackID: "BOOK1"}); err == nil {
		t.Fatal("unsafe Audible URL accepted")
	}
	if err := c.Execute(Command{Action: "audible", StreamURL: "https://example.com/master.m3u8"}); err == nil {
		t.Fatal("Audible without stable track id accepted")
	}
}

func TestNewWithInitialVolumeUsesConfiguredStartupVolumeOnFirstLoad(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "track.wav"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeAudio{}
	controller, err := NewWithInitialVolume(lib, backend, 100, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = controller.Close() })

	if got := controller.Status().Volume; got != 10 {
		t.Fatalf("initial controller volume=%d want 10", got)
	}
	if err := controller.Execute(Command{Action: "folder", FolderID: lib.Folders[0].ID}); err != nil {
		t.Fatal(err)
	}
	if backend.volume != 10 {
		t.Fatalf("first backend load volume=%d want configured startup volume 10", backend.volume)
	}
}

func TestNewWithInitialVolumeAcceptsMuteAndRejectsAboveMax(t *testing.T) {
	backend := &fakeAudio{}
	controller, err := NewWithInitialVolume(&library.Library{}, backend, 60, 0)
	if err != nil {
		t.Fatalf("0%% startup volume should be valid: %v", err)
	}
	if got := controller.Status().Volume; got != 0 {
		t.Fatalf("initial volume=%d want 0", got)
	}
	_ = controller.Close()

	if _, err := NewWithInitialVolume(&library.Library{}, &fakeAudio{}, 60, 61); err == nil {
		t.Fatal("startup volume above max must be rejected")
	}
}

func TestJellyfinActionStreamsAndSkipsLibraryValidate(t *testing.T) {
	b := &fakeAudio{}
	c, err := New(&library.Library{}, b, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	err = c.Execute(Command{
		Action:       "jellyfin",
		StreamURL:    "http://127.0.0.1:8090/api/external/jellyfin/stream/track-1",
		TrackID:      "jellyfin:track-1",
		Title:        "Jellyfin Song",
		Cover:        "/api/external/jellyfin/image/track-1",
		ContextID:    "jellyfin",
		ContextTitle: "Jellyfin",
	})
	if err != nil {
		t.Fatalf("Jellyfin stream must not be validated as a local-library path: %v", err)
	}
	st := c.Status()
	if st.State != "playing" || len(st.Queue) != 1 || st.Queue[0].Provider != "jellyfin" {
		t.Fatalf("unexpected Jellyfin player state: %#v", st)
	}
	if st.Queue[0].Path != "http://127.0.0.1:8090/api/external/jellyfin/stream/track-1" {
		t.Fatalf("unexpected Jellyfin stream path %q", st.Queue[0].Path)
	}
}

func TestJellyfinActionRejectsUnsafeURLAndMissingID(t *testing.T) {
	b := &fakeAudio{}
	c, err := New(&library.Library{}, b, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	if err := c.Execute(Command{Action: "jellyfin", StreamURL: "file:///etc/passwd", TrackID: "jellyfin:x"}); err == nil {
		t.Fatal("unsafe Jellyfin URL accepted")
	}
	if err := c.Execute(Command{Action: "jellyfin", StreamURL: "http://127.0.0.1:8090/api/external/jellyfin/stream/x"}); err == nil {
		t.Fatal("Jellyfin without stable track id accepted")
	}
}

func TestFolderCommandCoverOverridesScannedArtwork(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "track.mp3"), []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeAudio{}
	c, err := New(lib, backend, 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 {
		t.Fatalf("folders=%d", len(lib.Folders))
	}
	if err := c.Execute(Command{Action: "folder", FolderID: lib.Folders[0].ID, Cover: "/api/artwork/custom.png"}); err != nil {
		t.Fatal(err)
	}
	if got := c.Status().Cover; got != "/api/artwork/custom.png" {
		t.Fatalf("cover=%q", got)
	}
}

func TestForcedRestartSkipsSavedPositionWithoutDeletingCheckpoint(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{position: 123000, duration: 180000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if b.seek != 0 || c.Status().Position != 0 {
		t.Fatalf("normal launch must start at zero: %+v seek=%g", c.Status(), b.seek)
	}
	b.seek = -1
	if err := c.Execute(Command{Action: "folder", FolderID: id, Restart: true}); err != nil {
		t.Fatal(err)
	}
	if c.Status().Position != 0 || b.seek != -1 {
		t.Fatalf("forced restart used saved position: %+v seek=%g", c.Status(), b.seek)
	}
	if repo.position != 0 || repo.completed {
		t.Fatalf("forced restart left stale checkpoint: %+v", repo)
	}
}

// The Admin safety ceiling must apply to an already playing mpv backend.
// A subsequent input or newly loaded track must never exceed it.
func TestMaxVolumeAppliedDuringPlaybackAndAcrossTracks(t *testing.T) {
	c, b, id := setup(t)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(Command{Action: "volume", Value: 40}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetMaxVolume(25); err != nil {
		t.Fatal(err)
	}
	status := c.Status()
	if status.Volume != 25 || status.MaxVolume != 25 || b.volume != 25 {
		t.Fatalf("live cap not applied to backend/status: %+v volume=%d", status, b.volume)
	}
	if err := c.Execute(Command{Action: "volume", Value: 100}); err != nil {
		t.Fatal(err)
	}
	if status = c.Status(); status.Volume != 25 {
		t.Fatalf("volume command evaded live cap: %+v", status)
	}
	if err := c.Execute(Command{Action: "next"}); err != nil {
		t.Fatal(err)
	}
	if b.volume != 25 {
		t.Fatalf("next track restarted at %d, expected cap 25", b.volume)
	}
	if err := c.SetMaxVolume(75); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(Command{Action: "volume", Value: 70}); err != nil {
		t.Fatal(err)
	}
	if status = c.Status(); status.Volume != 70 || status.MaxVolume != 75 {
		t.Fatalf("new cap not applied: %+v", status)
	}
	if err := c.SetMaxVolume(0); err == nil {
		t.Fatal("invalid live ceiling accepted")
	}
	if status = c.Status(); status.MaxVolume != 75 {
		t.Fatal("invalid ceiling mutated state")
	}
}

func TestMaxVolumeImmediateBeforeFirstMedia(t *testing.T) {
	c, b, id := setup(t)
	if err := c.SetMaxVolume(15); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if b.volume != 15 || c.Status().MaxVolume != 15 {
		t.Fatalf("new playback at %d with ceiling %d", b.volume, c.Status().MaxVolume)
	}
}

func TestNormalFolderAndSingleTrackIgnoreStaleCheckpoint(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{position: 90000, duration: 180000, found: true}
	c.SetProgressRepository(repo)
	for _, command := range []Command{{Action: "folder", FolderID: id}, {Action: "single", FolderID: id, ItemIndex: 1}} {
		b.seek = 0
		if err := c.Execute(command); err != nil {
			t.Fatal(err)
		}
		if b.seek != 0 || c.Status().Position != 0 {
			t.Fatalf("normal start restored old seek: %+v / %v", command, b.seek)
		}
	}
	if len(c.Status().Queue) != 1 {
		t.Fatal("single track must not auto-next into a second chapter")
	}
	if err := c.Execute(Command{Action: "single", FolderID: id, ItemIndex: 99}); err == nil {
		t.Fatal("invalid random track accepted")
	}
}

func TestResumeCurrentAtOnlyExplicitAndBounded(t *testing.T) {
	c, b, id := setup(t)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if err := c.ResumeCurrentAt(42000); err != nil {
		t.Fatal(err)
	}
	if b.seek != 42 || c.Status().Position != 42 {
		t.Fatalf("explicit seek failed: %v / %+v", b.seek, c.Status())
	}
	if err := c.ResumeCurrentAt(-1); err != nil {
		t.Fatal(err)
	}
	if err := c.ResumeCurrentAt(int64(9 * 24 * time.Hour / time.Millisecond)); err == nil {
		t.Fatal("unbounded resume position accepted")
	}
}

func TestPausedPlaybackDoesNotRefreshResumeTimestamp(t *testing.T) {
	c, b, id := setup(t)
	repo := &fakeProgress{}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 30, Duration: 180, Paused: false}
	c.Tick()
	if err := c.Execute(Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	count := repo.puts
	if count < 1 {
		t.Fatalf("pause must store last position: %+v", repo)
	}
	b.snapshot = audio.Snapshot{Position: 30, Duration: 180, Paused: true}
	c.lastProgressSave = time.Now().Add(-time.Minute)
	for i := 0; i < 4; i++ {
		c.Tick()
	}
	if repo.puts != count {
		t.Fatalf("paused album was promoted to recent history without playback (%d -> %d saves)", count, repo.puts)
	}
}
func TestNaturalQueueCompletionNotManualStop(t *testing.T) {
	c, b, id := setup(t)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	session, _, ended := c.QueueEndState()
	if ended {
		t.Fatal("armed on start")
	}
	b.snapshot = audio.Snapshot{Ended: true, Duration: 30, Position: 30}
	c.Tick()
	if _, _, ended = c.QueueEndState(); ended {
		t.Fatal("first chapter completed queue")
	}
	c.Tick()
	got, state, ended := c.QueueEndState()
	if got != session || state != "stopped" || !ended {
		t.Fatalf("EOF not marked: %d %s %v", got, state, ended)
	}
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	if _, _, ended = c.QueueEndState(); ended {
		t.Fatal("manual stop counted as EOF")
	}
}
func TestNaturalStreamQueueCompletionGuard(t *testing.T) {
	c, b, _ := setup(t)
	queue := []library.Track{
		{ID: "demo-1", Title: "A", Provider: "jellyfin", Path: "https://example.invalid/stream/1"},
		{ID: "demo-2", Title: "B", Provider: "jellyfin", Path: "https://example.invalid/stream/2"},
	}
	start := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.st.Queue = append([]library.Track(nil), queue...)
		if err := c.startSession(0, loadMode{restart: true, fresh: true}); err != nil {
			t.Fatal(err)
		}
	}
	start()
	b.snapshot = audio.Snapshot{Position: 20, Duration: 100, Ended: true}
	c.Tick()
	b.snapshot = audio.Snapshot{Position: 99, Duration: 100, Ended: true}
	c.Tick()
	if _, _, ended := c.QueueEndState(); ended {
		t.Fatal("early stream EOF armed shutdown")
	}
	start()
	b.snapshot = audio.Snapshot{Position: 99, Duration: 100, Ended: true}
	c.Tick()
	c.Tick()
	if _, _, ended := c.QueueEndState(); !ended {
		t.Fatal("finite stream completion not marked")
	}
	start()
	_, revision, _, _ := c.QueueEndArmState()
	if err := c.Execute(Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	_, after, _, ended := c.QueueEndArmState()
	if after == revision || ended {
		t.Fatal("manual stop revision did not change")
	}
}
