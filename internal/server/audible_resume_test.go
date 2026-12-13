package server

// Regression tests for the Audible resume/position flow (audit FINDING-001,
// -003, -004), derived from the audit's reproduction tests. They drive the
// real ExecutePlaybackTarget -> playAudibleWithRestart -> core.Controller
// path with a fake mpv whose clock only moves when the test says so, and a
// fake Audible helper that records every position push. The push loop is
// driven round by round, so no test waits for real tickers.

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
	"net/http"
)

// clockBackend is a fake mpv: position only moves through play().
type clockBackend struct {
	mu       sync.Mutex
	position float64
	duration float64
	paused   bool
	loaded   bool
	seeks    []float64
}

func (*clockBackend) Name() string { return "clock" }
func (b *clockBackend) Load(context.Context, string, int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.position, b.paused, b.loaded = 0, false, true
	return nil
}
func (b *clockBackend) Pause(v bool) error { b.mu.Lock(); b.paused = v; b.mu.Unlock(); return nil }
func (*clockBackend) Volume(int) error     { return nil }
func (b *clockBackend) Seek(v float64) error {
	b.mu.Lock()
	b.position = v
	b.seeks = append(b.seeks, v)
	b.mu.Unlock()
	return nil
}
func (b *clockBackend) Snapshot() (audio.Snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return audio.Snapshot{Position: b.position, Duration: b.duration, Paused: b.paused}, nil
}
func (b *clockBackend) Stop() error  { b.mu.Lock(); b.loaded = false; b.mu.Unlock(); return nil }
func (b *clockBackend) Close() error { return b.Stop() }
func (b *clockBackend) play(seconds float64) {
	b.mu.Lock()
	if b.loaded && !b.paused {
		b.position += seconds
	}
	b.mu.Unlock()
}
func (b *clockBackend) seekLog() []float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]float64(nil), b.seeks...)
}

const (
	resumeASIN  = "B0RESUME01"
	resumeASIN2 = "B0RESUME02"
)

type audibleResumeFixture struct {
	api      *API
	backend  *clockBackend
	dir      string
	backoff  audiblePushBackoff
	failures *int // CDN answers this many requests with HTTP 503
}

// newAudibleResumeFixture builds an API with an in-memory store, Audible
// enabled and a fake helper. remoteMS is what "playback" reports as
// Audible's last_position_heard.
func newAudibleResumeFixture(t *testing.T, remoteMS int64) *audibleResumeFixture {
	t.Helper()
	return newAudibleResumeFixtureWithBook(t, remoteMS, 600, 60) // 10 h
}

// newAudibleResumeFixtureWithBook serves a synthetic book of segments ×
// seconds through the real timestamp bridge.
func newAudibleResumeFixtureWithBook(t *testing.T, remoteMS int64, segments int, seconds float64) *audibleResumeFixture {
	t.Helper()
	playlistURL, failures := syntheticAudibleCDN(t, segments, seconds)
	restoreNet := networkState
	networkState = func() (bool, string) { return true, "eth0" }
	t.Cleanup(func() { networkState = restoreNet })
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}
	cfg.Providers.Audible.Enabled = true
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"auth.json", "auth.key", "helper.py"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f := &audibleResumeFixture{dir: dir, failures: failures}
	if err := os.WriteFile(filepath.Join(dir, "stream"), []byte(playlistURL), 0600); err != nil {
		t.Fatal(err)
	}
	f.setRemote(t, remoteMS)
	// Fake helper: "playback" reports the remote position from a file;
	// "position" records the push, or fails while the "offline" file exists.
	script := `#!/bin/sh
d='` + dir + `'
for last; do :; done
case "$*" in
  *" playback "*) printf '{"playable":true,"stream_url":"%s","position_ms":%s}\n' "$(cat "$d/stream")" "$(cat "$d/remote")" ;;
  *" position "*)
    if [ -e "$d/offline" ]; then echo '{"error":"network unreachable"}' >&2; exit 1; fi
    echo "$last" >> "$d/pushes.log"; echo '{"ok":true}' ;;
  *) echo '{"connected":true,"items":[]}' ;;
esac
`
	python := filepath.Join(dir, "fake-python")
	if err := os.WriteFile(python, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.backend = &clockBackend{duration: float64(segments) * seconds}
	player, err := core.New(&library.Library{}, f.backend, 60)
	if err != nil {
		t.Fatal(err)
	}
	player.SetProgressRepository(db)
	t.Cleanup(func() { player.Close() })
	f.api = &API{Store: db, Player: player, AudiblePythonPath: python, AudibleHelperPath: filepath.Join(dir, "helper.py"), AudibleStateDir: dir}
	f.api.audibleHLSBridge = newAudibleHLSBridge("http://127.0.0.1:1/api/audible/hls/", http.DefaultClient)
	f.api.audibleLibrary = []audibleSyncItem{
		{ASIN: resumeASIN, Title: "Erstes Hörbuch", RuntimeMinutes: 600},
		{ASIN: resumeASIN2, Title: "Zweites Hörbuch", RuntimeMinutes: 600},
	}
	return f
}

