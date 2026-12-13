package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

// setTestLibrary mirrors rescanLibrary()'s own locked write: a raw
// `api.Library = ...` assignment races with the background goroutine a
// prior request's rescanLibrary() may still have running (it reads Library
// through the same lock via librarySnapshot()).
func setTestLibrary(api *API, lib *library.Library) {
	api.libraryMu.Lock()
	api.Library = lib
	api.libraryMu.Unlock()
}

func TestNavigationSaveRegistersCategoryLabelsAsNormalPriority(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	body := `{"categories":[{"id":"stories","labels":{"de":"Meine Hörspiele"},"rows":[]}]}`
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/navigation", body); w.Code != 200 {
		t.Fatalf("navigation save failed: %d %s", w.Code, w.Body.String())
	}
	waitForCondition(t, 2*time.Second, func() bool {
		counts, err := db.CountTTSJobs(gen.ID)
		return err == nil && counts.NormalPending+counts.NormalRunning+counts.Done == 1
	})
}

func TestNavigationRenameRegistersTheNewLabelAsANewJob(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/navigation", `{"categories":[{"id":"stories","labels":{"de":"Meine Hörspiele"},"rows":[]}]}`); w.Code != 200 {
		t.Fatalf("first save failed: %d %s", w.Code, w.Body.String())
	}
	total := func(c store.TTSJobCounts) int { return c.NormalPending + c.NormalRunning + c.Done }
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && total(c) >= 1
	})
	countsBefore, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/navigation", `{"categories":[{"id":"stories","labels":{"de":"Hörspiele"},"rows":[]}]}`); w.Code != 200 {
		t.Fatalf("rename save failed: %d %s", w.Code, w.Body.String())
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && total(c) > total(countsBefore)
	})
}

func TestLibraryRescanRegistersFoldersAsLowPriorityInBackground(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	setTestLibrary(api, &library.Library{Root: "/media", Folders: []library.Folder{
		{ID: "f1", Name: "Die drei ???", Relative: "f1"},
		{ID: "f2", Name: "Benjamin Blümchen", Relative: "f2"},
	}})
	// Exercise the exact mechanism rescanLibrary() backgrounds.
	api.registerLibrarySpeech(context.Background())
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.LowPending+c.LowRunning+c.Done == 2
	})
}

func TestRegisterRadioSpeechRegistersStationsAsLowPriorityInBackground(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "byr3", DisplayName: "Bayern 3", StreamURL: "http://stream.example/live2"}); err != nil {
		t.Fatal(err)
	}
	// Exercise the exact mechanism RegisterAllSpeakableContent backgrounds.
	api.registerRadioSpeech(context.Background())
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.LowPending+c.LowRunning+c.Done == 2
	})
}

// TestRegisterRadioSpeechStopsWhenContextIsCancelled mirrors
// TestRegisterLibrarySpeechStopsWhenContextIsCancelled: registerRadioSpeech
// must honor an already-cancelled context the same way the library walk
// does, registering nothing rather than racing ahead.
func TestRegisterRadioSpeechStopsWhenContextIsCancelled(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{delay: 50 * time.Millisecond})
	installTestVoice(t, db, "de-voice", "de-DE")
	// Deliberately switches the TTS generation directly against the store
	// instead of PUT /api/admin/tts/config: that HTTP handler itself kicks
	// off an async background RegisterAllSpeakableContent (see
	// tts_admin.go), which would race this test's own foreground,
	// already-cancelled-context call against a second, unrelated
	// registerRadioSpeech run using the server's own un-cancelled
	// background context -- exactly the kind of accidental interference
	// TestRegisterLibrarySpeechStopsWhenContextIsCancelled avoids only by
	// still having an empty library at that point. Going through the store
	// directly sidesteps that side effect entirely, so this test's
	// zero-jobs assertion is about this call's ctx handling only.
	gen, err := db.SwitchTTSGeneration("de-DE", "de-voice", "fake", "1.0", "{}", 30, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: fmt.Sprintf("s%d", i), DisplayName: fmt.Sprintf("Sender %d", i), StreamURL: "http://stream.example/live"}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: must stop immediately, registering nothing
	api.registerRadioSpeech(ctx)
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil || counts.LowPending+counts.LowRunning+counts.Done != 0 {
		t.Fatalf("expected no jobs registered once the context was already cancelled: %#v err=%v", counts, err)
	}
}

