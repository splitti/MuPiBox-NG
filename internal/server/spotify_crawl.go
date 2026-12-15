package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"sync"
	"time"

	"mupibox/internal/providers/spotify"
)

// Artist album crawling.
//
// Spotify serves an artist's albums 10 per page, so a series such as "Die drei
// ???" (200+ albums) needs 20+ requests. Instead of loading the whole list
// before anything is shown, the list is crawled page by page:
//
//   - every page is persisted immediately (spotify_metadata_cache,
//     "artist-crawl"), so a 429 or restart in the middle resumes at the saved
//     page instead of starting over;
//   - only the level that is needed is loaded: nothing below an added artist
//     is fetched until somebody opens it; opening it waits for the first
//     artistFirstChunk albums (interactive priority, fast);
//   - the series sync (audit FINDING-006) then completes every opened series
//     in the background: one page at a time, at most one page per Pace
//     across all series (default 10 min), only while the touch UI is idle,
//     paused for the whole window of a rate limit, resumed after a restart at
//     the persisted page. Series that were never opened cost nothing;
//   - a finished list is re-verified every RefreshEvery (14 days), usually
//     with a single request (newest page: nothing new). Each check rewrites
//     the state, so a series in use never expires from the 30-day cache,
//     while new episodes appear without an admin "Neu laden".

// artistCrawl is the persisted crawl state of one artist.
type artistCrawl struct {
	Albums []spotify.CatalogAlbum `json:"albums"`
	// Next is the request path of the next (older) page; "" once Complete.
	Next     string `json:"next"`
	Complete bool   `json:"complete"`
	// Total is the album count Spotify reports (delivered with every page);
	// after region duplicates are dropped Albums may end up slightly below it.
	Total int `json:"total,omitempty"`
	// CheckedAt is when the newest page was last verified (or the crawl
	// completed); a zero value forces a refresh check.
	CheckedAt time.Time `json:"checked_at"`
	// OpenedAt is when somebody last opened the series (hourly precision);
	// the series sync prefers recently opened series and drops ones nobody
	// opened for KeepFor unless they are part of the box content.
	OpenedAt time.Time `json:"opened_at,omitempty"`
}

const (
	crawlCacheType = "artist-crawl"
	// crawlStateTTL only exists because the cache table wants an expiry; the
	// crawl's own freshness is CheckedAt/artistRefreshEvery.
	crawlStateTTL = 10 * 365 * 24 * time.Hour
	// artistRefreshEvery: series like Hörspiele change rarely; the admin can
	// force a re-check ("Neu laden").
	artistRefreshEvery = 14 * 24 * time.Hour
	// artistFirstChunk is how many albums the first open waits for (one page).
	artistFirstChunk = 10
	// artistPrefetchLimit bounds the per-open cover/TTS prefetch; further
	// albums load their cover on demand.
	artistPrefetchLimit = 40
	// artistMaxAlbums bounds a crawl (matches the client's own cap).
	artistMaxAlbums = 500
	// artistRefreshMaxPages: a refresh only walks the newest pages until it
	// meets a known album.
	artistRefreshMaxPages = 3
)

// crawlTuning holds the background pacing; the zero value of API uses
// defaultCrawlTuning, tests override it via API.CrawlTuning.
type crawlTuning struct {
	// IdleAfter: background (non-urgent) crawling only runs this long after
	// the last touch-driven Spotify request.
	IdleAfter time.Duration
	// Poll is how often a waiting worker re-checks the idle rule.
	Poll time.Duration
	// Pace: at most one background crawl page per Pace across all series,
	// on top of the Web API client's own budget and background share.
	// 0 leaves only the client's spacing (tests).
	Pace time.Duration
	// Rescan: how often the series sync looks for series with open work
	// (unfinished lists, due refreshes). 0 disables the periodic scan.
	Rescan time.Duration
	// StartDelay: the first scan after boot (no request burst at start).
	StartDelay time.Duration
	// RefreshEvery: complete series are checked for new episodes this often.
	RefreshEvery time.Duration
	// KeepFor: a series that is not part of the box content and was not
	// opened for this long is no longer synced (it expires with the cache).
	KeepFor time.Duration
}

// The series sync values in one place; see crawlTuning for their meaning.
const (
	seriesSyncPace       = 10 * time.Minute
	seriesSyncRescan     = time.Hour
	seriesSyncStartDelay = 2 * time.Minute
	seriesSyncKeepFor    = 30 * 24 * time.Hour
)