func (f *audibleResumeFixture) setRemote(t *testing.T, ms int64) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "remote"), []byte(strconv.FormatInt(ms, 10)), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f *audibleResumeFixture) setOffline(t *testing.T, offline bool) {
	t.Helper()
	path := filepath.Join(f.dir, "offline")
	if offline {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	_ = os.Remove(path)
}

func (f *audibleResumeFixture) pushes() []int64 {
	raw, _ := os.ReadFile(filepath.Join(f.dir, "pushes.log"))
	var out []int64
	for _, field := range strings.Fields(string(raw)) {
		n, _ := strconv.ParseInt(field, 10, 64)
		out = append(out, n)
	}
	return out
}

// pushRound runs one round of the 5 s push loop.
func (f *audibleResumeFixture) pushRound() {
	f.api.pushPendingAudiblePositions(context.Background(), &f.backoff, false)
}

func (f *audibleResumeFixture) saveLocal(t *testing.T, asin string, positionMS int64) {
	t.Helper()
	if err := f.api.Store.SaveProgress(store.Progress{Provider: "audible", MediaID: asin, ContextID: asin, PositionMS: positionMS, DurationMS: 36_000_000, Title: "Hörbuch"}); err != nil {
		t.Fatal(err)
	}
}

func (f *audibleResumeFixture) local(t *testing.T, asin string) int64 {
	t.Helper()
	p, found, err := f.api.Store.LoadProgress("audible", "", asin)
	if err != nil || !found {
		t.Fatalf("local checkpoint of %s missing: found=%t err=%v", asin, found, err)
	}
	return p.PositionMS
}

func (f *audibleResumeFixture) cloud(t *testing.T, asin string) int64 {
	t.Helper()
	ms, found, err := f.api.Store.AudibleCloudPosition(asin)
	if err != nil || !found {
		t.Fatalf("cloud position of %s unknown: found=%t err=%v", asin, found, err)
	}
	return ms
}

func (f *audibleResumeFixture) command(t *testing.T, action string, value float64) {
	t.Helper()
	f.api.Player.Tick()
	if err := f.api.Player.Execute(core.Command{Action: action, Value: value}); err != nil {
		t.Fatal(err)
	}
}

func (f *audibleResumeFixture) startBook(t *testing.T, asin string) {
	t.Helper()
	if err := f.api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Provider: "audible", Type: "audible-book", ID: asin}); err != nil {
		t.Fatal(err)
	}
}

// FINDING-001 regression: book at 1:00:00 locally and in Audible; a plain
// library/category start resumes and never pushes or saves a smaller value.
func TestAudibleCategoryStartResumesAndKeepsPosition(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	if err := f.api.Store.SetAudibleCloudPosition(resumeASIN, 3_600_000); err != nil {
		t.Fatal(err)
	}
	f.startBook(t, resumeASIN)
	if seeks := f.backend.seekLog(); len(seeks) != 1 || seeks[0] != 3_600 {
		t.Fatalf("category start did not resume at 1:00:00: seeks=%v", seeks)
	}
	f.pushRound() // nothing new yet
	f.backend.play(6)
	f.command(t, "pause", 0)
	f.pushRound()
	if got := f.local(t, resumeASIN); got != 3_606_000 {
		t.Fatalf("local checkpoint = %d, want 3606000", got)
	}
	pushes := f.pushes()
	if len(pushes) != 1 || pushes[0] != 3_606_000 {
		t.Fatalf("Audible pushes = %v, want [3606000]", pushes)
	}
	for _, p := range pushes {
		if p < 3_600_000 {
			t.Fatalf("Audible position overwritten with %d ms", p)
		}
	}
}

