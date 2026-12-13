package core

import (
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/library"
)

// contextProgress adds core.ContextProgressRepository to fakeProgress.
type contextProgress struct {
	fakeProgress
	buried bool
}

func (c *contextProgress) HasUnfinishedProgressInContext(provider, accountID, contextID, exceptMediaID string) (bool, error) {
	return c.buried, nil
}

func audibleCommand(extra ...func(*Command)) Command {
	cmd := Command{
		Action: "audible", StreamURL: "https://example.com/audible/master.m3u8",
		Title: "Hörbuch", TrackID: "BOOK1", ContextID: "BOOK1", ContextTitle: "Hörbuch",
	}
	for _, f := range extra {
		f(&cmd)
	}
	return cmd
}

func pauseAt(t *testing.T, c *Controller, b *fakeAudio, seconds, duration float64) {
	t.Helper()
	if c.Status().State == "paused" {
		if err := c.Execute(Command{Action: "play"}); err != nil {
			t.Fatal(err)
		}
	}
	b.snapshot = audio.Snapshot{Position: seconds, Duration: duration}
	c.Tick()
	if err := c.Execute(Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
}

func TestRestartStartsAtZeroAndClearsCheckpoint(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 3_600_000, duration: 36_000_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(audibleCommand(func(cmd *Command) { cmd.Restart = true })); err != nil {
		t.Fatal(err)
	}
	if b.seek != 0 || c.Status().Position != 0 {
		t.Fatalf("restart resumed: seek=%v status=%+v", b.seek, c.Status())
	}
	if repo.puts != 1 || repo.position != 0 {
		t.Fatalf("restart must clear the checkpoint at once: puts=%d position=%d", repo.puts, repo.position)
	}
}

// A stream may report a stale position right after the resume seek; that
// must never become the new checkpoint (FINDING-001 step 3).
func TestResumeGuardIgnoresStalePositionAfterSeek(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 3_600_000, duration: 36_000_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(audibleCommand()); err != nil {
		t.Fatal(err)
	}
	pauseAt(t, c, b, 2, 36_000)
	if repo.puts != 0 || repo.position != 3_600_000 {
		t.Fatalf("stale position overwrote the checkpoint: puts=%d position=%d", repo.puts, repo.position)
	}
	pauseAt(t, c, b, 3_620, 36_000)
	if repo.position != 3_620_000 {
		t.Fatalf("regular progress after the resume point was not saved: %d", repo.position)
	}
	// Once outgrown, the guard is gone: later saves are unrestricted.
	pauseAt(t, c, b, 3_610, 36_000)
	if repo.position != 3_610_000 {
		t.Fatalf("guard outlived the resume point: %d", repo.position)
	}
}

func TestExplicitSeekBackwardsIsSaved(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 3_600_000, duration: 36_000_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(audibleCommand()); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 3_600, Duration: 36_000}
	c.Tick()
	if err := c.Execute(Command{Action: "seek", Value: 60}); err != nil {
		t.Fatal(err)
	}
	if repo.position != 60_000 {
		t.Fatalf("deliberate rewind was not saved: %d", repo.position)
	}
	pauseAt(t, c, b, 75, 36_000)
	if repo.position != 75_000 {
		t.Fatalf("progress after a deliberate rewind was not saved: %d", repo.position)
	}
}

func TestStartMSOverridesStoredCheckpoint(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 3_600_000, duration: 36_000_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(audibleCommand(func(cmd *Command) { cmd.StartMS = 7_200_000 })); err != nil {
		t.Fatal(err)
	}
	if b.seek != 7_200 {
		t.Fatalf("caller-chosen start ignored: seek=%v", b.seek)
	}
}

func TestFinishedCheckpointStartsFromBeginning(t *testing.T) {
	c, b, _ := setup(t)
	c.SetProgressRepository(&fakeProgress{position: 35_999_000, duration: 36_000_000, found: true})
	if err := c.Execute(audibleCommand()); err != nil {
		t.Fatal(err)
	}
	if b.seek != 0 {
		t.Fatalf("finished book resumed into its last seconds: seek=%v", b.seek)
	}
}

