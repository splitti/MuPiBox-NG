// Package core is the single owner of queue and transport for every input module.
package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"mupibox/internal/debuglog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/library"
)

// ErrLibrarySelectionChanged means an indexed title no longer matches the saved selection.
var ErrLibrarySelectionChanged = errors.New("library title changed; select it again")

// StreamURL/Title/TrackID/Cover describe remotely streamed single-item
// playback for Radio and Podcasts. Podcast commands additionally carry the
// feed context so progress is keyed to the episode while the Player can show
// the podcast title as its parent context.
type Command struct {
	ExpectedTrackID       string `json:"-"`
	ExpectedTrackRevision string `json:"-"`
	Action                string `json:"action"`
	FolderID              string `json:"folder_id,omitempty"`
	ItemIndex             int    `json:"item_index,omitempty"`
	// ExpectedSession is an internal compare-and-swap guard for track selection.
	// Browser input cannot set it through /api/command.
	ExpectedSession *uint64 `json:"-"`
	OnlyIfUnstarted bool    `json:"-"` // one-shot startup restore, never accepted over JSON
	Value           float64 `json:"value,omitempty"`
	// Mode is the repeat mode of "repeat": off, all or one.
	Mode         string `json:"mode,omitempty"`
	StreamURL    string `json:"stream_url,omitempty"`
	Title        string `json:"title,omitempty"`
	TrackID      string `json:"track_id,omitempty"`
	Cover        string `json:"cover,omitempty"`
	ContextID    string `json:"context_id,omitempty"`
	ContextTitle string `json:"context_title,omitempty"`
	// Restart skips saved checkpoints for this specific playback only.
	Restart bool `json:"restart,omitempty"`
	// ResumeFolder is an internal UI launch policy; raw clients cannot set it.
	ResumeFolder bool `json:"-"`
	// Queue is built by the server for providers whose items are several
	// files; never accepted over JSON.
	Queue []library.Track `json:"-"`
	// Trusted hardware fields are not accepted over public JSON transport.
	OpticalDevice      string   `json:"-"`
	OpticalFirst       int      `json:"-"`
	OpticalLast        int      `json:"-"`
	OpticalTrack       int      `json:"-"`
	OpticalAlbum       string   `json:"-"`
	OpticalArtist      string   `json:"-"`
	OpticalTrackTitles []string `json:"-"`
	// StartMS > 0 is the resume position trusted server code already chose
	// for a provider that resumes by default (Audible: newer of local and
	// cloud checkpoint). Never decoded from client JSON.
	StartMS int64 `json:"-"`
	// Parts, when set, plays one long remote stream as consecutive parts
	// (Audible books over ~26.5 h); StreamURL is then ignored.
	Parts []StreamPart `json:"-"`
}

// StreamPart is one loadable part of a long remote stream.
type StreamPart struct {
	URL string
	library.StreamPart
}
type Status struct {
	State    string          `json:"state"`
	Backend  string          `json:"backend"`
	FolderID string          `json:"folder_id"`
	Folder   string          `json:"folder"`
	Cover    string          `json:"cover,omitempty"`
	Queue    []library.Track `json:"queue"`
	Index    int             `json:"index"`
	Position float64         `json:"position"`
	Duration float64         `json:"duration"`
	// A new accepted media selection increments this; normal track changes,
	// seek, pause, resume transport and polling never do.
	PlaybackSession uint64 `json:"playback_session,omitempty"`
	Volume          int    `json:"volume"`
	MaxVolume       int    `json:"max_volume"`
	Error           string `json:"error,omitempty"`
	// NowPlaying (Phase 11 round, FINAL PLAYER UX POLISH §2): best-effort
	// ICY stream-title metadata (e.g. "Artist - Song") for a live radio
	// stream, see audio.Snapshot.NowPlaying. Empty for local playback and
	// for a station that sends no ICY metadata -- the QML client falls
	// back to an honest "Live" label rather than an invented value.
	NowPlaying string `json:"now_playing,omitempty"`
	// PlayModes: shuffle and repeat apply to this queue (music, not spoken
	// word or live streams). Repeat is empty, "all" or "one".
	PlayModes bool   `json:"play_modes,omitempty"`
	Shuffle   bool   `json:"shuffle,omitempty"`
	Repeat    string `json:"repeat,omitempty"`
	Fast      bool   `json:"fast,omitempty"`
}
type ProgressRepository interface {
	PutProgress(provider, accountID, mediaID string, positionMS, durationMS int64, contextID string, itemIndex int, completed bool) error
	GetProgress(provider, accountID, mediaID string) (positionMS, durationMS int64, completed, found bool, err error)
}

// ProgressMetadataRepository is an optional richer persistence path used by
// providers such as podcasts whose resume card must survive without reloading
// the remote feed just to recover title/context/artwork. Existing repositories
// that only implement ProgressRepository keep working unchanged.
type ProgressMetadataRepository interface {
	PutProgressWithMetadata(provider, accountID, mediaID string, positionMS, durationMS int64, contextID string, itemIndex int, completed bool, title, subtitle, cover, contextTitle string) error
}

// FolderCheckpointRepository optionally resolves a checkpoint within one exact source and folder.
type FolderCheckpointRepository interface {
	LatestFolderProgressMediaID(provider, accountID, contextID string) (string, bool, error)
}

// ContextProgressRepository is optional. It lets a fresh album start find an
// older unfinished checkpoint of another track in the same album, which the
// new playback must not bury in "Zuletzt gehört" (see progressGuard).
type ContextProgressRepository interface {
	HasUnfinishedProgressInContext(provider, accountID, contextID, exceptMediaID string) (bool, error)
}

// HW-001 lock rules (Blockierung des globalen Controller-Mutex während
// mpv.Load()) -- binding for every method below that touches the backend:
//
//  1. mu protects Controller state (st) and load coordination
//     (loadGeneration/loadCancel/desiredPaused), nothing else.
//  2. Slow backend I/O (above all backend.Load, also Snapshot/Pause/
//     Volume/Seek/Stop) never runs while mu is held.
//  3. Never hold mu and then wait for backendMu -- the only allowed
//     nesting is the reverse (see rule 8), and even that only ever holds
//     both for a non-blocking instant.
//  4. backendMu serializes every call into the backend (it owns
//     unsynchronized state, e.g. MPV's socket/process/decoder fields) --
//     at most one backend method is ever in flight.
//  5. Cancelling a load (loadCancel()) touches only in-memory Controller
//     state/context, never backendMu and never the backend itself.
//  6. No backend I/O from inside an ordinary mu-held critical section --
//     always release mu first (see the runBackend helper below).
//  7. A stale load (loadGeneration moved on while it ran) never commits
//     Controller state, success or error alike; a superseding Stop
//     already set the visible state, a superseding Play's own load sets
//     its own.
//  8. A stale load that nonetheless returned success cleans up the
//     backend it just started (backend.Stop()) before releasing
//     backendMu, so it can never run concurrently with -- or be mistaken
//     for -- whatever a superseding command loads next.
type Controller struct {
	folderCover       func(folderID string) string
	naturalEndSession uint64
	naturalEndValid   bool
	queueInterrupted  bool
	queueStopRevision uint64
	commandEpoch      uint64
	mu                sync.Mutex
	backendMu         sync.Mutex
	backend           audio.Backend
	lib               *library.Library
	st                Status
	progress          ProgressRepository
	profileSwitching  bool
	lastProgressSave  time.Time
	loadGeneration    atomic.Uint64
	speechOver        atomic.Bool // see SpeakOver
	loadCancel        context.CancelFunc
	// At most one outstanding kernel filesystem probe per kind of medium:
	// a hanging NAS does not block a stick.
	nasValidation, usbValidation chan struct{}
	desiredPaused                bool
	resumeAt                     func(string) int64
	streamTrouble                func()
	// guard keeps unsteered playback from overwriting or burying an older
	// checkpoint; see progress_policy.go. Protected by mu.
	guard progressGuard
	// mode holds shuffle, repeat and speed; see playmode.go. Protected by mu.
	mode playMode
}

