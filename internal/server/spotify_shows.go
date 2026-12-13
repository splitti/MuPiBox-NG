package server

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"mupibox/internal/providers/spotify"
)

// Episode lists of Spotify shows (podcasts).
//
// Without go-librespot (every Soloist box) a show's episodes come from the
// Web API, one request per 50 episodes, against the box's small own budget.
// So a list is fetched in full only once. Afterwards the cached list stands
// until the show is opened again more than showEpisodesCheckEvery after the
// last check; that open asks only for the newest page and adds what is new
// (usually one request). Nothing refreshes in the background. If the check
// fails (limit, Spotify lockout, no network) the cached list is shown.
const (
	showEpisodesCheckEvery = 12 * time.Hour
	// showEpisodesMax matches the Web API client's cap of a full listing;
	// beyond it the oldest episodes are dropped.
	showEpisodesMax = 500
)

func (a *API) cachedShowEpisodes(id string) (episodes []spotify.CatalogEpisode, found, due bool) {
	raw, found, stale, err := a.Store.GetSpotifyCache("show-episodes", id)
	if err != nil || !found || json.Unmarshal([]byte(raw), &episodes) != nil {
		return nil, false, true
	}
	return episodes, true, stale
}

// showEpisodeProgress persists the raw Spotify offset (not the filtered
// playable episode count) so subsequent pages never skip inaccessible items.
// Existing Alpha 4 caches without this record are treated as complete.
type showEpisodeProgress struct {
	NextOffset int  `json:"next_offset"`
	Total      int  `json:"total"`
	More       bool `json:"more"`
}

func (a *API) showProgress(id string) (showEpisodeProgress, bool) {
	raw, found, _, err := a.Store.GetSpotifyCache("show-episodes-progress", id)
	if err != nil || !found {
		return showEpisodeProgress{}, false
	}
	var st showEpisodeProgress
	if json.Unmarshal([]byte(raw), &st) != nil {
		return showEpisodeProgress{}, false
	}
	return st, true
}

func (a *API) saveShowProgress(id string, st showEpisodeProgress) {
	a.cacheMeta("show-episodes-progress", id, st, 30*24*time.Hour)
}

// warmShowNextPage prepares ONE additional 50-episode page after idle. It is
// deduplicated and rate-limited with the small background budget; a partial
// show never triggers an automatic multi-page crawl.
func (a *API) warmShowNextPage(id string) {
	a.enqueueBackground("show-warm/"+id, func(ctx context.Context) error {
		_, err := a.loadMoreShowEpisodes(ctx, id)
		return err
	})
}

// loadMoreShowEpisodes fetches at most one page and preserves the previous
// cache on errors, including real Spotify quota lockouts.
func (a *API) loadMoreShowEpisodes(ctx context.Context, id string) ([]spotify.CatalogEpisode, error) {
	lock := a.crawl.stepLock("show:" + id)
	lock.Lock()
	defer lock.Unlock()
	cached, found, _ := a.cachedShowEpisodes(id)
	st, hasProgress := a.showProgress(id)
	if !found || !hasProgress || !st.More || st.NextOffset >= showEpisodesMax {
		return cached, nil
	}
	if !webAPIAllowed(ctx) {
		return cached, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return cached, err
	}
	page, err := a.SpotifyWebAPI.GetShowEpisodesPage(ctx, id, st.NextOffset)
	if err != nil {
		return cached, err
	}
	if page.NextOffset <= st.NextOffset {
		st.More = false
	} else {
		known := make(map[string]bool, len(cached))
		for _, e := range cached {
			known[e.ID] = true
		}
		for _, e := range page.Episodes {
			if !known[e.ID] {
				cached = append(cached, e)
				known[e.ID] = true
			}
		}
		st.NextOffset = page.NextOffset
		st.More = page.More && st.NextOffset < showEpisodesMax
		st.Total = page.Total
	}
	a.cacheMeta("show-episodes", id, cached, showEpisodesCheckEvery)
	a.saveShowProgress(id, st)
	return cached, nil
}

