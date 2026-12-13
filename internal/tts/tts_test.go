package tts

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/store"
)

type fakeEngine struct {
	calls int32
	delay time.Duration
	fail  bool
}

func (e *fakeEngine) Name() string    { return "fake" }
func (e *fakeEngine) Version() string { return "1.0" }
func (e *fakeEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text string, outPath string, backgroundCPUPercent int) error {
	atomic.AddInt32(&e.calls, 1)
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	if e.fail {
		return context.DeadlineExceeded
	}
	return os.WriteFile(outPath, []byte("wav:"+text), 0600)
}

type mapSystemTexts map[string]map[string]string

func (m mapSystemTexts) ForLanguage(lang string) map[string]string { return m[lang] }

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustUpsertVoice(t *testing.T, s *store.Store, id, language string) {
	t.Helper()
	if err := s.UpsertTTSVoice(store.TTSVoice{
		ID: id, Engine: "fake", Language: language, VoiceFamily: "test", Quality: "medium",
		DisplayName: id, ModelPath: "/models/" + id + ".onnx", ConfigPath: "/models/" + id + ".onnx.json",
		License: "CC0", SourceURL: "https://example.invalid", Available: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestSwitchLanguageBuildsAndActivatesGeneration(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{}
	texts := mapSystemTexts{"de-DE": {"welcome": "Willkommen", "menu": "Menü"}}
	m := NewManager(s, engine, t.TempDir(), texts, nil)
	m.Start()
	defer m.Stop()

	gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}

	waitUntil(t, 2*time.Second, func() bool {
		g, _, err := s.GetTTSGeneration(gen.ID)
		return err == nil && g.Status == store.GenerationActive
	})
	if atomic.LoadInt32(&engine.calls) != 2 {
		t.Fatalf("expected 2 system text jobs rendered, got %d", engine.calls)
	}
}

func TestEnsureTextCacheHitAfterBuild(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()

	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.EnsureText(ctx, "category", "books", "Hörbücher", PriorityHigh); err != nil {
		t.Fatalf("first EnsureText (cache miss -> render) failed: %v", err)
	}
	if atomic.LoadInt32(&engine.calls) != 1 {
		t.Fatalf("expected exactly one render call, got %d", engine.calls)
	}

	// Second call for the same text must be an immediate cache hit: no new render.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if err := m.EnsureText(ctx2, "category", "books", "Hörbücher", PriorityHigh); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&engine.calls) != 1 {
		t.Fatalf("expected cache hit to avoid a second render, got %d calls", engine.calls)
	}
}

func TestEnsureTextNormalPriorityDoesNotBlock(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{delay: 200 * time.Millisecond}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()

	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.EnsureText(ctx, "category", "books", "Hörbücher (normal)", PriorityNormal); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("NORMAL priority EnsureText must return immediately without waiting for render, took %v", elapsed)
	}
}

func TestLanguageSwitchMarksPreviousGenerationStaleAndPurgesIt(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	mustUpsertVoice(t, s, "nl-voice", "nl-NL")
	engine := &fakeEngine{}
	root := t.TempDir()
	m := NewManager(s, engine, root, mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()

	gen1, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		g, _, err := s.GetTTSGeneration(gen1.ID)
		return err == nil && g.Status == store.GenerationActive
	})
	dir1 := m.generationDir(gen1.ID)
	if _, err := os.Stat(dir1); err != nil {
		t.Fatalf("expected generation directory to exist: %v", err)
	}

	gen2, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "nl-NL", VoiceID: "nl-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}
	if gen2.ID == gen1.ID {
		t.Fatal("expected a new generation id")
	}

	waitUntil(t, 3*time.Second, func() bool {
		_, ok, err := s.GetTTSGeneration(gen1.ID)
		return err == nil && !ok
	})
	if _, err := os.Stat(dir1); !os.IsNotExist(err) {
		t.Fatalf("expected old generation directory removed, stat err=%v", err)
	}
}

