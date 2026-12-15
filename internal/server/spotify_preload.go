package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"mupibox/internal/providers/spotify"
)

// Manual preload ("Vorladen"): loads the catalog levels of everything that was
// added -- in the pace of Limits.PreloadGapMS, always inside the own request
// limits (window headroom for taps, hour and day budget) -- so the lists are
// there instantly later. It is started and stopped by hand in the admin
// interface; nothing preloads on its own.
//
//	level "albums": the album list of every added artist (page by page, the
//	                crawl progress is persisted, so an interrupted preload
//	                resumes where it stopped)
//	level "tracks": additionally the track list of every album of those
//	                artists, of added albums and of added playlists that is
//	                not cached yet (one request each)

const (
	preloadAlbums = "albums"
	preloadTracks = "tracks"
	// shortWait: a limit that frees within this long is simply waited out;
	// longer ones (hour/day budget, a Spotify 429) end the preload, its
	// progress stays saved.
	preloadShortWait = 2 * time.Minute
	// preloadMaxLimited: this many items in a row refused by a limit end the run.
	preloadMaxLimited = 5
)

type preloadState struct {
	Running           bool   `json:"running"`
	Level             string `json:"level,omitempty"`
	Phase             string `json:"phase,omitempty"` // albums | tracks | done | stopped
	StartedAt         string `json:"started_at,omitempty"`
	FinishedAt        string `json:"finished_at,omitempty"`
	ArtistsTotal      int    `json:"artists_total"`
	ArtistsDone       int    `json:"artists_done"`
	AlbumsLoaded      int    `json:"albums_loaded"`
	TracksTotal       int    `json:"tracks_total"` // track lists to fetch (tracks level)
	TracksDone        int    `json:"tracks_done"`
	Requests          int    `json:"requests"`
	Internal          int    `json:"internal"` // lists loaded through go-librespot (no Web API request)
	Embed             int    `json:"embed"`    // track lists read from the public embed pages (no Web API request)
	EstimatedRequests int    `json:"estimated_requests"`
	Current           string `json:"current,omitempty"`
	Message           string `json:"message,omitempty"`
	Errors            int    `json:"errors"`
	PaceMS            int    `json:"pace_ms"`
}

type preloadJob struct {
	mu     sync.Mutex
	st     preloadState
	cancel context.CancelFunc
}

func (j *preloadJob) snapshot() preloadState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.st
}

func (j *preloadJob) update(fn func(*preloadState)) {
	j.mu.Lock()
	fn(&j.st)
	j.mu.Unlock()
}

// preloadTargets lists what a preload covers: unique artist ids, album ids
// and playlist ids of everything that was added.
func (a *API) preloadTargets() (artists, albums, playlists []string, err error) {
	items, err := a.Store.ListAllSpotifyContentItems()
	if err != nil {
		return nil, nil, nil, err
	}
	seen := map[string]bool{}
	for _, it := range items {
		key := it.ProviderType + ":" + it.ProviderID
		if seen[key] {
			continue
		}
		seen[key] = true
		switch it.ProviderType {
		case "artist":
			artists = append(artists, it.ProviderID)
		case "album":
			albums = append(albums, it.ProviderID)
		case "playlist":
			playlists = append(playlists, it.ProviderID)
		}
	}
	return artists, albums, playlists, nil
}

func (a *API) hasCached(providerType, id string) bool {
	_, found, _, err := a.Store.GetSpotifyCache(providerType, id)
	return err == nil && found
}

// hasCompletePlaylistTracks must distinguish complete and partial
// Spotify-list cache entries. An old 100/500-entry fragment should still
// be eligible for an explicit administrator preload.
func (a *API) hasCompletePlaylistTracks(id string) bool {
	listing, found, _, err := a.loadPlaylistTrackListing(id)
	return err == nil && found && listing.Complete
}

// estimatePreload is a lower-bound request count: remaining album pages of
// the artists (5 pages assumed for artists never opened) plus, for the tracks
// level, one request per known uncached album/playlist -- none when
// go-librespot or the embed pages answer those lists.
func (a *API) estimatePreload(level string, artists, albums, playlists []string) int {
	n := 0
	internalArtists := false
	if a.Spotify != nil && a.metadataSource() != sourceAPI {
		_, internalArtists = a.Spotify.Client().(spotify.ContextLister)
	}
	for _, id := range artists {
		st, found := a.loadCrawl(id)
		switch {
		case internalArtists && !(found && st.Complete):
			// listed through go-librespot, no Web API request
		case !found:
			n += 5
		case !st.Complete && st.Total > 0:
			if rest := st.Total - len(st.Albums); rest > 0 {
				n += (rest + 9) / 10
			}
		case !st.Complete:
			n++
		}
	}
	if level == preloadTracks && !internalArtists && !a.useEmbedPages() {
		known := map[string]bool{}
		for _, id := range artists {
			if st, found := a.loadCrawl(id); found {
				for _, al := range st.Albums {
					known[al.ID] = true
				}
			}
		}
		for _, id := range albums {
			known[id] = true
		}
		for id := range known {
			if !a.hasCached("album-tracks", id) {
				n++
			}
		}
		for _, id := range playlists {
			if !a.hasCompletePlaylistTracks(id) {
				n++
			}
		}
	}
	return n
}