// SetResumePosition supplies the position for tracks whose provider keeps it
// itself. fn is called with the Controller locked: it must return at once and
// must not call back into it.
func (c *Controller) SetResumePosition(fn func(trackID string) int64) {
	c.mu.Lock()
	c.resumeAt = fn
	c.mu.Unlock()
}

// SetStreamTroubleHandler registers fn, called when a network stream (radio,
// podcast, Audible, ARD Sounds, Jellyfin) fails to load or stalls waiting for
// data. fn must return at once and must not call back into the Controller;
// the server uses it to check the internet right away.
// SetFolderCover sets where a chosen picture of a folder is looked up. It is
// called with the player locked and must not call back into the player.
func (c *Controller) SetFolderCover(fn func(folderID string) string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.folderCover = fn
}

func (c *Controller) SetStreamTroubleHandler(fn func()) {
	c.mu.Lock()
	c.streamTrouble = fn
	c.mu.Unlock()
}

// remoteProvider reports whether a track streams from the network instead of
// the scanned local library.
func remoteProvider(provider string) bool {
	switch provider {
	case "radio", "podcast", "audible", "ard-sounds", "jellyfin", "audiobookshelf", "tidal", "optical":
		return true
	}
	return false
}

func New(lib *library.Library, b audio.Backend, maxVolume int) (*Controller, error) {
	return NewWithInitialVolume(lib, b, maxVolume, min(30, maxVolume))
}

// NewWithInitialVolume creates the player with the persisted box startup
// volume already present in controller state. This has to happen before the
// first media Load(): MPV receives c.st.Volume as its load-time volume, while
// calling backend.Volume() before MPV has been started is intentionally a
// no-op. The legacy New constructor keeps its historical 30% default for
// tests/callers that do not have persisted settings.
func NewWithInitialVolume(lib *library.Library, b audio.Backend, maxVolume, initialVolume int) (*Controller, error) {
	if maxVolume < 1 || maxVolume > 100 {
		return nil, errors.New("max_volume must be 1..100")
	}
	if initialVolume < 0 || initialVolume > maxVolume {
		return nil, errors.New("initial_volume must be between 0 and max_volume")
	}
	return &Controller{backend: b, lib: lib, st: Status{State: "stopped", Backend: b.Name(), Queue: []library.Track{}, Index: -1, Volume: initialVolume, MaxVolume: maxVolume}}, nil
}

// SetMaxVolume applies the box safety ceiling while media is playing.
// backendMu serializes with every mpv Load/Volume call; a simultaneous
// volume-up, track transition or Bluetooth/Spotify handoff cannot resurrect
// the old limit. If lowering the ceiling requires a backend write and it
// fails, the old ceiling remains active so Admin can demand a restart.
func (c *Controller) SetMaxVolume(maximum int) error {
	if maximum < 1 || maximum > 100 {
		return errors.New("max_volume must be 1..100")
	}
	c.backendMu.Lock()
	defer c.backendMu.Unlock()
	c.mu.Lock()
	previous := c.st.Volume
	target := min(previous, maximum)
	if target == previous {
		c.st.MaxVolume = maximum
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	if err := c.backend.Volume(c.heardVolume(target)); err != nil {
		return fmt.Errorf("apply reduced max volume: %w", err)
	}
	c.mu.Lock()
	c.st.MaxVolume = maximum
	c.st.Volume = target
	c.mu.Unlock()
	return nil
}

// SpeakOver makes the music quieter while the box speaks over it and brings it
// back afterwards. The box volume everybody sees stays what it is. It never
// waits: a title that loads slowly must not hold up the voice.
func (c *Controller) SpeakOver(speaking bool) {
	if c.speechOver.Swap(speaking) == speaking {
		return
	}
	go func() {
		c.backendMu.Lock()
		defer c.backendMu.Unlock()
		c.mu.Lock()
		volume := c.st.Volume
		c.mu.Unlock()
		// Two steps are heard as a fade, not as a jump. The second one asks
		// again, in case the voice has ended meanwhile.
		_ = c.backend.Volume((volume*8 + 9) / 10)
		time.Sleep(60 * time.Millisecond)
		_ = c.backend.Volume(c.heardVolume(volume))
	}()
}

func (c *Controller) heardVolume(volume int) int {
	if volume > 0 && c.speechOver.Load() {
		return max(1, volume*6/10)
	}
	return volume
}

// ResumeCurrentAt is only called by the explicit "Zuletzt gehört" route,
// after the chosen remote episode/book was loaded from the user's library.
// A fresh normal category start never calls this method.
func (c *Controller) ResumeCurrentAt(positionMS int64) error {
	if positionMS < 5000 {
		return nil
	}
	if positionMS > int64(7*24*time.Hour/time.Millisecond) {
		return errors.New("resume position outside supported range")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.st.State != "playing" && c.st.State != "paused" {
		return errors.New("no active media to resume")
	}
	gen := c.loadGeneration.Load()
	pos := float64(positionMS) / 1000
	current, _ := c.currentTrack()
	if !partContains(current, pos) {
		return errors.New("resume position outside the loaded part")
	}
	// Providers that resume by default already started at the checkpoint;
	// a second seek to the same place would only re-buffer the stream.
	if math.Abs(c.st.Position-pos) >= 2 {
		if err := c.runBackend(func() error { return c.backend.Seek(pos - partOffset(current)) }); err != nil {
			return err
		}
		if c.loadGeneration.Load() != gen {
			return errors.New("media changed during resume")
		}
		c.st.Position = pos
	}
	if t, ok := c.currentTrack(); ok {
		c.guard = progressGuard{key: progressKey(t.Provider, t.AccountID, t.ID), floorMS: positionMS}
	}
	return nil
}

// SaveCheckpoint persists the current position now, e.g. right before a
// provider push at shutdown. It uses the last polled position and never
// touches the backend.
func (c *Controller) SaveCheckpoint() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveProgressLocked(false)
}

func (c *Controller) SetProgressRepository(repo ProgressRepository) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.progress = repo
}

// SwitchProgressProfile checkpoints and clears the old queue before publishing
// the new profile. No transport command can race the repository transition.
func (c *Controller) SwitchProgressProfile(repo ProgressRepository, commit func() error) error {
	c.mu.Lock()
	if c.profileSwitching {
		c.mu.Unlock()
		return errors.New("profile switch in progress")
	}
	c.profileSwitching = true
	defer func() { c.profileSwitching = false; c.mu.Unlock() }()
	if err := c.saveProgressLocked(false); err != nil {
		return err
	}
	if len(c.st.Queue) > 0 || c.loadCancel != nil || c.st.State == "playing" || c.st.State == "paused" {
		if err := c.stopAndSettle(); err != nil {
			return err
		}
	}
	c.st.Queue = nil
	c.st.FolderID = ""
	c.st.Folder = ""
	c.st.Cover = ""
	c.st.Index = 0
	c.st.PlaybackSession++
	c.commandEpoch++
	c.naturalEndValid = false
	c.queueInterrupted = false
	c.guard = progressGuard{}
	c.mu.Unlock()
	err := commit()
	c.mu.Lock()
	if err == nil {
		c.progress = repo
	}
	return err
}
func (c *Controller) SetLibrary(lib *library.Library) {
	if lib == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lib = lib
}