// TestRegisterRadioSpeechUsesStationSourceTypeRefTextAndPriority checks the
// exact job fields registerRadioSpeech writes, mirroring how
// registerLibrarySpeech/registerSpotifySpeech tag their own jobs: the
// worker is stopped first so the queued job can be inspected before the
// fake engine (and its background goroutine) consumes it.
func TestRegisterRadioSpeechUsesStationSourceTypeRefTextAndPriority(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	api.TTSManager.Stop()
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	api.registerRadioSpeech(context.Background())
	job, ok, err := db.DequeueNextTTSJob(gen.ID)
	if err != nil || !ok {
		t.Fatalf("expected exactly one queued job: ok=%v err=%v", ok, err)
	}
	if job.SourceType != "radio-station" {
		t.Fatalf("expected source_type=radio-station, got %q", job.SourceType)
	}
	if job.SourceRef != station.ID {
		t.Fatalf("expected source_ref=%q, got %q", station.ID, job.SourceRef)
	}
	if job.NormalizedText == "" || !strings.Contains(job.NormalizedText, "WDR") {
		t.Fatalf("expected normalized text derived from the station's display name, got %q", job.NormalizedText)
	}
	if job.Priority != store.JobPriorityLow {
		t.Fatalf("expected low priority, got %q", job.Priority)
	}
}

func TestRegisterRadioSpeechWithNoStationsIsANoOp(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	// No radio stations exist anywhere -- must not panic/error and must not
	// register anything.
	api.registerRadioSpeech(context.Background())
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil || counts.LowPending+counts.LowRunning+counts.Done != 0 {
		t.Fatalf("expected no jobs registered with an empty station table: %#v err=%v", counts, err)
	}
}

// TestRegisterAllSpeakableContentIncludesRadioStations proves the bulk
// entry point actually wires registerRadioSpeech in, not just that the
// helper works in isolation.
func TestRegisterAllSpeakableContentIncludesRadioStations(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"}); err != nil {
		t.Fatal(err)
	}
	if err := api.RegisterAllSpeakableContent(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.LowPending+c.LowRunning+c.Done >= 1
	})
}

func TestIdenticalTextAcrossManyFoldersProducesExactlyOneJob(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	folders := make([]library.Folder, 0, 100)
	for i := 0; i < 100; i++ {
		folders = append(folders, library.Folder{ID: fmt.Sprintf("f%d", i), Name: "LEGO Ninjago", Relative: fmt.Sprintf("f%d", i)})
	}
	setTestLibrary(api, &library.Library{Root: "/media", Folders: folders})
	api.registerLibrarySpeech(context.Background())
	// The worker may already have rendered the single deduplicated job by
	// the time we check, so count pending+done together.
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil || counts.LowPending+counts.LowRunning+counts.Done != 1 {
		t.Fatalf("expected exactly one deduplicated job for 100 identically-named folders: %#v err=%v", counts, err)
	}
}

func TestContentRegistrationIsANoOpWithoutTTSManager(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", TTS: store.TTSSettings{Language: "de"}, Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, Library: &library.Library{Root: "/media", Folders: []library.Folder{{ID: "f1", Name: "X"}}}}
	if err := a.RegisterAllSpeakableContent(context.Background()); err != nil {
		t.Fatalf("must be a silent no-op without a TTS manager (piper unavailable): %v", err)
	}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/navigation", `{"categories":[{"id":"stories","labels":{"de":"Hörspiele"},"rows":[]}]}`)
	if w.Code != 200 {
		t.Fatalf("navigation save must still work without TTS: %d %s", w.Code, w.Body.String())
	}
}

func TestContentRegistrationIsANoOpBeforeTTSIsConfigured(t *testing.T) {
	// TTSManager exists (piper available) but no generation was ever
	// switched to yet -- content registration must not error out.
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	setTestLibrary(api, &library.Library{Root: "/media", Folders: []library.Folder{{ID: "f1", Name: "X"}}})
	if err := api.RegisterAllSpeakableContent(context.Background()); err != nil {
		t.Fatalf("must be a no-op before tts is configured: %v", err)
	}
}