// Play after Stop continues an audiobook instead of restarting it.
func TestPlayAfterStopResumesAudible(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 3_600_000, duration: 36_000_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(audibleCommand()); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 3_650, Duration: 36_000}
	c.Tick()
	if err := c.Execute(Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	b.seek = 0
	if err := c.Execute(Command{Action: "play"}); err != nil {
		t.Fatal(err)
	}
	if b.seek != 3_650 {
		t.Fatalf("play after stop did not continue: seek=%v", b.seek)
	}
}

// "previous" on the only item has always meant "from the beginning".
func TestPreviousOnSingleItemRestarts(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 3_600_000, duration: 36_000_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(audibleCommand()); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 3_650, Duration: 36_000}
	c.Tick()
	b.seek = 0
	if err := c.Execute(Command{Action: "previous"}); err != nil {
		t.Fatal(err)
	}
	if b.seek != 0 || repo.position != 0 {
		t.Fatalf("previous on the only item did not restart: seek=%v position=%d", b.seek, repo.position)
	}
}

// A fresh start over an older checkpoint of the same item (provider without
// resume default) keeps that checkpoint until the user steers.
func TestFreshStartKeepsOlderCheckpointUntilUserSeeks(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 125_000, duration: 3_600_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "jellyfin", StreamURL: "https://example.com/j.mp3", TrackID: "jellyfin:1", Title: "Track"}); err != nil {
		t.Fatal(err)
	}
	if b.seek != 0 {
		t.Fatalf("jellyfin must keep its 0:00 start: seek=%v", b.seek)
	}
	pauseAt(t, c, b, 20, 3_600)
	if repo.puts != 0 {
		t.Fatalf("fresh start overwrote the older checkpoint: position=%d", repo.position)
	}
	if err := c.Execute(Command{Action: "seek", Value: 30}); err != nil {
		t.Fatal(err)
	}
	if repo.position != 30_000 {
		t.Fatalf("seek did not lift the guard: %d", repo.position)
	}
}