// MediaIdentity avoids copying the whole playback queue during quota checks.
func (c *Controller) MediaIdentity() (state, folder, provider, track string, session uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, folder, session = c.st.State, c.st.FolderID, c.st.PlaybackSession
	if c.st.Index >= 0 && c.st.Index < len(c.st.Queue) {
		provider, track = c.st.Queue[c.st.Index].Provider, c.st.Queue[c.st.Index].ID
	}
	return
}

func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.st
	s.Queue = append([]library.Track{}, s.Queue...)
	return s
}

// QueueEndState is a bounded snapshot for the optional finish-album timer.
// Only natural final EOF, never manual stop/next or a decoder error, marks completion.
func (c *Controller) QueueEndState() (session uint64, state string, completed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st.PlaybackSession, c.st.State, c.naturalEndValid && c.naturalEndSession == c.st.PlaybackSession
}

// QueueEndArmState additionally identifies manual stops even when the
// same queue resumes before a remote-control monitor has polled it.
func (c *Controller) QueueEndArmState() (session, stopRevision uint64, state string, completed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st.PlaybackSession, c.queueStopRevision, c.st.State, c.naturalEndValid && c.naturalEndSession == c.st.PlaybackSession
}

func finiteStreamNaturalEOF(track library.Track, s audio.Snapshot) bool {
	switch track.Provider {
	case "radio":
		return false
	case "tidal", "audible", "podcast", "ard-sounds", "jellyfin", "audiobookshelf":
		// A dropped stream can also present EOF. Require the actual finite
		// stream part to reach its end; never infer a finish from a stopped flag.
		if s.Buffering || s.Duration <= 0 || s.Position <= 0 || math.IsNaN(s.Duration) || math.IsNaN(s.Position) || math.IsInf(s.Duration, 0) || math.IsInf(s.Position, 0) {
			return false
		}
		tolerance := math.Min(2, math.Max(0.1, s.Duration*0.02))
		return s.Position >= s.Duration-tolerance
	default:
		return true
	}
}

// VolumeLevels reads the current and maximum volume without copying the queue.
func (c *Controller) VolumeLevels() (volume, maximum int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st.Volume, c.st.MaxVolume
}

// Close cancels an in-flight load (HW-001: never waits out its old ~17s
// mpv deadline) and waits only for that load's own backendMu-held section
// to actually end before touching the backend itself -- see rule 3/8 above:
// a plain Lock/Unlock barrier on backendMu is enough, since whichever
// goroutine still owns it (a load's backend.Load/Seek/Pause call, or its
// own stale-success cleanup) always releases it again in bounded time once
// cancelled, never waiting on mu itself while holding it.
func (c *Controller) Close() error {
	c.mu.Lock()
	// HW001-REL-004: same reordering as load()/stopAndSettle() (HW001-REL-002)
	// and for the same reason -- bump the generation before cancelling, so
	// the old load's wakeup via ctx.Done() happens-after this Add is already
	// visible to it, not racing against it. The previous order let the old
	// load misread stale=false after being woken here and reach
	// failWithStop() a second time (reproduced: 25/10000 under -race),
	// which is exactly what this Close() barrier below assumes can no
	// longer happen once backendMu has been released once.
	c.loadGeneration.Add(1)
	if c.loadCancel != nil {
		c.loadCancel()
	}
	c.mu.Unlock()

	c.backendMu.Lock()
	c.backendMu.Unlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.saveProgressLocked(false)
	return c.backend.Close()
}

// activeTickInterval and pausedTickInterval are CORE-OPT-001's only tuned
// values. "playing" (and every other state -- stopped/error/loading are
// already a near-zero-cost immediate return inside Tick itself, measured at
// a negligible fraction of a percent CPU over a 2-minute idle window, not
// worth any extra stop/start timer complexity) keeps the original 500ms:
// EOF/auto-advance detection only happens via Tick's Snapshot poll, so a
// slower cadence here directly adds to the audible gap between tracks
// (measured: worst case one full tick interval, ~250ms on average).
// "paused" is the one state where Snapshot's result barely changes
// anything Status() doesn't already know: Pause/Seek/Resume commands
// (Execute) commit state, position and the resume-progress DB write
// synchronously themselves, never waiting on Tick -- a paused backend's
// position/duration are frozen by definition, and the player UI already
// freezes its own progress bar on the last known anchor without any local
// extrapolation the instant state isn't "playing" (see
// interpolatedPositionSeconds() in ui/qtquick/App.qml), so a slower
// confirmation poll here is not visible to the user. What a paused Tick
// still provides -- backend-crash detection and the existing throttled
// (10s) best-effort resume re-save -- only needs to stay inside a few
// seconds, not 500ms.
const (
	activeTickInterval = 500 * time.Millisecond
	pausedTickInterval = 2 * time.Second
)

// tickInterval is Run's adaptive-cadence decision, kept here (not inside
// Tick) so Tick's own semantics, return value and locking stay completely
// unchanged -- Run only ever observes Status() afterwards to decide the
// next wait, exactly like any other external caller would.
func tickInterval(state string) time.Duration {
	if state == "paused" {
		return pausedTickInterval
	}
	return activeTickInterval
}

// Run drives Tick on a single reused ticker (CORE-OPT-001: adaptive
// cadence via Ticker.Reset, never a second goroutine/ticker) for the
// Controller's whole lifetime. The ticker's period only ever changes
// after a tick has actually run and Status() is observed, so a state
// transition takes effect starting with the *next* tick -- correct, but
// not instantaneous: resuming from "paused" can see up to one stale
// (slow) tick before the ticker catches up and resets back to 500ms (see
// CORE-OPT-001's report for why this bounded lag is not user-visible).
func (c *Controller) Run(ctx context.Context) {
	t := time.NewTicker(activeTickInterval)
	defer t.Stop()
	current := activeTickInterval
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.Tick()
			if next := tickInterval(c.Status().State); next != current {
				t.Reset(next)
				current = next
			}
		}
	}
}

// runBackend runs fn against the backend while mu is released, serialized
// by backendMu (HW-001 rules 2/3/4/6). Caller must hold mu on entry; it is
// held again on return, whatever fn did.
func (c *Controller) runBackend(fn func() error) error {
	c.mu.Unlock()
	c.backendMu.Lock()
	err := fn()
	c.backendMu.Unlock()
	c.mu.Lock()
	return err
}

// failState sets the visible error state. Caller must hold mu; this never
// touches the backend itself (callers that also need a best-effort
// backend.Stop(), matching the pre-HW-001 fail()'s behavior, run it via
// runBackend first).
func (c *Controller) failState(err error) error {
	debuglog.Printf("player: error state: %v", err)
	c.st.State = "error"
	c.st.Error = err.Error()
	return err
}