// The default RFID card (no double-scan option) resumes the same way.
func TestAudibleRFIDCardResumes(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	if _, err := f.api.Store.CreateRFIDBinding("", "AABBCCDD", "audible-book", resumeASIN); err != nil {
		t.Fatal(err)
	}
	f.api.handleRFIDTag(rfid.TagEvent{TagUID: "AABBCCDD"})
	if seeks := f.backend.seekLog(); len(seeks) != 1 || seeks[0] != 3_600 {
		t.Fatalf("RFID start did not resume: seeks=%v status=%+v", seeks, f.api.Player.Status())
	}
}

// "Zuletzt gehört" resumes once, at the checkpoint, without a second seek.
func TestAudibleRecentlyPlayedResume(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	if _, _, err := f.api.executeResume(context.Background(), ResumeTarget{Provider: "audible", MediaID: resumeASIN, ContextID: resumeASIN, PositionMS: 3_600_000}); err != nil {
		t.Fatal(err)
	}
	if seeks := f.backend.seekLog(); len(seeks) != 1 || seeks[0] != 3_600 {
		t.Fatalf("resume seeks = %v, want exactly [3600]", seeks)
	}
}

// The explicit "from the beginning" resets the position, also in Audible.
func TestAudibleExplicitRestartStartsAtZero(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	if err := f.api.Store.SetAudibleCloudPosition(resumeASIN, 3_600_000); err != nil {
		t.Fatal(err)
	}
	if err := f.api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Provider: "audible", Type: "audible-book", ID: resumeASIN, Restart: true}); err != nil {
		t.Fatal(err)
	}
	if seeks := f.backend.seekLog(); len(seeks) != 0 {
		t.Fatalf("restart seeked: %v", seeks)
	}
	if got := f.local(t, resumeASIN); got != 0 {
		t.Fatalf("restart kept the old checkpoint: %d", got)
	}
	f.backend.play(10)
	f.command(t, "pause", 0)
	f.pushRound()
	if pushes := f.pushes(); len(pushes) != 1 || pushes[0] != 10_000 {
		t.Fatalf("restart did not reach Audible: pushes=%v", pushes)
	}
}

// A deliberate rewind is saved and pushed although the value is smaller.
func TestAudibleDeliberateRewindIsPushed(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	if err := f.api.Store.SetAudibleCloudPosition(resumeASIN, 3_600_000); err != nil {
		t.Fatal(err)
	}
	f.startBook(t, resumeASIN)
	f.command(t, "seek", 600)
	f.pushRound()
	if got := f.local(t, resumeASIN); got != 600_000 {
		t.Fatalf("rewind not saved: %d", got)
	}
	if pushes := f.pushes(); len(pushes) != 1 || pushes[0] != 600_000 {
		t.Fatalf("rewind not pushed: %v", pushes)
	}
}

// While a book plays, Audible is updated about every 30 s, not every round.
func TestAudiblePlayingPushIsThrottled(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	f.startBook(t, resumeASIN)
	for i := 0; i < 2; i++ { // 2 × 12 s of playback, checkpoint saved each time
		f.backend.play(12)
		f.api.Player.Tick()
		if err := f.api.Player.SaveCheckpoint(); err != nil {
			t.Fatal(err)
		}
		f.pushRound()
	}
	if pushes := f.pushes(); len(pushes) != 0 {
		t.Fatalf("pushed before 30 s of listening: %v", pushes)
	}
	f.backend.play(12)
	f.api.Player.Tick()
	if err := f.api.Player.SaveCheckpoint(); err != nil {
		t.Fatal(err)
	}
	f.pushRound()
	if pushes := f.pushes(); len(pushes) != 1 || pushes[0] != 3_636_000 {
		t.Fatalf("pushes = %v, want [3636000]", pushes)
	}
}

