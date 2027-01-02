// Package tts turns configured or requested text into cached speech audio.
//
// A single global (language, voice) pair is active at any time (see
// docs/tts.md). Switching either one starts a new cache generation
// (internal/store's building/active/stale/purging state machine) that is
// populated in the background without ever blocking playback or the UI;
// EnsureText is the one entry point other components (categories, media,
// future providers) use to make sure a piece of text will have cached
// audio, without needing to know anything about generations or the queue.
package tts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

type Priority string

const (
	PriorityHigh   Priority = Priority(store.JobPriorityHigh)
	PriorityNormal Priority = Priority(store.JobPriorityNormal)
	PriorityLow    Priority = Priority(store.JobPriorityLow)
)

// Registrar is the public seam other components use to make sure text has
// (or will soon have) cached speech audio. Implementations must be safe to
// call from any goroutine and must never block the caller for background
// (normal/low) priority work.
type Registrar interface {
	EnsureText(ctx context.Context, sourceType, sourceRef, text string, priority Priority) error
}

// Engine renders one piece of text to a WAV file using a concrete voice
// model. Implementations run the actual synthesis subprocess (Piper), are
// responsible for keeping at most one model loaded at a time, and apply
// their own CPULimiter (if any) to the subprocess they start.
type Engine interface {
	Name() string
	Version() string
	Synthesize(ctx context.Context, voice store.TTSVoice, text string, outPath string, backgroundCPUPercent int) error
}

type engineCatalog interface {
	HasEngine(name string) bool
	EngineVersion(name string) (string, bool)
}

// CPULimiter constrains the resource footprint of one synthesis subprocess
// so a long render cannot starve UI/playback. See NewCgroupCPULimiter and
// NewNicePriorityLimiter.
type CPULimiter interface {
	// Prepare is called by the Engine right after its subprocess has
	// started (pid>0), before waiting for it to finish.
	Prepare(pid int, percent int) error
}

var whitespace = regexp.MustCompile(`\s+`)

// NormalizeText collapses whitespace so that trivially different renderings
// of the same text share a cache entry.
func NormalizeText(text string) string {
	return strings.TrimSpace(whitespace.ReplaceAllString(text, " "))
}