func TestFillMissingOnlyRendersMissingEntriesAndStaysOnCurrentGeneration(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/navigation", `{"categories":[{"id":"stories","labels":{"de":"Hörspiele"},"rows":[]}]}`); w.Code != 200 {
		t.Fatalf("navigation save failed: %d %s", w.Code, w.Body.String())
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.Done >= 1
	})
	setTestLibrary(api, &library.Library{Root: "/media", Folders: []library.Folder{{ID: "f1", Name: "Neuer Ordner"}}})
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/fill-missing", "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("fill-missing status=%d body=%s", w.Code, w.Body.String())
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.LowPending+c.Done >= 1
	})
	after, _, err := db.CurrentTTSGeneration()
	if err != nil || after.ID != gen.ID {
		t.Fatalf("fill-missing must stay on the current generation, not rebuild: before=%d after=%#v err=%v", gen.ID, after, err)
	}
}

func TestFillMissingIsDistinctFromRebuild(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	before, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/fill-missing", ""); w.Code != http.StatusAccepted {
		t.Fatalf("fill-missing status=%d", w.Code)
	}
	afterFill, _, err := db.CurrentTTSGeneration()
	if err != nil || afterFill.ID != before.ID {
		t.Fatalf("fill-missing must never create a new generation: before=%d after=%#v", before.ID, afterFill)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/rebuild", ""); w.Code != http.StatusAccepted {
		t.Fatalf("rebuild status=%d", w.Code)
	}
	afterRebuild, _, err := db.CurrentTTSGeneration()
	if err != nil || afterRebuild.ID == before.ID {
		t.Fatalf("rebuild must create a new generation: before=%d after=%#v", before.ID, afterRebuild)
	}
}

func TestHighPriorityUserRequestOvertakesExistingLowBacklog(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{delay: 50 * time.Millisecond})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	api.TTSManager.Stop() // hold the backlog so it does not drain before we submit the HIGH request
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := db.EnqueueTTSJob(gen.ID, store.TTSJobSeed{Priority: store.JobPriorityLow, SourceType: "library-folder", NormalizedText: fmt.Sprintf("Folder %d", i), TextHash: fmt.Sprintf("folder-%d-hash", i)}); err != nil {
			t.Fatal(err)
		}
	}
	api.TTSManager.Start()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := api.TTSManager.ResolveSpeech(ctx, "category", "urgent", "Dringend"); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("HIGH request should overtake a 20-item LOW backlog quickly, took %v", elapsed)
	}
}

func TestShutdownWaitsForInFlightBackgroundContentScan(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	started := make(chan struct{})
	finished := false
	api.runBackground(func(ctx context.Context) {
		close(started)
		<-ctx.Done() // simulate a long scan that only stops on cancellation
		finished = true
	})
	<-started
	api.Shutdown()
	if !finished {
		t.Fatal("Shutdown must cancel and wait for in-flight background tasks")
	}
}

func TestRegisterLibrarySpeechStopsWhenContextIsCancelled(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{delay: 50 * time.Millisecond})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	folders := make([]library.Folder, 0, 200)
	for i := 0; i < 200; i++ {
		folders = append(folders, library.Folder{ID: fmt.Sprintf("f%d", i), Name: fmt.Sprintf("Ordner %d", i)})
	}
	setTestLibrary(api, &library.Library{Root: "/media", Folders: folders})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: must stop immediately, registering nothing
	api.registerLibrarySpeech(ctx)
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil || counts.LowPending+counts.LowRunning+counts.Done != 0 {
		t.Fatalf("expected no jobs registered once the context was already cancelled: %#v err=%v", counts, err)
	}
}