func defaultCrawlTuning() crawlTuning {
	return crawlTuning{
		IdleAfter: 20 * time.Second, Poll: 500 * time.Millisecond,
		Pace: seriesSyncPace, Rescan: seriesSyncRescan, StartDelay: seriesSyncStartDelay,
		RefreshEvery: artistRefreshEvery, KeepFor: seriesSyncKeepFor,
	}
}

func (t crawlTuning) refreshEvery() time.Duration {
	if t.RefreshEvery > 0 {
		return t.RefreshEvery
	}
	return artistRefreshEvery
}

func (a *API) crawlTuning() crawlTuning {
	if a.CrawlTuning != nil {
		return *a.CrawlTuning
	}
	return defaultCrawlTuning()
}

// crawlQueue serialises background crawls: one artist at a time.
type crawlQueue struct {
	mu      sync.Mutex
	ids     []string
	queued  map[string]bool // waiting or currently processed
	urgent  map[string]bool
	wake    chan struct{}
	started bool
	// steps serialises crawlStep per artist so an interactive open and the
	// background worker never fetch the same page twice. Bounded by the
	// number of added artists.
	steps map[string]*sync.Mutex
	// lastStep is when the worker last fetched a page (Pace).
	lastStep time.Time
}

func (q *crawlQueue) stepLock(id string) *sync.Mutex {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.steps == nil {
		q.steps = map[string]*sync.Mutex{}
	}
	if q.steps[id] == nil {
		q.steps[id] = &sync.Mutex{}
	}
	return q.steps[id]
}

func (q *crawlQueue) wakeCh() chan struct{} {
	if q.wake == nil {
		q.wake = make(chan struct{}, 1)
	}
	return q.wake
}

// touchSpotifyUse records a touch-driven Spotify request; the background
// crawler stays out of the way for IdleAfter afterwards.
func (a *API) touchSpotifyUse() { a.lastSpotifyUse.Store(time.Now().UnixNano()) }

func (a *API) spotifyIdleFor() time.Duration {
	last := a.lastSpotifyUse.Load()
	if last == 0 {
		return time.Hour
	}
	return time.Since(time.Unix(0, last))
}

func albumKey(al spotify.CatalogAlbum) string { return al.Name + "|" + al.ReleaseDate }

func (c *artistCrawl) known() (ids, keys map[string]bool) {
	ids, keys = map[string]bool{}, map[string]bool{}
	for _, al := range c.Albums {
		ids[al.ID] = true
		keys[albumKey(al)] = true
	}
	return ids, keys
}

// appendPage adds an older page at the end. Spotify lists region-specific
// re-releases as separate entries, so duplicates are dropped by id and by
// name+release date, the same rule GetArtistAlbums applies.
func (c *artistCrawl) appendPage(items []spotify.CatalogAlbum) {
	ids, keys := c.known()
	for _, al := range items {
		if ids[al.ID] || keys[albumKey(al)] {
			continue
		}
		ids[al.ID], keys[albumKey(al)] = true, true
		c.Albums = append(c.Albums, al)
	}
}

// prependNew puts albums that are new at the front (newest first) and reports
// whether the page contained an already known album.
func (c *artistCrawl) prependNew(items []spotify.CatalogAlbum) (sawKnown bool) {
	ids, keys := c.known()
	var fresh []spotify.CatalogAlbum
	for _, al := range items {
		if ids[al.ID] || keys[albumKey(al)] {
			sawKnown = true
			continue
		}
		ids[al.ID], keys[albumKey(al)] = true, true
		fresh = append(fresh, al)
	}
	if len(fresh) > 0 {
		c.Albums = append(fresh, c.Albums...)
	}
	return sawKnown
}

func (c artistCrawl) refreshDue(every time.Duration) bool {
	return c.Complete && time.Since(c.CheckedAt) > every
}