// TextHash is the cache key for one generation: engine + engine version +
// language + voice + voice settings are fixed per generation, so only the
// normalized (spoken) text needs to be hashed per call. speechRulesVersion
// is always included so that changing a speak-as rule (see
// speech_rules.go) invalidates previously cached audio instead of leaving
// stale audio for the old wording in place.
func TextHash(engine, engineVersion, language, voiceID, voiceSettings, normalizedText string) string {
	h := sha256.New()
	for _, part := range []string{engine, engineVersion, language, voiceID, voiceSettings, speechRulesVersion, normalizedText} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Config is the user-facing, desired TTS configuration (Admin > Text-to-Speech).
type Config struct {
	Enabled              bool
	Language             string
	VoiceID              string
	Provider             string
	ProviderRegion       string
	BackgroundCPUPercent int
}

// SystemTexts supplies the fixed, high-priority system/UI strings that must
// be ready first after any language switch. Implementations are expected to
// return quickly (no I/O beyond an in-memory/embedded lookup).
type SystemTexts interface {
	ForLanguage(language string) map[string]string
}

type Manager struct {
	store       *store.Store
	engine      Engine
	cacheRoot   string
	systemTexts SystemTexts
	log         *slog.Logger

	mu       sync.Mutex
	waiters  map[waiterKey][]chan struct{}
	stopWork chan struct{}
	wake     chan struct{}
	wg       sync.WaitGroup
	running  bool
	lastErr  string

	// Manual stop pauses only NORMAL/LOW jobs; HIGH/on-demand speech
	// continues through the same worker without restarting MuPiBox.
	backgroundPaused bool
	backgroundCancel context.CancelFunc
	// Foreground previews and the queue share one synthesis slot.
	// A manual pause discards interrupted background work; foreground
	// preemption only requeues it, preserving the cache build.
	backgroundDiscard bool
	renderDone        chan struct{}
	previewWaiters    int
}

type waiterKey struct {
	generationID int64
	textHash     string
}

func NewManager(st *store.Store, engine Engine, cacheRoot string, systemTexts SystemTexts, log *slog.Logger) *Manager {
	if systemTexts == nil {
		systemTexts = staticSystemTexts{}
	}
	if log == nil {
		log = slog.Default()
	}
	return &Manager{
		store: st, engine: engine, cacheRoot: cacheRoot, systemTexts: systemTexts, log: log,
		waiters: map[waiterKey][]chan struct{}{}, wake: make(chan struct{}, 1),
	}
}

type staticSystemTexts struct{}

func (staticSystemTexts) ForLanguage(string) map[string]string { return nil }

// CacheRoot is the directory that holds the rendered speech.
func (m *Manager) CacheRoot() string { return m.cacheRoot }

func (m *Manager) generationDir(id int64) string {
	return filepath.Join(m.cacheRoot, "gen-"+strconv.FormatInt(id, 10))
}

// Recover must be called once at startup, before Start, to bring a possibly
// crash-interrupted state back into a well-defined one: stuck "running"
// jobs are requeued, any generation left dangling by a partial switch is
// marked stale, and stale/purging generations are cleaned up.
func (m *Manager) Recover() error {
	if err := m.store.ResetRunningTTSJobs(); err != nil {
		return fmt.Errorf("reset running tts jobs: %w", err)
	}
	if err := m.store.MarkOrphanTTSGenerationsStale(); err != nil {
		return fmt.Errorf("mark orphan tts generations stale: %w", err)
	}
	return m.purgeStaleGenerations()
}

// PurgeNow runs the same stale/purging cleanup sweep the idle worker loop
// performs periodically, but immediately. Used by the admin "clean up now"
// action; safe to call at any time, including while the worker is stopped.
func (m *Manager) PurgeNow() error {
	return m.purgeStaleGenerations()
}

func (m *Manager) purgeStaleGenerations() error {
	for _, status := range []string{store.GenerationStale, store.GenerationPurging} {
		gens, err := m.store.ListTTSGenerationsByStatus(status)
		if err != nil {
			return err
		}
		for _, g := range gens {
			if status == store.GenerationStale {
				if err := m.store.MarkTTSGenerationPurging(g.ID); err != nil {
					return err
				}
			}
			if err := os.RemoveAll(m.generationDir(g.ID)); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove generation directory: %w", err)
			}
			if err := m.store.DeleteTTSGeneration(g.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) engineIdentity(voice store.TTSVoice) (string, string) {
	name := strings.TrimSpace(voice.Engine)
	if name == "" {
		name = m.engine.Name()
	}
	if catalog, ok := m.engine.(engineCatalog); ok {
		if version, found := catalog.EngineVersion(name); found {
			return name, version
		}
	}
	return name, m.engine.Version()
}

// SupportsEngine reports whether the runtime can synthesize with a named
// backend. Plain single engines remain compatible; RoutingEngine exposes all
// registered local/online providers.
func (m *Manager) SupportsEngine(name string) bool {
	name = strings.TrimSpace(name)
	if catalog, ok := m.engine.(engineCatalog); ok {
		return catalog.HasEngine(name)
	}
	return name == "" || name == m.engine.Name()
}

// SwitchLanguage starts a new cache generation for the given configuration.
// It always succeeds structurally (the DB transaction either commits fully
// or not at all); the previous generation is left on disk and cleaned up
// asynchronously by the worker loop, never synchronously here.
func (m *Manager) SwitchLanguage(ctx context.Context, cfg Config) (store.TTSGeneration, error) {
	voice, ok, err := m.store.GetTTSVoice(cfg.VoiceID)
	if err != nil {
		return store.TTSGeneration{}, err
	}
	if !ok || !voice.Available || voice.Language != cfg.Language {
		return store.TTSGeneration{}, fmt.Errorf("voice %q is not available for language %q", cfg.VoiceID, cfg.Language)
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = strings.ToLower(strings.TrimSpace(voice.Engine))
	}
	if provider != "" && strings.TrimSpace(voice.Engine) != "" && provider != strings.ToLower(strings.TrimSpace(voice.Engine)) {
		return store.TTSGeneration{}, fmt.Errorf("voice %q belongs to TTS provider %q, not %q", voice.ID, voice.Engine, provider)
	}
	engineName, engineVersion := m.engineIdentity(voice)
	if !m.SupportsEngine(engineName) {
		return store.TTSGeneration{}, fmt.Errorf("TTS engine %q is not available", engineName)
	}
	voiceSettings := "{}"
	if region := strings.ToLower(strings.TrimSpace(cfg.ProviderRegion)); region != "" {
		settingsJSON, err := json.Marshal(map[string]string{"region": region})
		if err != nil {
			return store.TTSGeneration{}, err
		}
		voiceSettings = string(settingsJSON)
	}
	seeds := make([]store.TTSJobSeed, 0)
	for key, text := range m.systemTexts.ForLanguage(cfg.Language) {
		normalized := NormalizeForSpeech(text, cfg.Language)
		seeds = append(seeds, store.TTSJobSeed{
			Priority: string(PriorityHigh), SourceType: "system", SourceRef: key,
			NormalizedText: normalized,
			TextHash:       TextHash(engineName, engineVersion, cfg.Language, voice.ID, voiceSettings, normalized),
		})
	}
	gen, err := m.store.SwitchTTSGeneration(cfg.Language, voice.ID, engineName, engineVersion, voiceSettings, cfg.BackgroundCPUPercent, seeds)
	if err != nil {
		return store.TTSGeneration{}, err
	}
	if err := os.MkdirAll(m.generationDir(gen.ID), 0750); err != nil {
		return store.TTSGeneration{}, fmt.Errorf("create generation directory: %w", err)
	}
	m.poke()
	// The generation that just became stale (if any) is picked up by the
	// worker loop's idle purge sweep; nothing to purge synchronously here.
	return gen, nil
}

// EnsureText registers a piece of text for synthesis against the current
// generation. HIGH priority additionally waits (bounded by ctx) for a
// cache hit, matching the "click => usually a cache hit, otherwise
// immediate HIGH fallback" contract; NORMAL/LOW return as soon as the job
// is queued and never block the caller.
func (m *Manager) EnsureText(ctx context.Context, sourceType, sourceRef, text string, priority Priority) error {
	gen, ok, err := m.store.CurrentTTSGeneration()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("tts is not configured yet")
	}
	normalized := NormalizeForSpeech(text, gen.Language)
	if normalized == "" {
		return nil
	}
	voice, ok, err := m.store.GetTTSVoice(gen.VoiceID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("current tts voice %q is missing", gen.VoiceID)
	}
	hash := TextHash(gen.Engine, gen.EngineVersion, gen.Language, voice.ID, gen.VoiceSettings, normalized)

	if _, err := os.Stat(m.cacheFilePath(gen.ID, hash)); err == nil {
		return nil // cache hit, nothing to do
	}

	seed := store.TTSJobSeed{
		Priority: string(priority), SourceType: sourceType, SourceRef: sourceRef, NormalizedText: normalized, TextHash: hash,
	}
	if priority == PriorityHigh {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Serialize promotion with claiming and registering the next render.
		// Enqueue promotes in place without resetting a running HIGH job.
		m.mu.Lock()
		err = m.store.EnqueueTTSJob(gen.ID, seed)
		if err == nil && m.backgroundCancel != nil {
			m.backgroundCancel()
		}
		m.mu.Unlock()
	} else {
		err = m.store.EnqueueTTSJob(gen.ID, seed)
	}
	if err != nil {
		return err
	}
	m.poke()
	if priority != PriorityHigh {
		return nil
	}
	return m.waitForCacheHit(ctx, gen.ID, hash)
}

func (m *Manager) waitForCacheHit(ctx context.Context, generationID int64, hash string) error {
	key := waiterKey{generationID, hash}
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.waiters[key] = append(m.waiters[key], ch)
	m.mu.Unlock()

	// Close the missed-notify race: the worker can finish the cache file and
	// call notifyWaiters after EnsureText's initial cache check but before this
	// waiter is registered. Once registered, check the cache again. If the
	// worker finished before registration, the file is already the completion
	// signal; if it finishes after registration, notifyWaiters closes ch.
	if _, err := os.Stat(m.cacheFilePath(generationID, hash)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	defer func() {
		m.mu.Lock()
		list := m.waiters[key]
		for i, c := range list {
			if c == ch {
				m.waiters[key] = append(list[:i], list[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	}()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) notifyWaiters(generationID int64, hash string) {
	key := waiterKey{generationID, hash}
	m.mu.Lock()
	list := m.waiters[key]
	delete(m.waiters, key)
	m.mu.Unlock()
	for _, ch := range list {
		close(ch)
	}
}

func (m *Manager) cacheFilePath(generationID int64, hash string) string {
	return filepath.Join(m.generationDir(generationID), hash+".wav")
}

func (m *Manager) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Start launches the single background worker goroutine. Concurrency is
// intentionally fixed at one: it is sufficient on Pi 3/4, and it avoids any
// chance of two synthesis jobs competing with mpv/UI for CPU at once.
// Safe to call from any goroutine (e.g. an admin HTTP handler toggling TTS
// on) and safe to call again while already running, which is then a no-op.
func (m *Manager) Start() {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.stopWork = make(chan struct{})
	m.mu.Unlock()
	m.wg.Add(1)
	go m.runWorker()
}

// engineCloser is implemented by engines that own a long-lived resource
// (e.g. WarmPiperEngine's persistent worker subprocess) that must be shut
// down explicitly, unlike PiperEngine's one-process-per-job design, which
// has nothing to close between jobs. A plain type assertion rather than a
// required Engine method so existing/future stateless engines need no
// no-op Close().
type engineCloser interface {
	Close() error
}

// Stop halts the worker and waits for the in-flight job (if any) to
// finish, then closes the engine if it owns a long-lived resource (see
// engineCloser) so a restart/deploy never leaves an orphan subprocess
// behind. Safe to call when not running (no-op) and safe to call from
// any goroutine.
func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return
	}
	m.running = false
	stopWork := m.stopWork
	m.mu.Unlock()
	close(stopWork)
	m.wg.Wait()
	if closer, ok := m.engine.(engineCloser); ok {
		if err := closer.Close(); err != nil {
			m.log.Warn("tts engine close failed", "error", err)
		}
	}
}

// PauseBackgroundRendering cancels the in-flight NORMAL/LOW synthesis
// (if any) and removes queued background work. It deliberately leaves
// HIGH/on-demand speech and existing cache files untouched.
func (m *Manager) PauseBackgroundRendering() (int64, error) {
	m.mu.Lock()
	m.backgroundPaused = true
	if m.backgroundCancel != nil {
		m.backgroundDiscard = true
		m.backgroundCancel()
	}
	m.mu.Unlock()

	gen, ok, err := m.store.CurrentTTSGeneration()
	if err != nil || !ok {
		return 0, err
	}
	removed, err := m.store.CancelPendingTTSPreRenderJobs(gen.ID)
	m.poke()
	return removed, err
}

// ResumeBackgroundRendering permits explicitly requested manual cache work
// or re-enabled automatic pre-rendering; it never queues jobs by itself.
func (m *Manager) ResumeBackgroundRendering() {
	m.mu.Lock()
	m.backgroundPaused = false
	m.mu.Unlock()
	m.poke()
}

func (m *Manager) BackgroundPaused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.backgroundPaused
}

// Running reports whether the background worker goroutine is active.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// LastError returns the most recent worker-loop error message, or "" if
// none occurred since startup. Meant for admin status display, not control
// flow: EnsureText/SwitchLanguage report their own errors directly.
func (m *Manager) LastError() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastErr
}

func (m *Manager) setLastError(err error) {
	m.mu.Lock()
	if err != nil {
		m.lastErr = err.Error()
	}
	m.mu.Unlock()
}

// EngineName and EngineVersion identify the active generation's concrete
// synthesis backend. Before the first generation exists they describe the
// configured routing/single engine.
func (m *Manager) EngineName() string {
	if gen, ok, err := m.store.CurrentTTSGeneration(); err == nil && ok {
		return gen.Engine
	}
	return m.engine.Name()
}

func (m *Manager) EngineVersion() string {
	if gen, ok, err := m.store.CurrentTTSGeneration(); err == nil && ok {
		return gen.EngineVersion
	}
	return m.engine.Version()
}

// CacheStats reports the number of rendered cache files and their total
// size for the given generation, read directly from its directory (the
// same directory EnsureText checks for cache hits) rather than a separate
// bookkeeping table.
func (m *Manager) CacheStats(generationID int64) (count int, sizeBytes int64, err error) {
	entries, err := os.ReadDir(m.generationDir(generationID))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".wav") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		count++
		sizeBytes += info.Size()
	}
	return count, sizeBytes, nil
}

// ResolveSpeech is the on-demand playback path for the touch UI (see
// docs/tts.md "USER REQUEST" flow): it ensures cached audio exists for text
// with HIGH priority (waiting, bounded by ctx, exactly like EnsureText) and
// then returns the path to that now-guaranteed-to-exist cache file so the
// caller can play it. Unlike RenderTestClip this uses the real production
// cache (the file is meant to stay and be reused), not a scratch directory.
func (m *Manager) ResolveSpeech(ctx context.Context, sourceType, sourceRef, text string) (path string, err error) {
	if err := m.EnsureText(ctx, sourceType, sourceRef, text, PriorityHigh); err != nil {
		return "", err
	}
	gen, ok, err := m.store.CurrentTTSGeneration()
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("tts is not configured")
	}
	voice, ok, err := m.store.GetTTSVoice(gen.VoiceID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("current tts voice %q is missing", gen.VoiceID)
	}
	normalized := NormalizeForSpeech(text, gen.Language)
	hash := TextHash(gen.Engine, gen.EngineVersion, gen.Language, voice.ID, gen.VoiceSettings, normalized)
	return m.cacheFilePath(gen.ID, hash), nil
}