func TestRecoverRequeuesRunningJobsAndCleansOrphans(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	gen, err := s.SwitchTTSGeneration("de-DE", "de-voice", "fake", "1.0", "{}", 30, []store.TTSJobSeed{
		{Priority: store.JobPriorityHigh, SourceType: "system", NormalizedText: "x", TextHash: "h1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.DequeueNextTTSJob(gen.ID); err != nil {
		t.Fatal(err)
	}
	m := NewManager(s, &fakeEngine{}, t.TempDir(), mapSystemTexts{}, nil)
	if err := m.Recover(); err != nil {
		t.Fatal(err)
	}
	counts, err := s.CountTTSJobs(gen.ID)
	if err != nil || counts.HighRunning != 0 || counts.HighPending != 1 {
		t.Fatalf("expected running job requeued by Recover: %#v err=%v", counts, err)
	}
}

func TestStartStopIsIdempotentAndSafeUnderConcurrentToggling(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	m := NewManager(s, &fakeEngine{}, t.TempDir(), mapSystemTexts{}, nil)
	if m.Running() {
		t.Fatal("must not be running before Start")
	}
	m.Start()
	m.Start() // second call must be a harmless no-op, not a second goroutine
	if !m.Running() {
		t.Fatal("expected Running() true after Start")
	}
	m.Stop()
	if m.Running() {
		t.Fatal("expected Running() false after Stop")
	}
	m.Stop() // must not panic/block on an already-stopped manager
	m.Start()
	m.Stop()
}

// TestStopReturnsPromptlyDuringALargeBacklog is a regression test for a
// real bug found while adding the NAV10 §6 fairness test above: runWorker's
// "keep draining without waiting" fast path (processed==true) used to loop
// straight back into processOneJob() without ever reaching the
// stopWork-checking select further down, so Stop() could block for as long
// as the ENTIRE remaining queue took to render -- with hundreds of
// LOW-priority Spotify album titles queued (prefetchArtistAlbums), that is
// minutes, not the single already-in-flight job a graceful shutdown should
// actually have to wait for.
func TestStopReturnsPromptlyDuringALargeBacklog(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{delay: 150 * time.Millisecond}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if err := s.EnqueueTTSJob(gen.ID, store.TTSJobSeed{
			Priority: string(PriorityLow), SourceType: "spotify-browse-album",
			SourceRef: "album", NormalizedText: "Album " + string(rune('A'+i%26)) + string(rune('0'+i/26)),
			TextHash: "hash-" + string(rune('a'+i%26)) + string(rune('0'+i/26)),
		}); err != nil {
			t.Fatal(err)
		}
	}
	m.Start()
	// Let the worker get into the middle of the backlog before stopping --
	// 100 jobs * 150ms would be 15s if Stop() had to wait for all of them.
	time.Sleep(50 * time.Millisecond)

	stopped := make(chan struct{})
	go func() {
		m.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() did not return promptly -- it appears to be draining the entire backlog instead of stopping after the in-flight job")
	}
}

func TestLastErrorReportsWorkerFailures(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	m := NewManager(s, &fakeEngine{fail: true}, t.TempDir(), mapSystemTexts{"de-DE": {"x": "Text"}}, nil)
	if m.LastError() != "" {
		t.Fatal("expected no error before anything ran")
	}
	m.Start()
	defer m.Stop()
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool { return m.LastError() != "" })
}

func TestCacheStatsCountsRenderedFiles(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	m := NewManager(s, &fakeEngine{}, t.TempDir(), mapSystemTexts{"de-DE": {"a": "Eins", "b": "Zwei"}}, nil)
	m.Start()
	defer m.Stop()
	gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		g, _, err := s.GetTTSGeneration(gen.ID)
		return err == nil && g.Status == store.GenerationActive
	})
	count, size, err := m.CacheStats(gen.ID)
	if err != nil || count != 2 || size <= 0 {
		t.Fatalf("expected 2 cached files with non-zero size, got count=%d size=%d err=%v", count, size, err)
	}
	if count, _, err := m.CacheStats(gen.ID + 999); err != nil || count != 0 {
		t.Fatalf("expected zero stats for a non-existent generation directory: count=%d err=%v", count, err)
	}
}