// FINDING-003: switching from book A to B pushes A's final position.
func TestAudibleBookSwitchPushesFinalPosition(t *testing.T) {
	f := newAudibleResumeFixture(t, 600_000)
	f.saveLocal(t, resumeASIN, 600_000)
	f.startBook(t, resumeASIN)
	f.backend.play(25) // below the 30 s playing threshold
	f.api.Player.Tick()
	f.pushRound()
	if pushes := f.pushes(); len(pushes) != 0 {
		t.Fatalf("unexpected early push: %v", pushes)
	}
	f.startBook(t, resumeASIN2)
	f.pushRound()
	if got := f.local(t, resumeASIN); got != 625_000 {
		t.Fatalf("A's local final checkpoint = %d, want 625000", got)
	}
	if pushes := f.pushes(); len(pushes) != 1 || pushes[0] != 625_000 {
		t.Fatalf("A's final position did not reach Audible: pushes=%v", pushes)
	}
}

// FINDING-003: shutdown saves and pushes the last position at once.
func TestAudibleShutdownFlushesPosition(t *testing.T) {
	f := newAudibleResumeFixture(t, 600_000)
	f.saveLocal(t, resumeASIN, 600_000)
	f.startBook(t, resumeASIN)
	f.backend.play(12)
	f.api.Player.Tick()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f.api.FlushAudiblePositions(ctx)
	if pushes := f.pushes(); len(pushes) != 1 || pushes[0] != 612_000 {
		t.Fatalf("shutdown pushes = %v, want [612000]", pushes)
	}
}

// Offline: the position stays pending (also across a restart, it lives in
// the database), nothing is lost, and it is pushed once Audible is back.
func TestAudibleOfflinePositionIsPushedLater(t *testing.T) {
	f := newAudibleResumeFixture(t, 600_000)
	f.saveLocal(t, resumeASIN, 600_000)
	f.startBook(t, resumeASIN)
	f.backend.play(40)
	f.command(t, "pause", 0)
	f.setOffline(t, true)
	f.pushRound()
	if f.backoff.delay != audiblePushRetryMin {
		t.Fatalf("failed push did not back off: %+v", f.backoff)
	}
	if got := f.local(t, resumeASIN); got != 640_000 {
		t.Fatalf("local progress lost while offline: %d", got)
	}
	pending, err := f.api.Store.PendingAudiblePositions(10)
	if err != nil || len(pending) != 1 || pending[0].LocalMS != 640_000 {
		t.Fatalf("pending = %+v, err=%v", pending, err)
	}
	// No interface: no helper start at all.
	networkState = func() (bool, string) { return false, "" }
	f.backoff = audiblePushBackoff{}
	f.setOffline(t, false)
	f.pushRound()
	if pushes := f.pushes(); len(pushes) != 0 {
		t.Fatalf("pushed without network: %v", pushes)
	}
	networkState = func() (bool, string) { return true, "eth0" }
	f.pushRound()
	if pushes := f.pushes(); len(pushes) != 1 || pushes[0] != 640_000 {
		t.Fatalf("pending position not caught up: %v", pushes)
	}
	if got := f.cloud(t, resumeASIN); got != 640_000 {
		t.Fatalf("cloud bookkeeping = %d", got)
	}
}

// Another device moved further while the box was clean: the box follows.
func TestAudibleStartFollowsNewerCloudPosition(t *testing.T) {
	f := newAudibleResumeFixture(t, 5_400_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	if err := f.api.Store.SetAudibleCloudPosition(resumeASIN, 3_600_000); err != nil {
		t.Fatal(err)
	}
	f.startBook(t, resumeASIN)
	if seeks := f.backend.seekLog(); len(seeks) != 1 || seeks[0] != 5_400 {
		t.Fatalf("seeks = %v, want [5400]", seeks)
	}
}

// Unsynced local listening (e.g. offline) wins over the older cloud value.
func TestAudibleStartKeepsUnsyncedLocalPosition(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_700_000)
	if err := f.api.Store.SetAudibleCloudPosition(resumeASIN, 3_600_000); err != nil {
		t.Fatal(err)
	}
	f.startBook(t, resumeASIN)
	if seeks := f.backend.seekLog(); len(seeks) != 1 || seeks[0] != 3_700 {
		t.Fatalf("seeks = %v, want [3700]", seeks)
	}
}