// RenderTestClip synthesizes a one-off preview clip for the admin "test
// voice" action. It intentionally bypasses tts_jobs/tts_cache and the
// generation directories entirely (a dedicated "test" scratch directory
// under the cache root) so previewing a voice never pollutes the
// production cache. It gets priority over background rendering. The caller is
// responsible for invoking the returned cleanup func once done.
func (m *Manager) RenderTestClip(ctx context.Context, voice store.TTSVoice, text string) (path string, cleanup func(), err error) {
	normalized := NormalizeForSpeech(text, voice.Language)
	if normalized == "" {
		return "", nil, errors.New("text is required")
	}
	dir := filepath.Join(m.cacheRoot, "test")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return "", nil, fmt.Errorf("create test cache directory: %w", err)
	}
	engineName, engineVersion := m.engineIdentity(voice)
	if !m.SupportsEngine(engineName) {
		return "", nil, fmt.Errorf("TTS engine %q is not available", engineName)
	}
	hash := TextHash(engineName, engineVersion, voice.Language, voice.ID, "test", normalized)
	// Separate scratch paths prevent one simultaneous preview's cleanup
	// from deleting another preview's audio.
	scratch, err := os.MkdirTemp(dir, "preview-")
	if err != nil {
		return "", nil, err
	}
	cleanup = func() { _ = os.RemoveAll(scratch) }
	out := filepath.Join(scratch, hash+".wav")
	if err := m.acquirePreview(ctx); err != nil {
		cleanup()
		return "", nil, err
	}
	defer m.finishRender()
	if err := m.engine.Synthesize(ctx, voice, normalized, out, 100); err != nil {
		cleanup()
		return "", nil, err
	}
	return out, cleanup, nil
}