// loadCrawl returns the persisted crawl state. An artist that only has the
// older single-blob album cache ("artist-albums") is migrated so its albums
// are not fetched again.
func (a *API) loadCrawl(id string) (artistCrawl, bool) {
	if a.Store == nil {
		return artistCrawl{}, false
	}
	if raw, found, _, err := a.Store.GetSpotifyCache(crawlCacheType, id); err == nil && found {
		var st artistCrawl
		if json.Unmarshal([]byte(raw), &st) == nil {
			return st, true
		}
	}
	if raw, found, _, err := a.Store.GetSpotifyCache("artist-albums", id); err == nil && found {
		var albums []spotify.CatalogAlbum
		if json.Unmarshal([]byte(raw), &albums) == nil && len(albums) > 0 {
			st := artistCrawl{Albums: albums, Complete: true, CheckedAt: time.Now().Add(-artistRefreshEvery / 2)}
			a.saveCrawl(id, st)
			return st, true
		}
	}
	return artistCrawl{}, false
}

func (a *API) saveCrawl(id string, st artistCrawl) {
	encoded, err := json.Marshal(st)
	if err != nil {
		return
	}
	if err := a.Store.SetSpotifyCache(crawlCacheType, id, string(encoded), crawlStateTTL); err != nil {
		log.Printf("spotify: persisting album crawl for %s failed: %v", id, err)
	}
}

// crawlStep performs at most one crawl unit for the artist: the next older
// page, or (for a complete list whose check is due) a refresh of the newest
// pages. done reports that nothing is left to do.
func (a *API) crawlStep(ctx context.Context, id string) (done bool, err error) {
	lock := a.crawl.stepLock(id)
	lock.Lock()
	defer lock.Unlock()
	st, _ := a.loadCrawl(id)
	switch {
	case !st.Complete:
		path := st.Next
		if path == "" {
			path = spotify.ArtistAlbumsFirstPath(id)
		}
		items, next, total, err := a.SpotifyWebAPI.GetAlbumsPage(ctx, path)
		if err != nil {
			return false, err
		}
		if total > 0 {
			st.Total = total
		}
		st.appendPage(items)
		st.Next = next
		if next == "" || len(st.Albums) >= artistMaxAlbums {
			st.Next, st.Complete, st.CheckedAt = "", true, time.Now()
		}
		a.saveCrawl(id, st)
		return st.Complete, nil
	case st.refreshDue(a.crawlTuning().refreshEvery()):
		path := spotify.ArtistAlbumsFirstPath(id)
		for page := 0; page < artistRefreshMaxPages && path != ""; page++ {
			items, next, total, err := a.SpotifyWebAPI.GetAlbumsPage(ctx, path)
			if err != nil {
				return false, err
			}
			if total > 0 {
				st.Total = total
			}
			if st.prependNew(items) {
				break
			}
			path = next
		}
		st.CheckedAt = time.Now()
		a.saveCrawl(id, st)
		return true, nil
	}
	return true, nil
}

// artistFirstChunk fetches at most ONE page per tap, even when Spotify
// deduplicates several releases on that page. Cached data always wins during
// an outage. Polls must never call this helper.
func (a *API) artistFirstChunk(ctx context.Context, id string) (artistCrawl, error) {
	st, _ := a.loadCrawl(id)
	if !st.Complete && len(st.Albums) == 0 {
		if _, err := a.crawlStep(ctx, id); err != nil {
			return st, err
		}
		st, _ = a.loadCrawl(id)
	}
	return st, nil
}

// enqueueCrawl schedules a background crawl. urgent goes to the front and
// ignores the idle rule and the pace (tests, explicit admin requests); the
// series sync queues with urgent=false and so fetches at most one page per
// Pace while the touch UI is idle.
func (a *API) enqueueCrawl(id string, urgent bool) {
	a.enqueueCrawlAt(id, urgent, urgent)
}

// enqueueCrawlNext puts a series somebody just opened at the front of the
// series sync without lifting the idle rule or the pace.
func (a *API) enqueueCrawlNext(id string) {
	a.enqueueCrawlAt(id, false, true)
}

func (a *API) enqueueCrawlAt(id string, urgent, front bool) {
	if !a.spotifyUseAllowed() || a.SpotifyWebAPI == nil || a.Store == nil || id == "" {
		return
	}
	q := &a.crawl
	q.mu.Lock()
	if q.queued == nil {
		q.queued, q.urgent = map[string]bool{}, map[string]bool{}
	}
	if q.queued[id] {
		if urgent {
			q.urgent[id] = true
		}
		if front {
			for i, queued := range q.ids {
				if queued == id {
					q.ids = append(append([]string{id}, q.ids[:i]...), q.ids[i+1:]...)
					break
				}
			}
		}
		q.mu.Unlock()
		return
	}
	q.queued[id] = true
	if urgent {
		q.urgent[id] = true
	}
	if front {
		q.ids = append([]string{id}, q.ids...)
	} else {
		q.ids = append(q.ids, id)
	}
	start := !q.started
	q.started = true
	wake := q.wakeCh()
	q.mu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
	if start {
		a.runBackground(a.crawlWorker)
	}
}