func TestChooseAudibleStart(t *testing.T) {
	local := func(ms int64) store.Progress { return store.Progress{PositionMS: ms, DurationMS: 36_000_000} }
	cases := []struct {
		name        string
		local       store.Progress
		localFound  bool
		cloud       int64
		cloudKnown  bool
		remote      int64
		remoteFresh bool
		want        int64
		reason      string
	}{
		{"nothing known", store.Progress{}, false, 0, false, 0, true, 0, "beginning"},
		{"local only", local(3_600_000), true, 0, false, 0, true, 3_600_000, "local"},
		{"cloud only", store.Progress{}, false, 0, false, 3_600_000, true, 3_600_000, "cloud"},
		{"clean local, cloud moved on another device", local(3_600_000), true, 3_600_000, true, 5_400_000, true, 5_400_000, "cloud-newer"},
		{"clean local, cloud rewound on another device", local(3_600_000), true, 3_600_000, true, 600_000, true, 600_000, "cloud-newer"},
		{"unsynced local wins over unchanged cloud", local(3_700_000), true, 3_600_000, true, 3_600_000, true, 3_700_000, "local-unsynced"},
		{"unsynced local rewind survives", local(600_000), true, 3_600_000, true, 3_600_000, true, 600_000, "local-unsynced"},
		{"conflict: further position wins (cloud)", local(3_700_000), true, 3_600_000, true, 5_400_000, true, 5_400_000, "conflict-cloud-further"},
		{"conflict: further position wins (local)", local(5_400_000), true, 3_600_000, true, 3_700_000, true, 5_400_000, "local-unsynced"},
		{"stale remote (sync raced the license) is ignored", local(3_600_000), true, 3_600_000, true, 600_000, false, 3_600_000, "local"},
		{"finished locally starts over", store.Progress{PositionMS: 36_000_000, DurationMS: 36_000_000, Completed: true}, true, 36_000_000, true, 36_000_000, true, 0, "finished"},
		{"remote in the last seconds counts as finished", store.Progress{}, false, 0, false, 35_999_000, true, 0, "beginning"},
		{"unknown remote (0) never discards local", local(3_600_000), true, 3_600_000, true, 0, true, 3_600_000, "local"},
		{"too short to resume", local(4_000), true, 0, false, 3_000, true, 0, "beginning"},
	}
	for _, tc := range cases {
		got := chooseAudibleStart(tc.local, tc.localFound, tc.cloud, tc.cloudKnown, tc.remote, tc.remoteFresh, 36_000_000)
		if got.StartMS != tc.want || got.Reason != tc.reason {
			t.Errorf("%s: got %d (%s), want %d (%s)", tc.name, got.StartMS, got.Reason, tc.want, tc.reason)
		}
	}
}

// FINDING-004: the import decides without wall clocks once cloud knowledge
// exists, and never touches the book that is playing.
func TestImportAudibleProgressUsesSyncStateInsteadOfClocks(t *testing.T) {
	f := newAudibleResumeFixture(t, 0)
	future := time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-365 * 24 * time.Hour).UTC().Format(time.RFC3339)
	type book struct {
		asin             string
		local, cloud     int64
		remote           int64
		remoteUpdated    string
		want, wantCloud  int64
		localFound, know bool
	}
	books := []book{
		// Clean local, another device rewound: taken although Audible's
		// timestamp is a year "older" than the local clock.
		{asin: "CLEAN", local: 3_600_000, cloud: 3_600_000, remote: 600_000, remoteUpdated: past, want: 600_000, wantCloud: 600_000, localFound: true, know: true},
		// Unsynced local survives a remote timestamp a year "newer".
		{asin: "UNSYNCED", local: 3_700_000, cloud: 3_600_000, remote: 3_600_000, remoteUpdated: future, want: 3_700_000, wantCloud: 3_600_000, localFound: true, know: true},
		// Both changed: the further position wins.
		{asin: "CONFLICT", local: 3_700_000, cloud: 3_600_000, remote: 5_400_000, remoteUpdated: past, want: 5_400_000, wantCloud: 5_400_000, localFound: true, know: true},
		// No cloud knowledge yet (first sync after the upgrade): the old
		// timestamp rule decides once; the cloud value is recorded.
		{asin: "LEGACY", local: 3_700_000, remote: 3_600_000, remoteUpdated: past, want: 3_700_000, wantCloud: 3_600_000, localFound: true},
	}
	var items []map[string]any
	for _, b := range books {
		if b.localFound {
			f.saveLocal(t, b.asin, b.local)
		}
		if b.know {
			if err := f.api.Store.SetAudibleCloudPosition(b.asin, b.cloud); err != nil {
				t.Fatal(err)
			}
		}
		items = append(items, map[string]any{"asin": b.asin, "title": b.asin, "runtime_minutes": 600, "position_ms": b.remote, "last_updated": b.remoteUpdated})
	}
	if _, err := f.api.importAudibleProgress(map[string]any{"connected": true, "items": items}); err != nil {
		t.Fatal(err)
	}
	for _, b := range books {
		if got := f.local(t, b.asin); got != b.want {
			t.Errorf("%s: local = %d, want %d", b.asin, got, b.want)
		}
		if got := f.cloud(t, b.asin); got != b.wantCloud {
			t.Errorf("%s: cloud = %d, want %d", b.asin, got, b.wantCloud)
		}
	}
	pending, err := f.api.Store.PendingAudiblePositions(10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, p := range pending {
		got[p.ASIN] = p.LocalMS
	}
	if len(got) != 2 || got["UNSYNCED"] != 3_700_000 || got["LEGACY"] != 3_700_000 {
		t.Fatalf("pending after import = %+v, want UNSYNCED and LEGACY", got)
	}
}