// acquirePreview reserves the synthesis slot before the next queued job
// can claim it. Waiting is context-aware even if another render is active.
func (m *Manager) acquirePreview(ctx context.Context) error {
	m.mu.Lock()
	m.previewWaiters++
	for {
		if err := ctx.Err(); err != nil {
			m.previewWaiters--
			m.mu.Unlock()
			m.poke()
			return err
		}
		if m.renderDone == nil {
			m.previewWaiters--
			m.renderDone = make(chan struct{})
			m.mu.Unlock()
			return nil
		}
		if m.backgroundCancel != nil {
			m.backgroundCancel()
		}
		done := m.renderDone
		m.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		m.mu.Lock()
	}
}

func (m *Manager) finishRender() {
	m.mu.Lock()
	m.backgroundCancel = nil
	m.backgroundDiscard = false
	close(m.renderDone)
	m.renderDone = nil
	m.mu.Unlock()
	m.poke()
}

func (m *Manager) runWorker() {
	defer m.wg.Done()
	idle := time.NewTicker(5 * time.Second)
	defer idle.Stop()
	for {
		// Checked before every job, not only once the queue goes idle: the
		// "keep draining without waiting" fast path below (processed==true)
		// used to loop straight back into processOneJob() without ever
		// reaching the select/stopWork check further down, so Stop() (and
		// so a graceful server shutdown) could block for as long as the
		// entire remaining backlog took to render -- with 200+ LOW-priority
		// Spotify album titles queued (see prefetchArtistAlbums), that is
		// minutes, not the single in-flight job a shutdown should actually
		// have to wait for.
		select {
		case <-m.stopWork:
			return
		default:
		}
		processed, err := m.processOneJob()
		if err != nil {
			m.log.Error("tts job failed", "error", err)
			m.setLastError(err)
		}
		if processed {
			continue // keep draining without waiting on the ticker
		}
		if err := m.purgeStaleGenerations(); err != nil {
			m.log.Error("tts purge failed", "error", err)
		}
		select {
		case <-m.stopWork:
			return
		case <-m.wake:
		case <-idle.C:
		}
	}
}