func (q *crawlQueue) pop() (id string, urgent, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.ids) == 0 {
		return "", false, false
	}
	id = q.ids[0]
	q.ids = q.ids[1:]
	return id, q.urgent[id], true
}

func (q *crawlQueue) finish(id string) {
	q.mu.Lock()
	delete(q.queued, id)
	delete(q.urgent, id)
	q.mu.Unlock()
}

// requeue puts a series with work left back at the end, so several opened
// series advance in turns instead of one blocking the others for hours.
func (q *crawlQueue) requeue(id string) {
	q.mu.Lock()
	q.ids = append(q.ids, id)
	q.mu.Unlock()
}

func (a *API) crawlWorker(ctx context.Context) {
	ctx = spotify.WithBackground(ctx)
	q := &a.crawl
	q.mu.Lock()
	wake := q.wakeCh()
	q.mu.Unlock()
	for {
		id, urgent, ok := q.pop()
		if !ok {
			select {
			case <-wake:
				continue
			case <-ctx.Done():
				return
			}
		}
		if a.crawlArtistStep(spotify.WithBackground(a.spotifyJobContext()), id, urgent) && ctx.Err() == nil {
			q.requeue(id)
			continue
		}
		q.finish(id)
		if ctx.Err() != nil {
			return
		}
	}
}

// crawlArtistStep fetches one page (or one refresh) of an artist and reports
// whether work is left. A rate limit pauses the worker for the whole window
// and keeps the artist queued at its saved page; any other error drops it
// until the next series sync scan (no retry loop).
func (a *API) crawlArtistStep(ctx context.Context, id string, urgent bool) (more bool) {
	if !a.seriesWaitTurn(ctx, urgent) || !a.crawlWaitTurn(ctx, urgent) {
		return false
	}
	done, err := a.crawlStep(ctx, id)
	a.crawl.mu.Lock()
	a.crawl.lastStep = time.Now()
	a.crawl.mu.Unlock()
	if err == nil {
		return !done
	}
	if rl, limited := spotify.IsRateLimited(err); limited {
		return sleepCtx(ctx, rl.RetryAfter()+time.Second)
	}
	var status *spotify.WebAPIStatusError
	if errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
		// The artist is gone from Spotify: stop asking until the next
		// regular refresh instead of failing at every scan.
		a.crawl.stepLock(id).Lock()
		st, _ := a.loadCrawl(id)
		st.Next, st.Complete, st.CheckedAt = "", true, time.Now()
		a.saveCrawl(id, st)
		a.crawl.stepLock(id).Unlock()
	}
	if ctx.Err() == nil {
		log.Printf("spotify: album crawl for artist %s paused: %v", id, err)
	}
	return false
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// seriesWaitTurn blocks until the series sync pace has passed since the
// worker's last page (only the series sync is paced; other background
// refreshes use crawlWaitTurn alone).
func (a *API) seriesWaitTurn(ctx context.Context, urgent bool) bool {
	t := a.crawlTuning()
	if urgent || t.Pace <= 0 {
		return ctx.Err() == nil
	}
	a.crawl.mu.Lock()
	paceLeft := time.Until(a.crawl.lastStep.Add(t.Pace))
	a.crawl.mu.Unlock()
	return sleepCtx(ctx, paceLeft)
}

// crawlWaitTurn blocks until the next background request may be sent: the
// box must be idle (unless urgent). The total budget is enforced by the Web
// API client itself (background gap and share, own request limits, 429
// windows).
func (a *API) crawlWaitTurn(ctx context.Context, urgent bool) bool {
	t := a.crawlTuning()
	for {
		if ctx.Err() != nil || !a.spotifyUseAllowed() {
			return false
		}
		if urgent || a.spotifyIdleFor() >= t.IdleAfter {
			return true
		}
		if !sleepCtx(ctx, t.Poll) {
			return false
		}
	}
}