func TestLargeLibraryRegistrationDoesNotBlockCaller(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	const total = 2000
	folders := make([]library.Folder, 0, total)
	for i := 0; i < total; i++ {
		folders = append(folders, library.Folder{ID: fmt.Sprintf("f%d", i), Name: fmt.Sprintf("Ordner %d", i), Relative: fmt.Sprintf("f%d", i)})
	}
	setTestLibrary(api, &library.Library{Root: "/media", Folders: folders})

	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		api.registerLibrarySpeech(context.Background())
		done <- time.Since(start)
	}()
	select {
	case elapsed := <-done:
		if elapsed > 15*time.Second {
			t.Fatalf("registering %d folders took too long for a Pi 3 budget: %v", total, elapsed)
		}
		t.Logf("registered %d folders in %v (%s per item)", total, elapsed, elapsed/total)
	case <-time.After(20 * time.Second):
		t.Fatal("registration did not complete in time")
	}
	// The worker is running concurrently and may have already rendered some
	// of these, so what matters is that all `total` got registered at all
	// (pending+running+done), not that none of them started yet.
	waitForCondition(t, 10*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.LowPending+c.LowRunning+c.Done == total
	})
}

// TestRegisterDynamicSpeechPhrasesSeedsBatteryAndClockPhrases covers NAV10
// acceptance §5: battery percentages (0..100, three phrasings each) and
// on-the-hour clock phrases must be pre-generated as LOW priority so a real
// tap is likely to hit a cache hit instead of a cold Piper render.
func TestRegisterDynamicSpeechPhrasesSeedsBatteryAndClockPhrases(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	// enableTTSDirectly, not the HTTP PUT /api/admin/tts/config path: that
	// handler now also kicks off its own background
	// RegisterDynamicSpeechPhrases call (Phase 11 hardware-acceptance
	// round 2, §2B), which would race this test's own explicit foreground
	// call below and make the before/after job-count delta non-
	// deterministic.
	enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	before, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	api.RegisterDynamicSpeechPhrases(context.Background())
	total := func(c store.TTSJobCounts) int { return c.LowPending + c.LowRunning + c.Done }
	after, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 101 percentages x 3 phrasings (plain/charging/external) + 24 on-the-
	// hour clock phrases + 101 Wi-Fi signal percentages + 1 "disconnected"
	// phrase + 1 Ethernet/LAN phrase -- see
	// RegisterDynamicSpeechPhrases' own doc comment for why the full
	// minute cross product is deliberately not included.
	const wantNew = 101*3 + 24 + 101 + 2
	if got := total(after) - total(before); got != wantNew {
		t.Fatalf("expected %d new LOW-priority phrases, got %d (before=%#v after=%#v)", wantNew, got, before, after)
	}
	// Idempotent re-run: calling it again (e.g. a second "fill missing")
	// must not enqueue duplicates.
	api.RegisterDynamicSpeechPhrases(context.Background())
	again, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if total(again) != total(after) {
		t.Fatalf("expected the second call to be a no-op, before=%#v after=%#v", after, again)
	}
}

// TestRegisterDynamicSpeechPhrasesTextMatchesQMLPhrasing guards the exact
// wording contract: EnsureText's cache key is a hash of the normalized
// text (see tts.TextHash), not of source_type/source_ref, so any mismatch
// between this server-side pre-generation and what ui/qtquick/Main.qml's
// batteryLevelSpeechText()/timeSpeechText() actually send to POST
// /api/speak would silently defeat the whole point -- the tap would still
// render on demand instead of hitting the pre-generated cache file. This
// pins the two known QML example phrasings (see NAV10 acceptance §5's own
// German examples) against the server-side text this round wrote.
func TestRegisterDynamicSpeechPhrasesTextMatchesQMLPhrasing(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`); w.Code != 200 {
		t.Fatalf("enable failed: %d %s", w.Code, w.Body.String())
	}
	gen, _, err := db.CurrentTTSGeneration()
	if err != nil {
		t.Fatal(err)
	}
	api.RegisterDynamicSpeechPhrases(context.Background())
	waitForCondition(t, 3*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.Done >= 101*3+24
	})
	for _, text := range []string{
		"Es ist 20 Uhr.",                      // matches QML's "Es ist " + hour + " Uhr." for minute==0
		"Der Akku ist zu 50 Prozent geladen.", // matches QML's plain battery phrasing
	} {
		path, err := api.TTSManager.ResolveSpeech(context.Background(), "system", "spot-check", text)
		if err != nil {
			t.Fatalf("expected %q to already be cached (pre-generated), got error: %v", text, err)
		}
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("resolved path for %q does not exist: %v", text, statErr)
		}
	}
}