func TestImportAudibleProgressSkipsPlayingBook(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	if err := f.api.Store.SetAudibleCloudPosition(resumeASIN, 3_600_000); err != nil {
		t.Fatal(err)
	}
	f.startBook(t, resumeASIN)
	items := []map[string]any{{"asin": resumeASIN, "title": "x", "runtime_minutes": 600, "position_ms": 60_000}}
	if _, err := f.api.importAudibleProgress(map[string]any{"connected": true, "items": items}); err != nil {
		t.Fatal(err)
	}
	if got := f.local(t, resumeASIN); got != 3_600_000 {
		t.Fatalf("import rewound the playing book to %d", got)
	}
}

// FINDING-002: a 40 h book (beyond the 26.5 h timestamp range) resumes in
// its second part at the right absolute position and seeks across parts.
// Part ends are covered in internal/core (TestStreamPartEndContinues).
func TestAudibleLongBookResumesAcrossParts(t *testing.T) {
	f := newAudibleResumeFixtureWithBook(t, 0, 40, 3600)
	f.api.audibleLibrary[0].RuntimeMinutes = 2400
	f.backend.duration = 16 * 3600 // what mpv reports for part 2
	f.saveLocal(t, resumeASIN, 30*3_600_000)
	f.startBook(t, resumeASIN)
	st := f.api.Player.Status()
	if len(st.Queue) != 2 || st.Index != 1 {
		t.Fatalf("queue/index = %d/%d, want 2 parts, second active", len(st.Queue), st.Index)
	}
	if seeks := f.backend.seekLog(); len(seeks) != 1 || seeks[0] != 6*3600 {
		t.Fatalf("backend seeks = %v, want [21600] inside part 2", seeks)
	}
	if st.Position != 30*3600 || st.Duration != 40*3600 {
		t.Fatalf("status position/duration = %v/%v, want absolute 108000/144000", st.Position, st.Duration)
	}
	f.backend.play(10)
	f.command(t, "pause", 0)
	if got := f.local(t, resumeASIN); got != 30*3_600_000+10_000 {
		t.Fatalf("checkpoint = %d, want absolute 108010000", got)
	}
	// Seek back into part 1: part 1 is loaded and seeked inside.
	f.command(t, "seek", 3600)
	st = f.api.Player.Status()
	if st.Index != 0 || st.Position != 3600 || st.State != "paused" {
		t.Fatalf("after cross-part seek: index=%d position=%v state=%s", st.Index, st.Position, st.State)
	}
	if seeks := f.backend.seekLog(); seeks[len(seeks)-1] != 3600 {
		t.Fatalf("backend seeks = %v", seeks)
	}
	if got := f.local(t, resumeASIN); got != 3_600_000 {
		t.Fatalf("deliberate seek not saved: %d", got)
	}
}

// A short network hiccup during stream setup is retried; a lasting outage
// ends in a clear error and leaves the checkpoint alone (no silent direct
// stream that would end at once).
func TestAudibleStreamSetupRetriesThenReports(t *testing.T) {
	f := newAudibleResumeFixture(t, 3_600_000)
	f.saveLocal(t, resumeASIN, 3_600_000)
	*f.failures = 1
	f.startBook(t, resumeASIN)
	if seeks := f.backend.seekLog(); len(seeks) != 1 || seeks[0] != 3_600 {
		t.Fatalf("retry did not resume: seeks=%v", seeks)
	}
	f.command(t, "stop", 0)

	*f.failures = 100
	err := f.api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Provider: "audible", Type: "audible-book", ID: resumeASIN2})
	if err == nil || !strings.Contains(err.Error(), "nicht erreichbar") {
		t.Fatalf("lasting outage: err=%v", err)
	}
	if got := f.local(t, resumeASIN); got != 3_600_000 {
		t.Fatalf("checkpoint changed by a failed start: %d", got)
	}
}