// showEpisodes initially loads only ONE page. Subsequent pages are available
// via explicit load_more or one modest idle-time warm-up; cached pages survive
// reboots and quota lockouts.
func (a *API) showEpisodes(ctx context.Context, id string) ([]spotify.CatalogEpisode, error) {
	cached, found, due := a.cachedShowEpisodes(id)
	if found {
		if st, ok := a.showProgress(id); ok && st.More {
			// Partial shows must still discover new episodes. Once every
			// twelve hours, check only the first page and merge it with the
			// already cached episodes. Keep the previous offset: a couple
			// of duplicate episodes on the next fetch cost no extra request
			// and are safer than accidentally skipping older episodes.
			if due && webAPIAllowed(ctx) && a.spotifyReady() == nil {
				if page, err := a.SpotifyWebAPI.GetShowEpisodesPage(ctx, id, 0); err == nil {
					seen := make(map[string]bool, len(page.Episodes))
					merged := append([]spotify.CatalogEpisode(nil), page.Episodes...)
					for _, e := range merged {
						seen[e.ID] = true
					}
					for _, e := range cached {
						if !seen[e.ID] {
							merged = append(merged, e)
							seen[e.ID] = true
						}
					}
					cached = merged
					st.Total = page.Total
					a.cacheMeta("show-episodes", id, cached, showEpisodesCheckEvery)
					a.saveShowProgress(id, st)
				} else {
					log.Printf("spotify: newest page check for show %s deferred: %v", id, err)
				}
			}
			a.warmShowNextPage(id)
			return cached, nil
		}
		if !due {
			return cached, nil
		}
	}
	episodes, ok := a.librespotEpisodes(ctx, "spotify:show:"+id)
	if !ok {
		var err error
		if found {
			episodes, err = a.newestShowEpisodes(ctx, id, cached)
			if err != nil {
				log.Printf("spotify: checking show %s for new episodes failed, showing the cached list: %v", id, err)
				return cached, nil
			}
		} else {
			if !webAPIAllowed(ctx) {
				return nil, errWebAPIFallbackOff
			}
			if err = a.spotifyReady(); err != nil {
				return nil, err
			}
			page, pageErr := a.SpotifyWebAPI.GetShowEpisodesPage(ctx, id, 0)
			if pageErr != nil {
				return nil, pageErr
			}
			episodes = page.Episodes
			a.saveShowProgress(id, showEpisodeProgress{NextOffset: page.NextOffset,
				Total: page.Total, More: page.More && page.NextOffset < showEpisodesMax})
			if page.More {
				a.warmShowNextPage(id)
			}
		}
	} else {
		a.saveShowProgress(id, showEpisodeProgress{Total: len(episodes)})
	}
	a.cacheMeta("show-episodes", id, episodes, showEpisodesCheckEvery)
	return episodes, nil
}

func (a *API) webAPIShowEpisodes(ctx context.Context, id string) ([]spotify.CatalogEpisode, error) {
	if !webAPIAllowed(ctx) {
		return nil, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return nil, err
	}
	return a.SpotifyWebAPI.GetShowEpisodes(ctx, id)
}

// newestShowEpisodes adds the episodes published since cached was fetched,
// reading as few pages as possible: Spotify lists most shows newest first
// (then the first page is enough unless all of it is new), serial shows
// oldest first (then the pages after the cached ones).
func (a *API) newestShowEpisodes(ctx context.Context, id string, cached []spotify.CatalogEpisode) ([]spotify.CatalogEpisode, error) {
	if !webAPIAllowed(ctx) {
		return nil, errWebAPIFallbackOff
	}
	if err := a.spotifyReady(); err != nil {
		return nil, err
	}
	page, err := a.SpotifyWebAPI.GetShowEpisodesPage(ctx, id, 0)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(cached))
	for _, episode := range cached {
		known[episode.ID] = true
	}
	var added []spotify.CatalogEpisode
	addNew := func(page spotify.ShowEpisodesPage) (allNew bool) {
		allNew = true
		for _, episode := range page.Episodes {
			if known[episode.ID] {
				allNew = false
				continue
			}
			known[episode.ID] = true
			added = append(added, episode)
		}
		return allNew
	}
	if newestFirst(page.Episodes, cached) {
		for addNew(page) && page.More && len(added) < showEpisodesMax {
			offset := page.NextOffset
			// an error keeps what was found so far; an empty page ends it
			if page, err = a.SpotifyWebAPI.GetShowEpisodesPage(ctx, id, offset); err != nil || page.NextOffset <= offset {
				break
			}
		}
		merged := append(added, cached...)
		if len(merged) > showEpisodesMax {
			merged = merged[:showEpisodesMax]
		}
		return merged, nil
	}
	addNew(page)
	for offset := max(len(cached), page.NextOffset); page.More && offset < page.Total && len(added) < showEpisodesMax; offset = page.NextOffset {
		if page, err = a.SpotifyWebAPI.GetShowEpisodesPage(ctx, id, offset); err != nil || page.NextOffset <= offset {
			break
		}
		addNew(page)
	}
	merged := append(append([]spotify.CatalogEpisode(nil), cached...), added...)
	if len(merged) > showEpisodesMax {
		merged = merged[len(merged)-showEpisodesMax:]
	}
	return merged, nil
}

// newestFirst tells the order of a show's listing from release dates
// ("2026-10-21", or coarser): the first page, else the cached list; newest
// first when undecided, Spotify's usual order.
func newestFirst(page, cached []spotify.CatalogEpisode) bool {
	for _, list := range [][]spotify.CatalogEpisode{page, cached} {
		if len(list) < 2 {
			continue
		}
		first, last := list[0].ReleaseDate, list[len(list)-1].ReleaseDate
		if first != "" && last != "" && first != last {
			return first > last
		}
	}
	return true
}