// crawlProgress reports the crawl state of an artist for the admin UI.
func (a *API) crawlProgress(id string) (loaded int, complete, queued bool) {
	loaded, _, complete, queued = a.crawlStatus(id)
	return loaded, complete, queued
}

// crawlStatus is crawlProgress plus Spotify's reported album total.
func (a *API) crawlStatus(id string) (loaded, total int, complete, queued bool) {
	st, _ := a.loadCrawl(id)
	a.crawl.mu.Lock()
	queued = a.crawl.queued[id]
	a.crawl.mu.Unlock()
	return len(st.Albums), st.Total, st.Complete, queued
}

// ForceArtistRefresh schedules one new page (or one newest-page refresh),
// never a whole artist crawl. Full libraries require explicit admin preload.
func (a *API) forceArtistRefresh(id string) {
	st, found := a.loadCrawl(id)
	if found && st.Complete {
		st.CheckedAt = time.Time{}
		a.saveCrawl(id, st)
	}
	a.enqueueBackground("artist-refresh/"+id, func(ctx context.Context) error {
		_, err := a.crawlStep(ctx, id)
		return err
	})
}

// ResumeSpotifyCrawls starts the series sync: after StartDelay and then every
// Rescan it queues the opened series with open work. The pace keeps a boot
// from turning into a request burst; series nobody opened stay free.
func (a *API) ResumeSpotifyCrawls() {
	t := a.crawlTuning()
	if t.Rescan <= 0 || a.SpotifyWebAPI == nil || a.Store == nil {
		return
	}
	ctx := a.spotifyJobContext()
	a.runBackground(func(_ context.Context) {
		if !sleepCtx(ctx, t.StartDelay) {
			return
		}
		for {
			if a.spotifyReady() == nil {
				if up, _ := networkState(); a.internetAvailable(up) {
					a.scanSeriesSync()
				}
			}
			if !sleepCtx(ctx, t.Rescan) {
				return
			}
		}
	})
}

// scanSeriesSync queues every opened series that has an unfinished album
// list or a due refresh: series of the box content and recently opened ones
// first. Series with a positive album selection are complete by definition.
func (a *API) scanSeriesSync() {
	ids, err := a.Store.ListSpotifyCacheIDs(crawlCacheType)
	if err != nil {
		log.Printf("spotify: series sync scan failed: %v", err)
		return
	}
	content := map[string]bool{}
	if items, err := a.Store.ListAllSpotifyContentItems(); err == nil {
		for _, it := range items {
			if it.ProviderType == "artist" {
				content[it.ProviderID] = true
			}
		}
	}
	t := a.crawlTuning()
	type candidate struct {
		id         string
		unfinished bool
		inContent  bool
		openedAt   time.Time
	}
	var work []candidate
	for _, id := range ids {
		st, found := a.loadCrawl(id)
		if !found {
			continue
		}
		if !content[id] && (t.KeepFor <= 0 || time.Since(st.OpenedAt) > t.KeepFor) {
			continue
		}
		if keys, err := a.Store.HiddenSpotifyArtistAlbums(id); err == nil && artistAllowlistEnabled(keys) {
			continue
		}
		if !st.Complete || st.refreshDue(t.refreshEvery()) {
			work = append(work, candidate{id: id, unfinished: !st.Complete, inContent: content[id], openedAt: st.OpenedAt})
		}
	}
	sort.SliceStable(work, func(i, j int) bool {
		if work[i].unfinished != work[j].unfinished {
			return work[i].unfinished
		}
		if work[i].inContent != work[j].inContent {
			return work[i].inContent
		}
		return work[i].openedAt.After(work[j].openedAt)
	})
	for _, c := range work {
		a.enqueueCrawl(c.id, false)
	}
}

// noteArtistOpened records a real open of a series (hourly precision, so
// browsing does not write on every tap) and moves it to the front of the
// series sync while its album list is unfinished. A series shown from
// go-librespot's listing gets its official Web API list this way, too.
func (a *API) noteArtistOpened(id string) {
	if a.Store == nil || a.SpotifyWebAPI == nil || id == "" {
		return
	}
	lock := a.crawl.stepLock(id)
	lock.Lock()
	st, found := a.loadCrawl(id)
	if !found || time.Since(st.OpenedAt) > time.Hour {
		st.OpenedAt = time.Now()
		a.saveCrawl(id, st)
	}
	lock.Unlock()
	if !st.Complete {
		a.enqueueCrawlNext(id)
	}
}