// failWithStop mirrors the pre-HW-001 fail(): best-effort backend.Stop()
// (idempotent, its own error discarded, exactly as before) plus the visible
// error state. Caller must hold mu.
func (c *Controller) failWithStop(err error) error {
	_ = c.runBackend(func() error { return c.backend.Stop() })
	return c.failState(err)
}
func (c *Controller) currentTrack() (library.Track, bool) {
	if c.st.Index < 0 || c.st.Index >= len(c.st.Queue) {
		return library.Track{}, false
	}
	return c.st.Queue[c.st.Index], true
}
func (c *Controller) saveProgressLocked(completed bool) error {
	if c.progress == nil {
		return nil
	}
	// At EOF Tick() persists completed=true before settling to stopped.
	// A subsequent RFID/barcode album launch calls Execute("folder"), which
	// used to save the old stopped position with completed=false *before*
	// loading the first track. The final track then resumed at its very end.
	// Only active playback has a meaningful unfinished checkpoint to save.
	if c.st.State != "playing" && c.st.State != "paused" {
		return nil
	}
	t, ok := c.currentTrack()
	if !ok || t.ResumePolicy != "position" {
		return nil
	}
	provider := t.Provider
	if provider == "" {
		provider = "local"
	}
	if provider == "radio" {
		return nil
	}
	// Audible's account-wide is_finished state is authoritative. Reaching
	// the end locally must not invent a completion flag that disagrees with
	// the other Audible clients; the provider sync will import that state.
	if provider == "audible" {
		if policy, ok := c.progress.(interface{ AudibleCloudSync() bool }); !ok || policy.AudibleCloudSync() {
			completed = false
		}
	}
	position := int64(math.Round(c.st.Position * 1000))
	duration := int64(math.Round(c.st.Duration * 1000))
	if completed && duration > 0 {
		position = duration
	}
	if !c.guard.allows(progressKey(provider, t.AccountID, t.ID), position, completed) {
		return nil
	}
	var err error
	if rich, ok := c.progress.(ProgressMetadataRepository); ok {
		err = rich.PutProgressWithMetadata(
			provider, t.AccountID, t.ID, max(0, position), max(0, duration),
			c.st.FolderID, c.st.Index, completed,
			t.Title, c.st.Folder, c.st.Cover, c.st.Folder,
		)
	} else {
		err = c.progress.PutProgress(provider, t.AccountID, t.ID, max(0, position), max(0, duration), c.st.FolderID, c.st.Index, completed)
	}
	if err != nil {
		return err
	}
	c.lastProgressSave = time.Now()
	return nil
}

