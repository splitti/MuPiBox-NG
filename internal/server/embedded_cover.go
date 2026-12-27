package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"mupibox/internal/library"
)

// Embedded cover art is never read by the library scan (it used to be most
// of the scan's NAS traffic). A folder without an image file whose audio
// carries a picture gets Cover=/api/cover/ID; the picture itself is
// extracted on the first request or by a low-priority background queue that
// waits until no NAS scan is running. Results live in the artwork cache.
const (
	embeddedCoverMaxBytes     = 5 << 20 // artwork cache limit
	embeddedCoverConcurrency  = 2       // NAS-friendly; requests and queue share it
	embeddedCoverRetryAfter   = 10 * time.Minute
	embeddedCoverPrefetchGap  = 100 * time.Millisecond
	embeddedCoverBusyPollTime = 2 * time.Second
	embeddedCoverCandidates   = 3 // tracks tried per folder before the default cover
	// embeddedCoverFailedMax caps the remembered failures (a few hundred
	// KiB). Beyond it the oldest failure is forgotten early, which only
	// means that file may be read once more before its retry window ends.
	embeddedCoverFailedMax = 1024
)

// embeddedCoverFailure is one remembered failure, oldest first in
// embeddedCoverState.failedRing.
type embeddedCoverFailure struct {
	version string
	at      time.Time
}

type embeddedCoverCall struct {
	done        chan struct{}
	path        string // cached file, when the artwork cache is available
	data        []byte // otherwise the image itself
	contentType string
	err         error
}

type embeddedCoverState struct {
	init    sync.Once
	trigger chan struct{}
	slots   chan struct{}
	mu      sync.Mutex
	calls   map[string]*embeddedCoverCall
	failed  map[string]time.Time
	// failedRing holds the failures in the order they happened. All share
	// one retry window, so this is also the order in which they expire, and
	// cleanup only ever looks at the oldest end. Allocated on the first
	// failure.
	failedRing  []embeddedCoverFailure
	failedHead  int
	failedCount int
}

func (a *API) embeddedCoverRuntime() *embeddedCoverState {
	s := &a.embeddedCovers
	s.init.Do(func() {
		s.trigger = make(chan struct{}, 1)
		s.slots = make(chan struct{}, embeddedCoverConcurrency)
		s.calls = map[string]*embeddedCoverCall{}
		s.failed = map[string]time.Time{}
	})
	return s
}