// FINDING-008b: the sync loop lists the library rarely, fetches positions in
// between and does nothing in standby or during a backoff.
func TestAudibleSyncDue(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name                     string
		lastLibrary, lastPos     time.Time
		retryAt                  time.Time
		ready, standby           bool
		wantLibrary, wantPosSync bool
	}{
		{"first run", time.Time{}, time.Time{}, time.Time{}, false, false, true, false},
		{"not ready yet", now.Add(-time.Minute), now.Add(-time.Minute), time.Time{}, false, false, true, false},
		{"fresh: nothing", now.Add(-time.Minute), now.Add(-time.Minute), time.Time{}, true, false, false, false},
		{"positions due", now.Add(-time.Hour), now.Add(-audiblePositionSyncInterval), time.Time{}, true, false, false, true},
		{"library due", now.Add(-audibleLibrarySyncInterval), now.Add(-time.Minute), time.Time{}, true, false, true, false},
		{"standby: nothing", time.Time{}, time.Time{}, time.Time{}, false, true, false, false},
		{"backoff: nothing", time.Time{}, time.Time{}, now.Add(time.Minute), false, false, false, false},
	}
	for _, tc := range cases {
		library, positions := audibleSyncDue(now, tc.lastLibrary, tc.lastPos, tc.retryAt, tc.ready, tc.standby)
		if library != tc.wantLibrary || positions != tc.wantPosSync {
			t.Errorf("%s: library=%t positions=%t", tc.name, library, positions)
		}
	}
	// A day in idle: 2 library listings and 46 position syncs instead of
	// 960 full syncs every 90 s.
	day := 24 * time.Hour
	if libraries, syncs := int(day/audibleLibrarySyncInterval), int(day/audiblePositionSyncInterval); libraries > 2 || syncs > 48 {
		t.Fatalf("schedule too busy: %d library listings, %d position syncs per day", libraries, syncs)
	}
}

// The position sync asks only for the books the box shows and keeps the
// library's metadata (title, runtime) when it imports.
func TestAudiblePositionSyncImportsRelevantBooks(t *testing.T) {
	f := newAudibleResumeFixture(t, 0)
	script := `#!/bin/sh
d='` + f.dir + `'
echo "$*" >> "$d/calls.log"
case "$*" in
  *" positions "*) printf '{"connected":true,"items":[{"asin":"%s","position_ms":5400000,"last_updated":"2026-11-11T10:00:00Z"}]}\n' '` + resumeASIN + `' ;;
  *) echo '{"connected":true,"items":[]}' ;;
esac
`
	if err := os.WriteFile(f.api.AudiblePythonPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.saveLocal(t, resumeASIN, 3_600_000)
	if err := f.api.Store.SetAudibleCloudPosition(resumeASIN, 3_600_000); err != nil {
		t.Fatal(err)
	}
	f.saveLocal(t, "bad-asin!", 60_000) // never passed to the helper
	if got := f.api.audibleRelevantASINs(); len(got) != 1 || got[0] != resumeASIN {
		t.Fatalf("relevant ASINs = %v", got)
	}
	imported, err := f.api.syncAudiblePositions(context.Background())
	if err != nil || imported != 1 {
		t.Fatalf("imported=%d err=%v", imported, err)
	}
	p, _, _ := f.api.Store.LoadProgress("audible", "", resumeASIN)
	if p.PositionMS != 5_400_000 || p.Title != "Erstes Hörbuch" || p.DurationMS != 36_000_000 {
		t.Fatalf("imported progress = %+v", p)
	}
	calls, _ := os.ReadFile(filepath.Join(f.dir, "calls.log"))
	if strings.Contains(string(calls), " sync ") || !strings.Contains(string(calls), "positions "+resumeASIN) {
		t.Fatalf("helper calls: %s", calls)
	}
}