// load is the HW-001 centerpiece: Controller.mu is held on entry and on
// every return, but is released for the whole duration of the slow
// backend.Load() call (and the much shorter Seek/Pause follow-ups), so
// Status()/Stop/a superseding Play/Close stay responsive while it runs (see
// the lock rules on Controller). Every return after releasing mu first
// re-checks loadGeneration and discards (no state commit at all) if this
// attempt was superseded in the meantime -- rule 7.
func (c *Controller) load(index int, mode loadMode) error {
	t := c.st.Queue[index]
	debuglog.Printf("player: load %d/%d provider=%s track=%q path=%s", index+1, len(c.st.Queue), t.Provider, t.ID, debuglog.URL(t.Path))
	// Remote providers (radio, podcasts, Audible, ARD Sounds and Jellyfin)
	// point at validated http(s) streams rather than paths inside the scanned
	// local library. Their URLs are validated when the corresponding command
	// is accepted, so local path validation is deliberately skipped for those
	// providers. Nothing has touched the backend yet, so a plain state-only
	// failure is enough here.
	if !remoteProvider(t.Provider) && !detachableProvider(t.Provider) {
		if err := c.lib.Validate(t.Path); err != nil {
			return c.failState(err)
		}
	}
	// Claim a new generation *before* cancelling whatever load is still in
	// flight (if any) -- HW001-REL-002: cancelling the old load's ctx wakes
	// its blocked backend.Load() call asynchronously, on a goroutine that
	// may run concurrently with the rest of this function. Bumping the
	// generation first (while still ahead of that cancel in this
	// goroutine's own program order) means Go's memory model guarantees
	// the old load observes the new generation once its own ctx.Done()
	// wakes it -- a channel close happens-before the receive it unblocks,
	// and everything sequenced before that close (this Add) is therefore
	// visible too. Cancelling first (the previous order) left a real,
	// measured race: the old load could read loadGeneration before this
	// Add became visible to it and misidentify itself as still current.
	gen := c.loadGeneration.Add(1)
	if c.loadCancel != nil {
		c.loadCancel()
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if detachableProvider(t.Provider) {
		ctx, cancel = context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
	} else {
		ctx, cancel = context.WithCancel(context.Background())
	}
	c.loadCancel = cancel

	// CIFS and failing USB media can block path validation inside the kernel. Keep the controller
	// responsive, bound the wait, and never let a late result start playback.
	if detachableProvider(t.Provider) {
		probe := &c.nasValidation
		if t.Provider == "usb" {
			probe = &c.usbValidation
		}
		if *probe == nil {
			*probe = make(chan struct{}, 1)
		}
		slots := *probe
		select {
		case slots <- struct{}{}:
		default:
			cancel()
			c.loadCancel = nil
			return c.failState(detachedError(t.Provider))
		}
		lib, path := c.lib, t.Path
		result := make(chan error, 1)
		go func() {
			err := lib.Validate(path)
			<-slots
			result <- err
		}()
		c.mu.Unlock()
		err := awaitNASValidation(ctx, result, 3*time.Second)
		c.mu.Lock()
		if c.loadGeneration.Load() != gen {
			cancel()
			return nil
		}
		if err != nil {
			cancel()
			c.loadCancel = nil
			return c.failState(detachedError(t.Provider))
		}
	}

	if t.Seconds > 0 {
		t.Part = c.startedStream(t, mode)
		c.st.Queue[index].Part = t.Part
	}
	c.st.Index = index
	c.st.Position = partOffset(t)
	c.st.Duration = mediaDuration(t, 0)
	// §2: never let a previous radio station's stream-title metadata
	// linger on screen after switching tracks/stations -- Tick() repopulates
	// it from the fresh stream on the next poll if the new one sends any.
	c.st.NowPlaying = ""
	c.mode.fast = false // the player process of the new title starts at 1x
	c.publishPlayMode()
	volume := c.st.Volume
	path := streamPath(t)

	c.mu.Unlock()
	c.backendMu.Lock()
	var loadErr error
	if detachableProvider(t.Provider) && ctx.Err() != nil {
		loadErr = detachedError(t.Provider)
	} else {
		loadErr = c.backend.Load(ctx, path, c.heardVolume(volume))
	}
	if detachableProvider(t.Provider) && ctx.Err() != nil {
		if loadErr == nil {
			_ = c.backend.Stop()
		}
		loadErr = detachedError(t.Provider)
	}
	stale := c.loadGeneration.Load() != gen
	if stale && loadErr == nil {
		// A superseding command (Stop/Play B/Close) already moved the
		// generation on while this Load() was still running, but it
		// returned success anyway (e.g. it won its own race against the
		// cancellation signal) -- clean up the backend *before* releasing
		// backendMu (rule 8), so whatever superseded us can never be
		// stopped by this late cleanup: it hasn't been able to touch
		// backendMu yet, and by the time it does, this is already done.
		_ = c.backend.Stop()
	}
	c.backendMu.Unlock()
	c.mu.Lock()
	if stale {
		return nil
	}
	if loadErr != nil {
		// context.Canceled here (gen still current) would mean we were
		// cancelled without anything superseding us, which the cancel/gen
		// pairing above makes impossible in practice; treated as an
		// ordinary load failure regardless, so a real mpv error is never
		// silently swallowed.
		if remoteProvider(t.Provider) && t.Provider != "optical" && c.streamTrouble != nil {
			c.streamTrouble()
		}
		return c.failWithStop(loadErr)
	}

	// Album launches restore a checkpoint only when their caller selected
	// resume mode (UI folder reopening, "Zuletzt gehört", RFID resume).
	// Spoken-word single items resume by default (progress_policy.go).
	key := progressKey(t.Provider, t.AccountID, t.ID)
	c.guard = progressGuard{}
	var existingMS, resumeMS, durationMS int64
	if !mode.restart && c.progress != nil && t.ResumePolicy == "position" {
		wantResume := mode.resume || resumesByDefault(t.Provider) || mode.startMS > 0
		position, duration, completed, found, err := c.progress.GetProgress(normalizedProvider(t.Provider), t.AccountID, t.ID)
		if err != nil {
			if wantResume {
				return c.failWithStop(fmt.Errorf("load progress: %w", err))
			}
			// Without a resume the checkpoint only feeds the guard; playback
			// itself does not depend on it.
			log.Printf("player: checkpoint lookup failed: %v", err)
		}
		// Older versions could persist completed=false with position at EOF.
		// Never seek back into the last seconds of an already-finished item.
		if found && checkpointUsable(position, duration, completed) {
			existingMS, durationMS = position, duration
		}
		if wantResume {
			resumeMS = existingMS
			if mode.startMS >= minResumePositionMS {
				resumeMS = mode.startMS
			} else if resumeMS == minResumePositionMS {
				resumeMS = 0 // only a place in the queue, see leaveAtNextTrack
			}
		}
	} else if !mode.restart && t.Provider == "audiobookshelf" {
		// The server keeps this position per book and passes it in.
		resumeMS = mode.startMS
		if resumeMS == 0 && c.resumeAt != nil {
			resumeMS = c.resumeAt(t.ID)
		}
	}
	{
		if resumeMS > 0 && !partContains(t, float64(resumeMS)/1000) {
			// The checkpoint lies in another part of a long stream: this
			// part (next/previous/auto-advance) starts at its beginning.
			resumeMS = 0
		}
		if resumeMS > 0 {
			pos := float64(resumeMS) / 1000
			c.mu.Unlock()
			c.backendMu.Lock()
			seekErr := c.backend.Seek(pos - partOffset(t))
			staleSeek := c.loadGeneration.Load() != gen
			c.backendMu.Unlock()
			c.mu.Lock()
			if staleSeek {
				return nil
			}
			if seekErr != nil {
				return c.failWithStop(seekErr)
			}
			c.st.Position = pos
			if durationMS > 0 {
				c.st.Duration = mediaDuration(t, float64(durationMS)/1000)
			}
		}
	}
	switch {
	case mode.restart:
	case resumeMS > 0:
		// A stream can briefly report a stale position right after the
		// resume seek; it must not overwrite the checkpoint it resumed.
		c.guard = progressGuard{key: key, floorMS: resumeMS}
	case mode.fresh:
		c.guard = progressGuard{key: key, floorMS: existingMS}
		if repo, ok := c.progress.(ContextProgressRepository); ok && c.st.FolderID != "" && c.st.FolderID != t.ID {
			buried, err := repo.HasUnfinishedProgressInContext(normalizedProvider(t.Provider), t.AccountID, c.st.FolderID, t.ID)
			if err == nil && buried {
				c.guard.holdMS = FreshStartHoldMS
			}
		}
		if c.guard.floorMS == 0 && c.guard.holdMS == 0 {
			c.guard = progressGuard{}
		}
	}

	c.st.State = "playing"
	if c.desiredPaused {
		// Pause arrived while this load was still in flight (see Execute's
		// "pause"/"toggle" handling): honor it now instead of ever
		// reporting State=="playing" with the backend actually playing.
		c.desiredPaused = false
		c.mu.Unlock()
		c.backendMu.Lock()
		pauseErr := c.backend.Pause(true)
		stalePause := c.loadGeneration.Load() != gen
		c.backendMu.Unlock()
		c.mu.Lock()
		if stalePause {
			return nil
		}
		if pauseErr == nil {
			c.st.State = "paused"
		}
		// A pause failure here is deliberately swallowed: the load itself
		// succeeded, and downgrading that success to a load error over an
		// unrelated pause failure would be a worse outcome than staying
		// "playing".
	}
	c.st.Error = ""
	c.loadCancel = nil
	c.lastProgressSave = time.Now()
	if mode.restart {
		// Clear the old checkpoint for the restarted item immediately.
		// Otherwise a third scan before the 10s progress tick could resume
		// the position from *before* the explicit restart.
		_ = c.saveProgressLocked(false)
	}
	return nil
}

// Tick polls the backend every 500ms (via Run). HW-001 rule 2/3/6 apply
// here exactly as in load(): mu is released for the Snapshot() call, and
// the result is discarded if loadGeneration moved on while it ran (e.g. a
// Next/Stop/Play command started its own load concurrently) -- see the
// lock rules on Controller. If a load is already in flight, this tick is
// skipped entirely rather than queuing behind backendMu: the in-flight
// load's own commit already brings state up to date once it finishes, and
// calling Snapshot() on a backend mid-transition (or already torn down by
// a cancellation) would misreport a normal transition as a Tick error.
func (c *Controller) Tick() {
	c.mu.Lock()
	if c.profileSwitching || (c.st.State != "playing" && c.st.State != "paused") || c.loadCancel != nil {
		c.mu.Unlock()
		return
	}
	gen := c.loadGeneration.Load()
	commandEpoch := c.commandEpoch
	radio, remote := false, false
	track, _ := c.currentTrack()
	radio = track.Provider == "radio"
	remote = remoteProvider(track.Provider)
	trouble := c.streamTrouble
	if c.mode.fast && time.Now().After(c.mode.speedUntil) {
		if err := c.setFast(false); err != nil {
			log.Printf("player: back to normal speed: %v", err)
		}
	}
	c.mu.Unlock()

	c.backendMu.Lock()
	s, snapErr := c.backend.Snapshot()
	c.backendMu.Unlock()
	if remote && s.Buffering && !s.Paused && snapErr == nil && trouble != nil {
		trouble()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loadGeneration.Load() != gen {
		return
	}
	if snapErr != nil {
		c.queueInterrupted = true
		// The backend died (crash, or SIGTERM reaching mpv first during
		// shutdown, audit FINDING-017). Keep the last polled position; the
		// error state below would make every later save a no-op.
		_ = c.saveProgressLocked(false)
		_ = c.failWithStop(snapErr)
		return
	}
	if radio {
		// mpv may expose a moving/buffer-derived duration even for an endless
		// Icecast/Shoutcast stream. That is not a meaningful seekable media
		// duration, so Radio is always normalized to a true live stream here.
		c.st.Position = 0
		c.st.Duration = 0
	} else {
		c.st.Position = s.Position + partOffset(track)
		c.st.Duration = mediaDuration(track, s.Duration)
	}
	c.st.NowPlaying = s.NowPlaying
	if s.Ended {
		if !finiteStreamNaturalEOF(track, s) {
			c.queueInterrupted = true
		}
		// The end of a part of a long stream is not the end of the media.
		_ = c.saveProgressLocked(track.Part == nil || c.st.Index+1 >= len(c.st.Queue))
		next := -1
		if !c.spinning(c.st.Position-partOffset(track), s.Duration) {
			next = c.following(true)
		}
		if next >= 0 {
			log.Printf("player: chapter ended; advancing from %d to %d of %d", c.st.Index+1, next+1, len(c.st.Queue))
			if err := c.load(next, loadMode{}); err != nil {
				log.Printf("player: chapter auto-advance failed: %s", err)
			}
		} else {
			whole := c.adjacent(1) < 0
			log.Printf("player: chapter %d of %d ended; queue stopped", c.st.Index+1, len(c.st.Queue))
			if err := c.runBackend(func() error { return c.backend.Stop() }); err == nil && c.loadGeneration.Load() == gen {
				if !whole {
					c.leaveAtNextTrack()
				}
				c.st.State = "stopped"
				c.naturalEndSession = c.st.PlaybackSession
				c.naturalEndValid = whole && c.commandEpoch == commandEpoch && !c.queueInterrupted
			}
		}
	} else {
		// A paused player must not refresh updated_at every ten seconds:
		// doing so pushed an untouched local album back to the top of Resume.
		if !s.Paused && c.st.State == "playing" && time.Since(c.lastProgressSave) >= 10*time.Second {
			_ = c.saveProgressLocked(false)
		}
		if s.Paused {
			if c.st.State == "playing" {
				log.Printf("player: backend reported an unexpected pause without a playback command (chapter=%d of %d)", c.st.Index+1, len(c.st.Queue))
			}
			c.st.State = "paused"
		} else {
			c.st.State = "playing"
		}
	}
}

// validateStreamURL enforces the same http/https-only, non-empty-host
// policy as server.validateRadioStreamURL, independently, at this layer:
// POST /api/command hands a raw Command straight to Execute without going
// through the Store-backed, admin-only PlaybackTarget resolution (see
// server.ExecutePlaybackTarget), so any client that can reach the
// player's everyday command endpoint could otherwise set Action="radio"
// with an arbitrary scheme (file://, or anything else mpv understands)
// instead of only a real stream URL. This is deliberately not shared code
// with server.validateRadioStreamURL -- core must not import server -- but
// keep both in sync if the allowed scheme set ever changes.
func validateStreamURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("stream_url is required")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid stream url: %w", err)
	}
	switch parsed.Scheme {
	case "http", "https":
	default:
		return fmt.Errorf("stream url must use http or https, not %q", parsed.Scheme)
	}
	if strings.TrimSpace(parsed.Hostname()) == "" {
		return errors.New("stream url must have a host")
	}
	return nil
}