// A fresh album start must not bury another track's unfinished checkpoint
// in "Zuletzt gehört" by accident (FINDING-005).
func TestFreshAlbumStartHoldsCheckpointBriefly(t *testing.T) {
	c, b, id := setup(t)
	repo := &contextProgress{buried: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	pauseAt(t, c, b, 30, 300)
	if repo.puts != 0 {
		t.Fatalf("accidental album start buried the older checkpoint: puts=%d", repo.puts)
	}
	pauseAt(t, c, b, float64(FreshStartHoldMS/1000)+1, 300)
	if repo.puts != 1 || repo.position != FreshStartHoldMS+1000 {
		t.Fatalf("real listening was not saved after the hold: puts=%d position=%d", repo.puts, repo.position)
	}
}

func TestFreshAlbumStartWithoutOtherCheckpointSavesNormally(t *testing.T) {
	c, b, id := setup(t)
	repo := &contextProgress{}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	pauseAt(t, c, b, 30, 300)
	if repo.puts != 1 || repo.position != 30_000 {
		t.Fatalf("album without older checkpoint must save as before: puts=%d position=%d", repo.puts, repo.position)
	}
}

func TestFreshAlbumHoldEndsAtNaturalTrackEnd(t *testing.T) {
	c, b, id := setup(t)
	repo := &contextProgress{buried: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 60, Duration: 60, Ended: true}
	c.Tick()
	if !repo.completed || repo.puts == 0 {
		t.Fatalf("finished first track was not recorded: %+v", repo.fakeProgress)
	}
	if c.Status().Index != 1 {
		t.Fatalf("album did not advance: %+v", c.Status())
	}
	repo.completed = false
	pauseAt(t, c, b, 10, 60)
	if repo.position != 10_000 || repo.completed {
		t.Fatalf("second track after a real track end must save normally: %+v", repo.fakeProgress)
	}
}

func longBookCommand(startMS int64) Command {
	parts := []StreamPart{
		{URL: "http://127.0.0.1:8090/api/audible/hls/a/index.m3u8", StreamPart: library.StreamPart{Offset: 0, Duration: 24 * 3600, Total: 40 * 3600}},
		{URL: "http://127.0.0.1:8090/api/audible/hls/b/index.m3u8", StreamPart: library.StreamPart{Offset: 24 * 3600, Duration: 16 * 3600, Total: 40 * 3600}},
	}
	return audibleCommand(func(cmd *Command) {
		cmd.StreamURL = parts[0].URL
		cmd.Parts = parts
		cmd.StartMS = startMS
	})
}

func TestStreamPartsKeepPositionsAbsolute(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 30 * 3_600_000, duration: 40 * 3_600_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(longBookCommand(30 * 3_600_000)); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.Index != 1 || b.seek != 6*3600 || st.Position != 30*3600 || st.Duration != 40*3600 {
		t.Fatalf("index=%d seek=%v position=%v duration=%v", st.Index, b.seek, st.Position, st.Duration)
	}
	b.snapshot = audio.Snapshot{Position: 6*3600 + 20, Duration: 16 * 3600}
	c.Tick()
	if st := c.Status(); st.Position != 30*3600+20 || st.Duration != 40*3600 {
		t.Fatalf("tick position/duration = %v/%v", st.Position, st.Duration)
	}
	if err := c.Execute(Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if repo.position != 30*3_600_000+20_000 || repo.media != "BOOK1" {
		t.Fatalf("checkpoint = %d (%s), want absolute", repo.position, repo.media)
	}
}

func TestStreamPartSeekAcrossParts(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{position: 30 * 3_600_000, duration: 40 * 3_600_000, found: true}
	c.SetProgressRepository(repo)
	if err := c.Execute(longBookCommand(30 * 3_600_000)); err != nil {
		t.Fatal(err)
	}
	loads := b.loaded
	if err := c.Execute(Command{Action: "seek", Value: 3600}); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if b.loaded != loads+1 || st.Index != 0 || b.seek != 3600 || st.Position != 3600 {
		t.Fatalf("cross-part seek: loads=%d index=%d seek=%v position=%v", b.loaded-loads, st.Index, b.seek, st.Position)
	}
	if repo.position != 3_600_000 {
		t.Fatalf("seek not saved: %d", repo.position)
	}
	// A seek inside the loaded part does not reload.
	if err := c.Execute(Command{Action: "seek", Value: 7200}); err != nil {
		t.Fatal(err)
	}
	if b.loaded != loads+1 || b.seek != 7200 {
		t.Fatalf("in-part seek reloaded or mis-mapped: loads=%d seek=%v", b.loaded-loads, b.seek)
	}
}

func TestStreamPartEndContinues(t *testing.T) {
	c, b, _ := setup(t)
	repo := &fakeProgress{found: false}
	c.SetProgressRepository(repo)
	if err := c.Execute(longBookCommand(0)); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 24 * 3600, Duration: 24 * 3600, Ended: true}
	c.Tick()
	if repo.completed {
		t.Fatal("part end recorded as finished book")
	}
	if st := c.Status(); st.Index != 1 || st.State != "playing" || st.Position != 24*3600 {
		t.Fatalf("did not continue with part 2: %+v", st)
	}
}

// A cross-part seek whose part load is superseded by a new command must not
// seek inside the new command's media afterwards.
func TestStreamPartSeekSupersededDoesNotSeekNewMedia(t *testing.T) {
	c, g, id := setupGated(t)
	g.disarm()
	c.SetProgressRepository(&fakeProgress{})
	if err := c.Execute(longBookCommand(30 * 3_600_000)); err != nil {
		t.Fatal(err)
	}
	g.rearm()
	seekDone := make(chan error, 1)
	go func() { seekDone <- c.Execute(Command{Action: "seek", Value: 3600}) }()
	<-g.entered // part 1 load in flight
	g.mu.Lock()
	g.seek = -1
	g.mu.Unlock()
	playDone := make(chan error, 1)
	go func() { playDone <- c.Execute(Command{Action: "folder", FolderID: id}) }()
	waitFor(t, time.Second, "superseded seek", seekDone)
	waitFor(t, time.Second, "new album", playDone)
	if st := c.Status(); st.Queue[0].Provider == "audible" || st.Position != 0 {
		t.Fatalf("album state after superseded seek: %+v", st)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.seek != -1 {
		t.Fatalf("superseded seek still seeked the new media to %v", g.seek)
	}
}