// StartSpotifyPreload starts a preload; it fails if one is already running.
func (a *API) StartSpotifyPreload(level string) (preloadState, error) {
	if !a.spotifyUseAllowed() {
		return preloadState{}, spotify.ErrUseDisabled
	}
	if level != preloadAlbums && level != preloadTracks {
		return preloadState{}, errors.New("level must be albums or tracks")
	}
	if a.SpotifyWebAPI == nil || a.Store == nil {
		return preloadState{}, errors.New("spotify web api unavailable")
	}
	if err := a.spotifyReady(); err != nil {
		return preloadState{}, err
	}
	artists, albums, playlists, err := a.preloadTargets()
	if err != nil {
		return preloadState{}, err
	}
	if len(artists)+len(albums)+len(playlists) == 0 {
		return preloadState{}, errors.New("nothing was added yet")
	}
	j := &a.preload
	j.mu.Lock()
	if j.st.Running {
		j.mu.Unlock()
		return preloadState{}, errPreloadRunning
	}
	j.st = preloadState{Running: true, Level: level, Phase: preloadAlbums, StartedAt: time.Now().UTC().Format(time.RFC3339),
		ArtistsTotal: len(artists), PaceMS: a.SpotifyWebAPI.Limits().PreloadGapMS,
		EstimatedRequests: a.estimatePreload(level, artists, albums, playlists)}
	ctx, cancel := context.WithCancel(a.backgroundContext())
	j.cancel = cancel
	st := j.st
	j.mu.Unlock()
	a.runBackground(func(_ context.Context) {
		defer cancel()
		a.runPreload(spotify.WithPreload(ctx), level, artists, albums, playlists)
	})
	return st, nil
}

var errPreloadRunning = errors.New("a preload is already running")