// startSession records only explicit new selections, not automatic
// next-track changes inside load(). Called with c.mu held, like Execute().
func (c *Controller) startSession(index int, mode loadMode) error {
	c.resetPlayMode()
	if err := c.load(index, mode); err != nil {
		return err
	}
	c.st.PlaybackSession++
	c.queueInterrupted = false
	return nil
}

var opticalDevicePattern = regexp.MustCompile("^sr(?:0|[1-9][0-9]?)$")

func (c *Controller) Execute(cmd Command) (err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.profileSwitching {
		return errors.New("profile switch in progress")
	}
	switch cmd.Action {
	case "volume", "shuffle", "repeat", "fast":
	default:
		c.commandEpoch++
		c.naturalEndValid = false
	}
	if cmd.OnlyIfUnstarted && (c.st.PlaybackSession != 0 || c.loadGeneration.Load() != 0 || c.loadCancel != nil) {
		return errors.New("startup restore superseded by playback")
	}
	if debuglog.Enabled() {
		// Runs before the unlock above: c.st is still guarded.
		defer func() {
			debuglog.Printf("player: %s folder=%q item=%d value=%g url=%s -> state=%s index=%d err=%v",
				cmd.Action, cmd.FolderID, cmd.ItemIndex, cmd.Value, debuglog.URL(cmd.StreamURL), c.st.State, c.st.Index, err)
		}()
	}
	// An optical-only transport action must not affect another audio source.
	if strings.HasPrefix(cmd.Action, "optical_") {
		if cmd.OpticalDevice != "" && c.st.FolderID != "optical:"+cmd.OpticalDevice {
			return errors.New("another optical drive is active")
		}
		if c.st.Index < 0 || c.st.Index >= len(c.st.Queue) || c.st.Queue[c.st.Index].Provider != "optical" || c.st.State == "stopped" {
			return errors.New("audio CD is not the active source")
		}
		switch cmd.Action {
		case "optical_seek":
			cmd.Action = "seek"
		case "optical_toggle":
			cmd.Action = "toggle"
		case "optical_next":
			cmd.Action = "next"
		case "optical_previous":
			cmd.Action = "previous"
		case "optical_stop":
			cmd.Action = "stop"
		default:
			return errors.New("unknown optical transport")
		}
	}
	if math.IsNaN(cmd.Value) || math.IsInf(cmd.Value, 0) {
		return errors.New("invalid value")
	}
	switch cmd.Action {
	case "optical":
		// Optical media can only be initiated by server-internal command fields.
		if !opticalDevicePattern.MatchString(cmd.OpticalDevice) || cmd.OpticalFirst < 1 || cmd.OpticalLast > 99 ||
			cmd.OpticalFirst > cmd.OpticalLast || cmd.OpticalTrack < cmd.OpticalFirst || cmd.OpticalTrack > cmd.OpticalLast {
			return errors.New("invalid optical drive or audio CD track range")
		}
		_ = c.saveProgressLocked(false)
		c.st.FolderID = "optical:" + cmd.OpticalDevice
		c.st.Folder = "Audio-CD"
		if cmd.OpticalAlbum != "" {
			c.st.Folder = cmd.OpticalAlbum
		}
		c.st.Cover = ""
		c.st.Queue = make([]library.Track, 0, cmd.OpticalLast-cmd.OpticalFirst+1)
		for i := cmd.OpticalFirst; i <= cmd.OpticalLast; i++ {
			title := fmt.Sprintf("Titel %d", i)
			if j := i - cmd.OpticalFirst; j < len(cmd.OpticalTrackTitles) && strings.TrimSpace(cmd.OpticalTrackTitles[j]) != "" {
				title = cmd.OpticalTrackTitles[j]
			}
			c.st.Queue = append(c.st.Queue, library.Track{
				ID:    fmt.Sprintf("cd:%s:%02d", cmd.OpticalDevice, i),
				Title: title, Provider: "optical",
				Path:     fmt.Sprintf("cdda:///dev/%s/track/%d", cmd.OpticalDevice, i),
				Metadata: library.MediaMetadata{Title: title, Artist: cmd.OpticalArtist, Album: cmd.OpticalAlbum},
			})
		}
		return c.startSession(cmd.OpticalTrack-cmd.OpticalFirst, loadMode{fresh: true, restart: true})
	case "radio":
		if err := validateStreamURL(cmd.StreamURL); err != nil {
			return err
		}
		_ = c.saveProgressLocked(false)
		c.st.FolderID = ""
		c.st.Folder = cmd.Title
		c.st.Cover = cmd.Cover
		c.st.Queue = []library.Track{{ID: cmd.TrackID, Title: cmd.Title, Provider: "radio", Path: cmd.StreamURL}}
		return c.startSession(0, loadMode{restart: cmd.Restart, fresh: true, startMS: cmd.StartMS})
	case "podcast":
		if err := validateStreamURL(cmd.StreamURL); err != nil {
			return err
		}
		if strings.TrimSpace(cmd.TrackID) == "" {
			return errors.New("podcast track_id is required")
		}
		_ = c.saveProgressLocked(false)
		c.st.FolderID = strings.TrimSpace(cmd.ContextID)
		c.st.Folder = strings.TrimSpace(cmd.ContextTitle)
		if c.st.Folder == "" {
			c.st.Folder = "Podcast"
		}
		c.st.Cover = cmd.Cover
		c.st.Queue = []library.Track{{
			ID: cmd.TrackID, Title: cmd.Title, Provider: "podcast",
			ResumePolicy: "position", Path: cmd.StreamURL,
		}}
		return c.startSession(0, loadMode{restart: cmd.Restart, fresh: true, startMS: cmd.StartMS})
	case "jellyfin":
		if len(cmd.Queue) > 0 {
			return c.loadServerQueue(cmd)
		}
		if err := validateStreamURL(cmd.StreamURL); err != nil {
			return err
		}
		if strings.TrimSpace(cmd.TrackID) == "" {
			return errors.New("jellyfin track_id is required")
		}
		_ = c.saveProgressLocked(false)
		c.st.FolderID = strings.TrimSpace(cmd.ContextID)
		c.st.Folder = strings.TrimSpace(cmd.ContextTitle)
		if c.st.Folder == "" {
			c.st.Folder = "Jellyfin"
		}
		c.st.Cover = cmd.Cover
		c.st.Queue = []library.Track{{
			ID: cmd.TrackID, Title: cmd.Title, Provider: "jellyfin",
			ResumePolicy: "position", Path: cmd.StreamURL,
		}}
		return c.startSession(0, loadMode{restart: cmd.Restart, fresh: true, startMS: cmd.StartMS})
	case "audiobookshelf", "tidal":
		return c.loadServerQueue(cmd)
	case "ard-sounds":
		if err := validateStreamURL(cmd.StreamURL); err != nil {
			return err
		}
		if strings.TrimSpace(cmd.TrackID) == "" {
			return errors.New("ARD Sounds track_id is required")
		}
		_ = c.saveProgressLocked(false)
		c.st.FolderID = strings.TrimSpace(cmd.ContextID)
		c.st.Folder = strings.TrimSpace(cmd.ContextTitle)
		if c.st.Folder == "" {
			c.st.Folder = "ARD Sounds"
		}
		c.st.Cover = cmd.Cover
		c.st.Queue = []library.Track{{
			ID: cmd.TrackID, Title: cmd.Title, Provider: "ard-sounds",
			ResumePolicy: "position", Path: cmd.StreamURL,
		}}
		return c.startSession(0, loadMode{restart: cmd.Restart, fresh: true, startMS: cmd.StartMS})
	case "audible":
		if err := validateStreamURL(cmd.StreamURL); err != nil {
			return err
		}
		if strings.TrimSpace(cmd.TrackID) == "" {
			return errors.New("audible track_id is required")
		}
		for _, part := range cmd.Parts {
			if err := validateStreamURL(part.URL); err != nil {
				return err
			}
		}
		_ = c.saveProgressLocked(false)
		c.st.FolderID = strings.TrimSpace(cmd.ContextID)
		if c.st.FolderID == "" {
			c.st.FolderID = strings.TrimSpace(cmd.TrackID)
		}
		c.st.Folder = strings.TrimSpace(cmd.ContextTitle)
		if c.st.Folder == "" {
			c.st.Folder = "Audible"
		}
		c.st.Cover = cmd.Cover
		c.st.Queue = []library.Track{{
			ID: cmd.TrackID, Title: cmd.Title, Provider: "audible",
			ResumePolicy: "position", Path: cmd.StreamURL,
		}}
		index := 0
		if len(cmd.Parts) > 1 {
			c.st.Queue = c.st.Queue[:0]
			for i := range cmd.Parts {
				c.st.Queue = append(c.st.Queue, library.Track{
					ID: cmd.TrackID, Title: cmd.Title, Provider: "audible",
					ResumePolicy: "position", Path: cmd.Parts[i].URL, Part: &cmd.Parts[i].StreamPart,
				})
			}
			if !cmd.Restart {
				index = max(0, c.partIndex(float64(cmd.StartMS)/1000))
			}
		}
		return c.startSession(index, loadMode{restart: cmd.Restart, fresh: true, startMS: cmd.StartMS})
	case "folder", "resume", "single":
		f, ok := c.lib.Folder(cmd.FolderID)
		if !ok || len(f.Tracks) == 0 {
			if cmd.ExpectedTrackID != "" {
				return ErrLibrarySelectionChanged
			}
			return errors.New("unknown or empty folder")
		}
		index := 0
		if cmd.Action == "resume" || cmd.Action == "single" {
			index = cmd.ItemIndex
			if cmd.TrackID != "" {
				// The title list on screen can be older than the library.
				index = slices.IndexFunc(f.Tracks, func(t library.Track) bool { return t.ID == cmd.TrackID })
			}
			if index < 0 || index >= len(f.Tracks) {
				if cmd.ExpectedTrackID != "" {
					return ErrLibrarySelectionChanged
				}
				return errors.New("selected item is outside the folder")
			}
		}
		if cmd.ExpectedTrackID != "" && (f.Tracks[index].ID != cmd.ExpectedTrackID || (cmd.ExpectedTrackRevision != "" && f.Tracks[index].IndexedRevision != cmd.ExpectedTrackRevision)) {
			return ErrLibrarySelectionChanged
		}
		_ = c.saveProgressLocked(false)
		resume := cmd.Action == "resume"
		if cmd.Action == "folder" && cmd.ResumeFolder && !cmd.Restart && f.Kind != "playlist" && cmd.ExpectedTrackID == "" {
			first := f.Tracks[0]
			provider := normalizedProvider(first.Provider)
			if repo, ok := c.progress.(FolderCheckpointRepository); ok && (provider == "local" || detachableProvider(provider)) {
				mediaID, found, err := repo.LatestFolderProgressMediaID(provider, first.AccountID, f.ID)
				if err != nil {
					return fmt.Errorf("lookup folder checkpoint: %w", err)
				}
				if found {
					for i, track := range f.Tracks {
						if track.ID == mediaID && normalizedProvider(track.Provider) == provider && track.AccountID == first.AccountID {
							index, resume = i, true
							break
						}
					}
				}
			}
		}
		c.st.FolderID = f.ID
		c.st.Folder = f.Name
		c.st.Cover = strings.TrimSpace(cmd.Cover)
		if c.st.Cover == "" {
			c.st.Cover = f.Cover
		}
		// A picture chosen or found for the folder replaces the folder's own,
		// also where the caller passed that one.
		if c.folderCover != nil && (c.st.Cover == f.Cover || cmd.Cover == "") {
			if chosen := c.folderCover(f.ID); chosen != "" {
				c.st.Cover = chosen
			}
		}
		c.st.Queue = append([]library.Track{}, f.Tracks...)
		if cmd.Action == "single" {
			c.st.Queue = []library.Track{f.Tracks[index]}
			return c.startSession(0, loadMode{restart: true})
		}
		return c.startSession(index, loadMode{restart: cmd.Restart, resume: resume, fresh: !resume, startMS: cmd.StartMS})
	case "select_track":
		// Keep the current queue and context. Never trust a client-provided
		// index without checking the active session under the controller lock.
		if cmd.ExpectedSession == nil || *cmd.ExpectedSession != c.st.PlaybackSession ||
			cmd.FolderID == "" || cmd.FolderID != c.st.FolderID ||
			(c.st.State != "playing" && c.st.State != "paused") {
			return errors.New("playback changed; refresh the title list")
		}
		if len(c.st.Queue) < 2 || cmd.ItemIndex < 0 || cmd.ItemIndex >= len(c.st.Queue) {
			return errors.New("track index outside the current queue")
		}
		_ = c.saveProgressLocked(false)
		// A deliberate title choice starts at its beginning, not at a stale
		// per-track resume checkpoint; following Next uses the same queue.
		return c.load(cmd.ItemIndex, loadMode{restart: true})
	case "volume", "volume_delta":
		// CORE-REL-003: the old code read c.st.Volume, clamped, released mu
		// for the backend call, then blindly committed that locally computed
		// value -- a second concurrent volume/volume_delta could run its own
		// full read-clamp-commit in between, and a delayed first commit could
		// then overwrite an already-correct, already-saturated later value
		// (reproduced: ~0.6% of runs under -race with 8 goroutines hammering
		// volume_delta). backendMu (held for the whole closure below, per
		// runBackend) is now the linearization point for the entire
		// read-latest-state -> clamp -> backend call -> commit sequence, not
		// just the backend call: a second volume command cannot even start
		// reading c.st.Volume until this one's commit has already happened,
		// because runBackend doesn't release backendMu until this closure
		// returns. mu is still never held across the backend.Volume() call
		// itself (rule 2/6) -- only briefly, nested inside the already-held
		// backendMu, to read/clamp and later to commit; rule 3 explicitly
		// allows exactly this nesting direction ("the only allowed nesting is
		// the reverse"), never the forbidden mu-then-backendMu one.
		isDelta := cmd.Action == "volume_delta"
		delta := cmd.Value
		err := c.runBackend(func() error {
			c.mu.Lock()
			v := delta
			if isDelta {
				v += float64(c.st.Volume)
			}
			v = math.Max(0, math.Min(float64(c.st.MaxVolume), v))
			target := int(v)
			c.mu.Unlock()

			if berr := c.backend.Volume(c.heardVolume(target)); berr != nil {
				return berr
			}

			c.mu.Lock()
			c.st.Volume = target
			c.mu.Unlock()
			return nil
		})
		if err != nil {
			return c.failState(err)
		}
		return nil
	case "stop":
		if cmd.ExpectedSession != nil && *cmd.ExpectedSession != c.st.PlaybackSession {
			return errors.New("playback session changed before stop")
		}
		return c.stopAndSettle()
	case "shuffle":
		return c.setShuffle(cmd.Value != 0)
	case "repeat":
		return c.setRepeat(cmd.Mode)
	case "fast":
		return c.setFast(cmd.Value != 0)
	case "play", "pause", "toggle", "next", "previous", "seek":
		if len(c.st.Queue) == 0 {
			return errors.New("queue is empty")
		}
	default:
		return fmt.Errorf("unknown action %q", cmd.Action)
	}
	switch cmd.Action {
	case "next":
		_ = c.saveProgressLocked(false)
		next := c.following(false)
		if next < 0 {
			return c.stopAndSettle()
		}
		return c.load(next, loadMode{})
	case "previous":
		_ = c.saveProgressLocked(false)
		// Explicit navigation. On the first (or only) item, "previous" has
		// always meant "from the beginning" -- it now says so explicitly
		// instead of depending on the provider's resume default.
		previous := c.adjacent(-1)
		if previous < 0 {
			previous = max(0, c.st.Index)
		}
		return c.load(previous, loadMode{restart: previous == c.st.Index})
	case "seek":
		if c.st.State != "playing" && c.st.State != "paused" {
			return errors.New("player is not active")
		}
		if c.st.Duration <= 0 {
			return errors.New("duration not available yet")
		}
		pos := math.Max(0, math.Min(c.st.Duration, cmd.Value))
		if current, _ := c.currentTrack(); current.Seconds > 0 || !partContains(current, pos) {
			// Another part of a long stream: load it, then seek inside.
			// A stream made while it plays starts anew at the position.
			index, mode := c.st.Index, loadMode{restart: true, streamAt: pos}
			if current.Seconds <= 0 {
				index = c.partIndex(pos)
			}
			if index < 0 {
				return errors.New("seek position outside the media")
			}
			c.desiredPaused = c.st.State == "paused"
			// load claims exactly the next generation (mu is held until it
			// does); anything later means a newer command superseded this
			// seek, which must then not seek inside that command's media.
			claimed := c.loadGeneration.Load() + 1
			if err := c.load(index, mode); err != nil {
				return err
			}
			if c.loadGeneration.Load() != claimed || (c.st.State != "playing" && c.st.State != "paused") {
				return nil
			}
		}
		target, _ := c.currentTrack()
		// CONTROLLER-AUDIT-001: capture the generation before releasing mu
		// for the backend call, exactly like load()'s own internal
		// resume-seek sub-path already does -- a concurrent next/previous/
		// EOF-auto-advance can load a different track while this Seek() is
		// in flight, and a blind post-call commit would then write the old
		// track's seek position onto the new track's state and persist it
		// as the new track's resume position.
		gen := c.loadGeneration.Load()
		if err := c.runBackend(func() error { return c.backend.Seek(pos - partOffset(target)) }); err != nil {
			return c.failState(err)
		}
		if c.loadGeneration.Load() != gen {
			return nil
		}
		c.st.Position = pos
		// An explicit seek in either direction is the user's decision.
		c.guard = progressGuard{}
		_ = c.saveProgressLocked(false)
		return nil
	case "pause":
		if cmd.ExpectedSession != nil && *cmd.ExpectedSession != c.st.PlaybackSession {
			return errors.New("playback session changed before pause")
		}
		if c.st.State != "playing" {
			return nil
		}
	}
	paused := cmd.Action == "pause" || (cmd.Action == "toggle" && c.st.State == "playing")
	if c.st.State == "stopped" || c.st.State == "error" {
		return c.load(max(0, c.st.Index), loadMode{})
	}
	if paused && c.loadCancel != nil {
		// A load is already in flight for some other reason (Next/Previous/
		// EOF-auto-advance while the previous track was still "playing").
		// Don't block this command behind that unrelated load's backendMu,
		// and don't pause a backend that hasn't finished loading yet --
		// record the intent; load()'s own commit applies it (see §13).
		c.desiredPaused = true
		return nil
	}
	if err := c.runBackend(func() error { return c.backend.Pause(paused) }); err != nil {
		return c.failState(err)
	}
	if paused {
		c.st.State = "paused"
		_ = c.saveProgressLocked(false)
	} else {
		c.st.State = "playing"
		c.desiredPaused = false
	}
	return nil
}