func TestRenderTestClipDoesNotTouchProductionCacheOrQueue(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}
	gen, _, err := s.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	voice, _, err := s.GetTTSVoice("de-voice")
	if err != nil {
		t.Fatal(err)
	}
	path, cleanup, err := m.RenderTestClip(context.Background(), voice, "Hallo! Ich bin deine MuPiBox.")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected test clip file to exist: %v", err)
	}
	counts, err := s.CountTTSJobs(gen.ID)
	if err != nil || counts.Done != 0 {
		t.Fatalf("test clip must not create a production job: %#v err=%v", counts, err)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected cleanup to remove the test clip, stat err=%v", err)
	}
}

func TestResolveSpeechReturnsPlayablePathAfterCacheMiss(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	m := NewManager(s, &fakeEngine{}, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}
	// Generous margin: this only needs to prove ResolveSpeech eventually
	// resolves a cache miss, not how fast; a tight bound flakes under CPU
	// contention (e.g. the whole suite running under -race on 2 cores).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	path, err := m.ResolveSpeech(ctx, "category", "books", "Hörbücher")
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("expected the resolved path to exist: %v", statErr)
	}
}

func TestResolveSpeechFailsWithoutConfiguredTTS(t *testing.T) {
	s := newTestStore(t)
	m := NewManager(s, &fakeEngine{}, t.TempDir(), mapSystemTexts{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := m.ResolveSpeech(ctx, "category", "books", "Hörbücher"); err == nil {
		t.Fatal("expected an error when no generation is configured")
	}
}

func TestConcurrentEnsureTextCallsForSameTextShareOneRender(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{delay: 100 * time.Millisecond}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()
	if _, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			errs[i] = m.EnsureText(ctx, "category", "same", "Gleicher Text", PriorityHigh)
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if atomic.LoadInt32(&engine.calls) != 1 {
		t.Fatalf("expected a single render for the shared text hash, got %d", engine.calls)
	}
}

// TestHighPriorityJobIsServicedBeforeManyQueuedLowJobs is the NAV10
// acceptance §6 regression test: a large background LOW queue (hundreds of
// Spotify album titles, see prefetchArtistAlbums) must never make an
// interactive HIGH request (a battery/clock tap) wait behind more than the
// one job that is already in flight when it arrives -- not behind the rest
// of the LOW backlog. DequeueNextTTSJob orders HIGH before NORMAL before
// LOW for whichever job is picked *next*; this test pins that behaviour
// against a regression with a queue depth (300) matching the LEGO Ninjago
// scale the acceptance report described.
func TestHighPriorityJobIsServicedBeforeManyQueuedLowJobs(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	// One in-flight job is unavoidable (Piper cannot render two things at
	// once on Pi 3) -- the delay here models that single-job worst case,
	// not queue depth, and lets the test assert the HIGH job below starts
	// before this first job's delay elapses.
	engine := &fakeEngine{delay: 150 * time.Millisecond}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}
	// Enqueue the large LOW backlog and let processOneJob() pick up the
	// first one before the worker is even started, so it is genuinely
	// in-flight (not just queued) once the HIGH job below arrives.
	for i := 0; i < 300; i++ {
		if err := s.EnqueueTTSJob(gen.ID, store.TTSJobSeed{
			Priority: string(PriorityLow), SourceType: "spotify-browse-album",
			SourceRef: "album", NormalizedText: "Album Titel " + string(rune('A'+i%26)) + string(rune('0'+i/26)),
			TextHash: "low-hash-" + string(rune('a'+i%26)) + string(rune('0'+i/26)),
		}); err != nil {
			t.Fatal(err)
		}
	}
	m.Start()
	defer m.Stop()
	// Give the worker a moment to pick up and start the first (LOW) job
	// before the HIGH request arrives, so this genuinely exercises "HIGH
	// arrives while a LOW job is already rendering", not just "HIGH is
	// enqueued before the worker ever looked at the queue".
	time.Sleep(20 * time.Millisecond)

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := m.EnsureText(ctx, "system", "battery-level", "Der Akku ist zu fünfzig Prozent geladen.", PriorityHigh); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	// Bound generous enough to absorb one in-flight LOW job's delay plus
	// the HIGH job's own render, but far below what 300 sequential LOW
	// renders at the same delay would take (300*150ms = 45s) -- this is
	// exactly the distinction the acceptance report cared about: bounded
	// by one job, not by queue depth.
	if elapsed > 2*time.Second {
		t.Fatalf("HIGH priority job took %v -- expected it to jump the queue ahead of the LOW backlog, not wait behind it", elapsed)
	}
}

// TestSameTextAlreadyQueuedLowIsPromotedNotDuplicated is the second
// Phase-11 hardware-acceptance regression case: a text already pending at
// LOW priority (e.g. a Spotify album title queued by background prefetch)
// that a user then long-presses (HIGH, via EnsureText/ResolveSpeech) must
// be promoted in place and rendered next -- never enqueued a second time
// (which would mean two renders of the same audio racing, or the HIGH
// caller waiting on a separate, still-LOW-priority duplicate job).
func TestSameTextAlreadyQueuedLowIsPromotedNotDuplicated(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &fakeEngine{delay: 30 * time.Millisecond}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}

	const text = "Roxette"
	normalized := NormalizeForSpeech(text, gen.Language)
	hash := TextHash(engine.Name(), engine.Version(), gen.Language, "de-voice", "{}", normalized)

	// Background prefetch already queued this exact text at LOW priority
	// (mirrors prefetchArtistAlbums's own EnsureText(..., PriorityLow)
	// call for an artist name).
	if err := s.EnqueueTTSJob(gen.ID, store.TTSJobSeed{
		Priority: string(PriorityLow), SourceType: "spotify-item", SourceRef: "artist-roxette",
		NormalizedText: normalized, TextHash: hash,
	}); err != nil {
		t.Fatal(err)
	}
	// A realistic amount of other LOW backlog ahead of it in FIFO order,
	// so a promotion is actually required to jump ahead of them -- without
	// it, this job would otherwise be serviced behind these too.
	for i := 0; i < 50; i++ {
		if err := s.EnqueueTTSJob(gen.ID, store.TTSJobSeed{
			Priority: string(PriorityLow), SourceType: "spotify-item", SourceRef: "filler",
			NormalizedText: "Filler " + string(rune('A'+i)), TextHash: "filler-" + string(rune('a'+i)),
		}); err != nil {
			t.Fatal(err)
		}
	}

	m.Start()
	defer m.Stop()

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// The user long-presses the same "Roxette" text: EnsureText at HIGH
	// priority for the identical normalized text/hash.
	if err := m.EnsureText(ctx, "spotify-item", "artist-roxette", text, PriorityHigh); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("promoted job took %v -- expected it to jump ahead of the 50-job LOW backlog, not wait behind it", elapsed)
	}

	// The promoted job must have left the LOW queue entirely (not sit
	// there as a second, still-pending duplicate row) -- store.EnqueueTTSJob
	// already guarantees at most one row per (generation, text_hash), see
	// store.TestEnqueueTTSJobIsIdempotentAndPromotable, so this is really
	// asserting the promotion+render actually happened, not just that a
	// duplicate row was structurally impossible. Checked as "at most 50"
	// rather than "exactly 50": the background worker keeps draining
	// filler jobs concurrently once it is running, so a few of the 50 may
	// have also completed by the time this check runs -- that is
	// harmless/expected, not the invariant this test cares about (only
	// "the promoted job specifically is no longer stuck in the low
	// queue" is).
	counts, err := s.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if counts.LowPending > 50 {
		t.Fatalf("expected at most the 50 filler jobs left in the low queue (the promoted job must have left it), got low_pending=%d", counts.LowPending)
	}

	// ResolveSpeech's caller-visible contract: the cache file for this
	// exact hash now exists, from exactly the one render EnsureText waited
	// on above.
	cachePath := filepath.Join(m.generationDir(gen.ID), hash+".wav")
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("expected cache file to exist after promoted HIGH render: %v", err)
	}
}

func TestWaitForCacheHitReturnsWhenCompletionPredatesWaiter(t *testing.T) {
	m := NewManager(nil, nil, t.TempDir(), nil, nil)
	const generationID int64 = 42
	const hash = "already-complete"

	if err := os.MkdirAll(m.generationDir(generationID), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.cacheFilePath(generationID, hash), []byte("wav"), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := m.waitForCacheHit(ctx, generationID, hash); err != nil {
		t.Fatalf("completed cache must satisfy waiter without a notify: %v", err)
	}
}