// embeddedCover returns the cover of an audio file inside lib, extracting it
// at most once per file version even for concurrent callers.
func (a *API) embeddedCover(ctx context.Context, lib *library.Library, audioPath string) (*embeddedCoverCall, error) {
	if err := lib.Validate(audioPath); err != nil {
		return nil, err
	}
	info, err := os.Stat(audioPath)
	if err != nil {
		return nil, err
	}
	version := audioPath + "\x00" + strconv.FormatInt(info.Size(), 10) + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
	cacheKey := "embedded-cover:" + version
	if a.ArtworkCache != nil {
		if path := a.ArtworkCache.CachedPath(cacheKey); path != "" {
			return &embeddedCoverCall{path: path}, nil
		}
	}
	s := a.embeddedCoverRuntime()
	s.mu.Lock()
	if failedAt, ok := s.failed[version]; ok && time.Since(failedAt) < embeddedCoverRetryAfter {
		s.mu.Unlock()
		return nil, library.ErrNoEmbeddedPicture
	}
	call, running := s.calls[version]
	if !running {
		call = &embeddedCoverCall{done: make(chan struct{})}
		s.calls[version] = call
	}
	s.mu.Unlock()
	if !running {
		go a.extractEmbeddedCover(s, call, version, cacheKey, audioPath)
	}
	select {
	case <-call.done:
		return call, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *API) extractEmbeddedCover(s *embeddedCoverState, call *embeddedCoverCall, version, cacheKey, audioPath string) {
	s.slots <- struct{}{}
	data, contentType, err := library.ReadEmbeddedPicture(audioPath, embeddedCoverMaxBytes)
	<-s.slots
	if err == nil && a.ArtworkCache != nil {
		if path, putErr := a.ArtworkCache.Put(cacheKey, data, contentType); putErr == nil {
			call.path = path
			data = nil
		}
	}
	call.data, call.contentType, call.err = data, contentType, err
	s.mu.Lock()
	delete(s.calls, version)
	if err != nil {
		s.rememberFailureLocked(version, time.Now())
	}
	s.mu.Unlock()
	close(call.done)
}

// rememberFailureLocked suppresses retries of version for
// embeddedCoverRetryAfter. Expired failures are dropped from the oldest end
// first, and at most embeddedCoverFailedMax are kept, so memory stays fixed
// however many broken files the library offers. Amortized O(1); s.mu held.
func (s *embeddedCoverState) rememberFailureLocked(version string, now time.Time) {
	if s.failedRing == nil {
		s.failedRing = make([]embeddedCoverFailure, embeddedCoverFailedMax)
	}
	for s.failedCount > 0 {
		oldest := s.failedRing[s.failedHead]
		if s.failedCount < len(s.failedRing) && now.Sub(oldest.at) < embeddedCoverRetryAfter {
			break
		}
		// A file that failed again after its window has a newer entry;
		// only the entry that set the map value removes it.
		if at, ok := s.failed[oldest.version]; ok && at.Equal(oldest.at) {
			delete(s.failed, oldest.version)
		}
		s.failedRing[s.failedHead] = embeddedCoverFailure{}
		s.failedHead = (s.failedHead + 1) % len(s.failedRing)
		s.failedCount--
	}
	s.failedRing[(s.failedHead+s.failedCount)%len(s.failedRing)] = embeddedCoverFailure{version: version, at: now}
	s.failedCount++
	s.failed[version] = now
}

// serveEmbeddedFolderCover tries the folder's first few tracks that carry
// a picture. A picture that cannot be read (oversized, damaged, a format the
// box does not decode) falls back to the default cover instead of a 404, so
// the touch UI does not keep requesting it (a resume card on box .110 did
// so thousands of times).
func (a *API) serveEmbeddedFolderCover(w http.ResponseWriter, r *http.Request, lib *library.Library, folder library.Folder) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	candidates := []string{folder.EmbeddedCoverPath}
	for _, track := range folder.Tracks {
		if len(candidates) >= embeddedCoverCandidates {
			break
		}
		if track.Metadata.EmbeddedPicture && track.Path != folder.EmbeddedCoverPath {
			candidates = append(candidates, track.Path)
		}
	}
	var cover *embeddedCoverCall
	var err error
	for _, path := range candidates {
		if cover, err = a.embeddedCover(ctx, lib, path); err == nil || ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		http.Error(w, "cover not ready", http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		w.Header().Set("Cache-Control", "no-cache")
		http.Redirect(w, r, library.DefaultCover, http.StatusFound)
		return
	}
	if cover.path != "" {
		http.ServeFile(w, r, cover.path)
		return
	}
	w.Header().Set("Content-Type", cover.contentType)
	w.Header().Set("Content-Length", fmt.Sprint(len(cover.data)))
	_, _ = w.Write(cover.data)
}

// scheduleEmbeddedCoverPrefetch asks the background queue to look for
// covers not extracted yet. Cheap and non-blocking; repeated calls coalesce.
func (a *API) scheduleEmbeddedCoverPrefetch() {
	select {
	case a.embeddedCoverRuntime().trigger <- struct{}{}:
	default:
	}
}

// StartEmbeddedCoverPrefetch runs the low-priority cover queue until ctx ends.
func (a *API) StartEmbeddedCoverPrefetch(ctx context.Context) {
	if a == nil || a.ArtworkCache == nil {
		return
	}
	s := a.embeddedCoverRuntime()
	a.scheduleEmbeddedCoverPrefetch()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.trigger:
			}
			a.prefetchEmbeddedCovers(ctx)
		}
	}()
}

func (a *API) nasScanBusy() bool {
	state := a.nasScanSnapshot().State
	return state == "scanning" || state == "queued"
}

func (a *API) prefetchEmbeddedCovers(ctx context.Context) {
	for {
		// The rest of the library comes first: wait for a running NAS scan.
		for a.nasScanBusy() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(embeddedCoverBusyPollTime):
			}
		}
		lib := a.librarySnapshot()
		if lib == nil {
			return
		}
		interrupted := false
		for _, folder := range lib.Folders {
			if ctx.Err() != nil {
				return
			}
			if folder.CoverPath != "" || folder.EmbeddedCoverPath == "" || isUSBSource(folder.Source) {
				continue
			}
			if a.nasScanBusy() {
				interrupted = true
				break
			}
			call, err := a.embeddedCover(ctx, lib, folder.EmbeddedCoverPath)
			if (err == nil && call.done == nil) || errors.Is(err, library.ErrNoEmbeddedPicture) {
				continue // already cached or known to have no usable picture
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(embeddedCoverPrefetchGap):
			}
		}
		if !interrupted {
			return
		}
	}
}