func (a *API) CancelSpotifyPreload() {
	j := &a.preload
	j.mu.Lock()
	cancel := j.cancel
	j.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// preloadWait handles an error: a short limit is waited out (true = retry),
// anything longer ends the preload with an explanation (false).
func (a *API) preloadWait(ctx context.Context, err error) bool {
	rl, limited := spotify.IsRateLimited(err)
	if !limited {
		return false
	}
	wait := rl.RetryAfter()
	if wait > preloadShortWait {
		reason := "Spotify hat das Limit gemeldet"
		if rl.Local {
			reason = map[string]string{
				"window": "Eigenes 30-Sekunden-Limit", "hour": "Eigenes Stunden-Limit", "day": "Eigenes Tages-Limit",
				// the rest of the budget stays reserved for taps
				"hour-share": "Vorlade-Anteil am Stunden-Limit", "day-share": "Vorlade-Anteil am Tages-Limit",
			}[rl.Reason]
		}
		a.preload.update(func(s *preloadState) {
			s.Message = fmt.Sprintf("%s erreicht – weiter ab %s. Der Fortschritt ist gespeichert, „Vorladen“ setzt dort fort.", reason, rl.Until.Local().Format("15:04"))
		})
		return false
	}
	return sleepCtx(ctx, wait+500*time.Millisecond)
}

func (a *API) runPreload(ctx context.Context, level string, artists, albums, playlists []string) {
	j := &a.preload
	finish := func(phase, msg string) {
		j.update(func(s *preloadState) {
			s.Running, s.Phase, s.Current, s.FinishedAt = false, phase, "", time.Now().UTC().Format(time.RFC3339)
			if msg != "" {
				s.Message = msg
			}
		})
		if phase == "done" {
			log.Printf("spotify: preload finished (%d requests)", j.snapshot().Requests)
		}
	}
	names := a.spotifyNames()
	consecutiveLimited := 0
	limitedHit := false // some item was skipped because a limit refused it
	end := func() {
		if limitedHit {
			finish("stopped", "")
			return
		}
		finish("done", "")
	}

	// Phase 1: album lists
	for _, id := range artists {
		j.update(func(s *preloadState) { s.Current = names[id] })
		if st, found := a.loadCrawl(id); !found || !st.Complete {
			// go-librespot's artist listing gives the album list without any
			// Web API request; only if that is not usable the pages are crawled.
			if c, ok := a.librespotArtistAlbums(ctx, id); ok {
				consecutiveLimited = 0
				j.update(func(s *preloadState) {
					s.Internal++
					s.ArtistsDone++
					s.AlbumsLoaded += len(c.Albums)
				})
				continue
			}
		}
		for {
			if ctx.Err() != nil {
				finish("stopped", "Abgebrochen.")
				return
			}
			done, err := a.crawlStep(ctx, id)
			if err != nil {
				if a.preloadWait(ctx, err) {
					continue
				}
				if ctx.Err() != nil {
					finish("stopped", "")
					return
				}
				if _, limited := spotify.IsRateLimited(err); limited {
					// A limit only concerns Web API requests: other items may
					// still be served by go-librespot, so go on -- unless it
					// keeps happening.
					if limitedHit, consecutiveLimited = true, consecutiveLimited+1; consecutiveLimited >= preloadMaxLimited {
						finish("stopped", "")
						return
					}
				}
				j.update(func(s *preloadState) { s.Errors++ })
				log.Printf("spotify: preload of artist %s failed: %v", id, err)
				break
			}
			consecutiveLimited = 0
			j.update(func(s *preloadState) { s.Requests++ })
			if done {
				break
			}
		}
		st, _ := a.loadCrawl(id)
		j.update(func(s *preloadState) { s.ArtistsDone++; s.AlbumsLoaded += len(st.Albums) })
	}
	if level != preloadTracks {
		end()
		return
	}

	// Phase 2: track lists
	type todo struct{ kind, id, name string }
	var list []todo
	seen := map[string]bool{}
	add := func(kind, id, name string) {
		complete := a.hasCached(kind+"-tracks", id)
		if kind == "playlist" {
			complete = a.hasCompletePlaylistTracks(id)
		}
		if key := kind + id; !seen[key] && !complete {
			seen[key] = true
			list = append(list, todo{kind, id, name})
		}
	}
	for _, id := range artists {
		st, _ := a.loadCrawl(id)
		for _, al := range st.Albums {
			add("album", al.ID, al.Name)
		}
		if c, ok := a.loadCtxAlbums(id); ok {
			for _, al := range c.Albums {
				if al.AlbumID != "" { // derived albums without an ID are played, not listed
					add("album", al.AlbumID, al.Name)
				}
			}
		}
	}
	for _, id := range albums {
		add("album", id, names[id])
	}
	for _, id := range playlists {
		add("playlist", id, names[id])
	}
	j.update(func(s *preloadState) { s.Phase, s.TracksTotal = preloadTracks, len(list) })
	for _, it := range list {
		j.update(func(s *preloadState) { s.Current = it.name })
		for {
			if ctx.Err() != nil {
				finish("stopped", "Abgebrochen.")
				return
			}
			var tracks []spotify.CatalogTrack
			var source string
			var playlistListing playlistTrackListing
			var err error
			if it.kind == "album" {
				tracks, source, err = a.fetchAlbumTracksFrom(ctx, it.id)
			} else {
				playlistListing, err = a.fetchPlaylistTrackListing(ctx, it.id)
				tracks, source = playlistListing.Tracks, playlistListing.Source
			}
			if err != nil {
				if a.preloadWait(ctx, err) {
					continue
				}
				if ctx.Err() != nil {
					finish("stopped", "")
					return
				}
				if _, limited := spotify.IsRateLimited(err); limited {
					if limitedHit, consecutiveLimited = true, consecutiveLimited+1; consecutiveLimited >= preloadMaxLimited {
						finish("stopped", "")
						return
					}
				}
				j.update(func(s *preloadState) { s.Errors++ })
				log.Printf("spotify: preload of %s %s failed: %v", it.kind, it.id, err)
				break
			}
			consecutiveLimited = 0
			if it.kind == "playlist" {
				if err := a.storePlaylistTrackListing(it.id, playlistListing); err != nil {
					j.update(func(s *preloadState) { s.Errors++ })
					log.Printf("spotify: saving playlist %s preload failed: %v", it.id, err)
					break
				}
			} else {
				a.cacheMeta("album-tracks", it.id, tracks, albumTracksCacheTTL)
			}
			j.update(func(s *preloadState) {
				switch source {
				case listFromLibrespot:
					s.Internal++
				case listFromEmbed:
					s.Embed++
				default:
					s.Requests++
				}
			})
			break
		}
		j.update(func(s *preloadState) { s.TracksDone++ })
	}
	end()
}

// spotifyNames maps added provider ids to their display names.
func (a *API) spotifyNames() map[string]string {
	out := map[string]string{}
	if items, err := a.Store.ListAllSpotifyContentItems(); err == nil {
		for _, it := range items {
			out[it.ProviderID] = it.DisplayName
		}
	}
	return out
}

func (a *API) registerSpotifyPreloadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/spotify/preload", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.preload.snapshot())
	})
	mux.HandleFunc("POST /api/admin/spotify/preload", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Level string `json:"level"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		st, err := a.StartSpotifyPreload(input.Level)
		switch {
		case errors.Is(err, errPreloadRunning):
			problem(w, http.StatusConflict, err)
		case err != nil:
			problem(w, http.StatusBadRequest, err)
		default:
			jsonResponse(w, http.StatusOK, st)
		}
	})
	mux.HandleFunc("POST /api/admin/spotify/preload/cancel", func(w http.ResponseWriter, r *http.Request) {
		a.CancelSpotifyPreload()
		jsonResponse(w, http.StatusOK, a.preload.snapshot())
	})
}