// processOneJob dequeues and renders a single job for the current
// generation, if any is pending. It returns processed=false when there is
// nothing to do right now (idle), so the caller can wait instead of
// busy-looping.
func (m *Manager) processOneJob() (processed bool, err error) {
	gen, ok, err := m.store.CurrentTTSGeneration()
	if err != nil || !ok {
		return false, err
	}
	m.mu.Lock()
	if m.renderDone != nil || m.previewWaiters > 0 {
		m.mu.Unlock()
		return false, nil
	}
	var job store.TTSJob
	if m.backgroundPaused {
		job, ok, err = m.store.DequeueNextHighPriorityTTSJob(gen.ID)
	} else {
		job, ok, err = m.store.DequeueNextTTSJob(gen.ID)
	}
	if err != nil || !ok {
		m.mu.Unlock()
		if err != nil {
			return false, err
		}
		if _, err := m.store.ActivateTTSGenerationIfReady(gen.ID); err != nil {
			m.log.Error("tts activation check failed", "error", err)
		}
		return false, nil
	}
	// Claim and publish the cancellation handle atomically with enqueue
	// and manual pause, so foreground requests cannot miss a LOW job.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	m.renderDone = make(chan struct{})
	cpuPercent := gen.BackgroundCPUPercent
	if job.Priority != store.JobPriorityHigh {
		m.backgroundCancel = cancel
	} else {
		cpuPercent = 100
	}
	m.mu.Unlock()
	defer m.finishRender()
	defer cancel()
	voice, ok, err := m.store.GetTTSVoice(gen.VoiceID)
	if err != nil {
		return true, err
	}
	if !ok || !voice.Available {
		_ = m.store.FailTTSJob(job.ID, "voice unavailable")
		return true, fmt.Errorf("voice %q unavailable while rendering job %d", gen.VoiceID, job.ID)
	}
	// Defensive, not just belt-and-suspenders: SwitchLanguage creates this
	// directory too, but only after its DB transaction commits, which is
	// exactly when a job becomes visible to this worker. Under load that
	// window is enough for a job to be dequeued before the directory
	// exists (observed as a flaky ENOENT on .wav.tmp); MkdirAll on an
	// already-existing directory is a cheap no-op, so asserting it here
	// removes the race instead of merely narrowing it.
	if err := os.MkdirAll(m.generationDir(gen.ID), 0750); err != nil {
		return true, fmt.Errorf("create generation directory: %w", err)
	}
	out := m.cacheFilePath(gen.ID, job.TextHash)
	tmp := out + ".tmp"
	renderErr := m.engine.Synthesize(ctx, voice, job.NormalizedText, tmp, cpuPercent)
	// A deliberately interrupted render is not a synthesis failure.
	// Preserve its priority (possibly promoted while running) on requeue.
	if job.Priority != store.JobPriorityHigh && ctx.Err() == context.Canceled {
		_ = os.Remove(tmp)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.backgroundDiscard {
			if err := m.store.DiscardCanceledTTSPreRenderJob(job.ID); err != nil {
				return true, err
			}
		}
		// A manually discarded LOW/NORMAL row is now gone; a promoted HIGH
		// row is deliberately kept and must return to pending in either case.
		return true, m.store.RequeueInterruptedTTSJob(job.ID)
	}
	if renderErr != nil {
		_ = os.Remove(tmp)
		_ = m.store.FailTTSJob(job.ID, renderErr.Error())
		return true, fmt.Errorf("synthesize job %d: %w", job.ID, renderErr)
	}
	if err := os.Rename(tmp, out); err != nil {
		_ = os.Remove(tmp)
		_ = m.store.FailTTSJob(job.ID, err.Error())
		return true, fmt.Errorf("finalize cache file for job %d: %w", job.ID, err)
	}
	if err := m.store.CompleteTTSJob(job.ID); err != nil {
		return true, err
	}
	m.notifyWaiters(gen.ID, job.TextHash)
	if _, err := m.store.ActivateTTSGenerationIfReady(gen.ID); err != nil {
		m.log.Error("tts activation check failed", "error", err)
	}
	return true, nil
}