// stopAndSettle implements "stop" (both the explicit command and
// next-past-last-track): it cancels any in-flight load and claims a new
// generation *before* releasing mu, so that load is superseded almost
// immediately (rule 5/7) rather than running to its own backend.Stop() only
// once it would have finished anyway. The actual backend.Stop() then simply
// waits for that load's bounded cancellation cleanup to release backendMu,
// never its old multi-second load deadline. If a newer command (another
// Stop, or a fresh Play) takes over generation while this one was waiting
// on backendMu, this call commits nothing and leaves the newer command's own
// result as authoritative.
func (c *Controller) stopAndSettle() error {
	c.queueStopRevision++
	_ = c.saveProgressLocked(false)
	// HW001-REL-002: generation bump before cancel, same reasoning as load()
	// above -- the old load's wakeup via ctx.Done() must happen-after this
	// Add is visible to it, not race against it.
	gen := c.loadGeneration.Add(1)
	if c.loadCancel != nil {
		c.loadCancel()
		c.loadCancel = nil
	}
	err := c.runBackend(func() error { return c.backend.Stop() })
	if c.loadGeneration.Load() != gen {
		return nil
	}
	if err != nil {
		return c.failState(err)
	}
	c.st.State = "stopped"
	c.st.Position = 0
	c.st.Duration = 0
	c.st.NowPlaying = ""
	c.st.Error = ""
	return nil
}

// loadServerQueue starts a queue only the server can build: it is not part of
// the JSON. The caller holds the lock.
func (c *Controller) loadServerQueue(cmd Command) error {
	// Only the server can build this queue: it is not part of the JSON.
	if cmd.ItemIndex < 0 || cmd.ItemIndex >= len(cmd.Queue) {
		return errors.New(cmd.Action + " queue is required")
	}
	for _, t := range cmd.Queue {
		if err := validateStreamURL(t.Path); err != nil {
			return err
		}
	}
	_ = c.saveProgressLocked(false)
	c.st.FolderID = strings.TrimSpace(cmd.ContextID)
	c.st.Folder = strings.TrimSpace(cmd.ContextTitle)
	c.st.Cover = cmd.Cover
	c.st.Queue = append([]library.Track(nil), cmd.Queue...)
	return c.startSession(cmd.ItemIndex, loadMode{restart: cmd.Restart, fresh: true, startMS: cmd.StartMS})
}
