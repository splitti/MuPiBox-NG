package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/store"
)

// Which episodes of a podcast come to the box.

// selectEpisodes returns the feed with the chosen episodes only, newest first.
// A selection beyond the end of the feed leaves it empty.
func selectEpisodes(feed podcastprovider.Feed, sel store.PodcastSelection) podcastprovider.Feed {
	if sel.Mode == "" || sel.Mode == "all" {
		return feed
	}
	ordered := orderedPodcastEpisodes(feed)
	from, to := 0, len(ordered) // to is exclusive
	switch sel.Mode {
	case "newest":
		to = sel.Count
	case "oldest":
		from = len(ordered) - sel.Count
	case "range":
		from, to = sel.From, sel.To+1
	}
	from, to = max(0, min(from, len(ordered))), max(0, min(to, len(ordered)))
	feed.Episodes = ordered[from:max(from, to)]
	return feed
}

func (a *API) chosenEpisodes(feed podcastprovider.Feed) podcastprovider.Feed {
	if a.Store == nil {
		return feed
	}
	list, err := a.Store.PodcastSelections()
	if err != nil {
		return feed
	}
	return selectEpisodes(feed, list[strings.TrimSpace(feed.URL)])
}

func (a *API) registerPodcastRuleRoutes(mux *http.ServeMux) {
	// The preview reads the feed and shows what a selection would offer; it
	// saves only on PUT.
	preview := func(w http.ResponseWriter, ctx context.Context, feedURL string, sel store.PodcastSelection, saved bool) {
		if err := podcastprovider.ValidateFeedURL(feedURL); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		feed, err := a.podcastClient().FetchFresh(ctx, feedURL)
		if err != nil && saved {
			jsonResponse(w, http.StatusOK, map[string]any{"selection": sel, "saved": true})
			return
		}
		if err != nil {
			problem(w, http.StatusBadGateway, errors.New("the podcast cannot be read"))
			return
		}
		picked := selectEpisodes(feed, sel).Episodes
		titles := []string{}
		for _, ep := range orderedPodcastEpisodes(podcastprovider.Feed{Episodes: picked}) {
			if len(titles) == 50 {
				break
			}
			titles = append(titles, ep.Title)
		}
		jsonResponse(w, http.StatusOK, map[string]any{"selection": sel, "total": len(feed.Episodes), "selected": len(picked), "titles": titles})
	}
	mux.HandleFunc("GET /api/admin/podcast/marks", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		jsonResponse(w, http.StatusOK, a.podcastMarks())
	})
	mux.HandleFunc("PUT /api/admin/podcast/marks", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			NewDays    int `json:"new_days"`
			KeepMonths int `json:"keep_months"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		marks, err := a.Store.SavePodcastMarks(input.NewDays, input.KeepMonths, time.Now())
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if marks.NewDays > 0 {
			a.runBackground(a.refreshMarkedPodcasts)
		}
		jsonResponse(w, http.StatusOK, marks)
	})
	mux.HandleFunc("GET /api/admin/podcast/selection", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		feedURL := strings.TrimSpace(r.URL.Query().Get("url"))
		list, err := a.Store.PodcastSelections()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		sel := list[feedURL]
		// Unsaved values in the address are only shown, never stored.
		if q := r.URL.Query(); q.Get("mode") != "" {
			number := func(name string) int { n, _ := strconv.Atoi(q.Get(name)); return max(0, n) }
			sel = store.PodcastSelection{Mode: q.Get("mode"), Count: number("count"), From: number("from"), To: number("to")}
		}
		preview(w, r.Context(), feedURL, sel, false)
	})
	mux.HandleFunc("PUT /api/admin/podcast/selection", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			URL       string                 `json:"url"`
			Selection store.PodcastSelection `json:"selection"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		feedURL := strings.TrimSpace(input.URL)
		if err := podcastprovider.ValidateFeedURL(feedURL); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SetPodcastSelection(feedURL, input.Selection); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		preview(w, r.Context(), feedURL, input.Selection, true)
	})
}

// Without a real-time clock the Pi starts in the past: nothing is judged then.
func podcastClockSet(now time.Time) bool { return now.Year() >= 2025 }

func (a *API) podcastMarks() store.PodcastMarks {
	if a.Store == nil {
		return store.PodcastMarks{}
	}
	marks, _ := a.Store.PodcastMarks()
	return marks
}

// freshEpisode: published since the marker was switched on, not longer ago
// than chosen and never started.
func (a *API) freshEpisode(marks store.PodcastMarks, feedURL string, ep podcastprovider.Episode, now time.Time) bool {
	if marks.NewDays == 0 || !podcastClockSet(now) || ep.Published.IsZero() ||
		ep.Published.Before(marks.NewSince) || ep.Published.Before(now.AddDate(0, 0, -marks.NewDays)) {
		return false
	}
	if seen, err := a.Store.PodcastSeen(); err != nil || ep.Published.Before(seen[strings.TrimSpace(feedURL)].AddDate(0, 0, -1)) {
		return false
	}
	_, started, err := a.Store.LoadProgress("podcast", a.activeProgressPolicy().Account("podcast", ""), ep.ID)
	return err == nil && !started
}

// positionExpired: an unfinished position older than parents want it kept. It
// stays stored, so a longer time brings it back.
func positionExpired(marks store.PodcastMarks, p store.Progress, now time.Time) bool {
	return marks.KeepMonths > 0 && !p.Completed && podcastClockSet(now) && !p.UpdatedAt.IsZero() &&
		p.UpdatedAt.Before(now.AddDate(0, -marks.KeepMonths, 0))
}

func (a *API) podcastPositionExpired(episodeID string) bool {
	if a.Store == nil {
		return false
	}
	p, found, err := a.Store.LoadProgress("podcast", a.activeProgressPolicy().Account("podcast", ""), episodeID)
	return err == nil && found && positionExpired(a.podcastMarks(), p, time.Now())
}

// noteFeed remembers since when the box knows a feed.
func (a *API) noteFeed(feedURL string) {
	if marks := a.podcastMarks(); marks.NewDays > 0 && podcastClockSet(time.Now()) {
		_ = a.Store.NotePodcastSeen(strings.TrimSpace(feedURL), time.Now())
	}
}

// refreshMarkedPodcasts reads the configured feeds one after the other, so
// that the dot appears without opening the podcast.
func (a *API) refreshMarkedPodcasts(ctx context.Context) {
	if a.Store == nil || a.podcastMarks().NewDays == 0 {
		return
	}
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return
	}
	done := map[string]bool{}
	for _, category := range nav.Categories {
		for _, row := range category.Rows {
			feedURL := strings.TrimSpace(row.SourceRef)
			if row.Provider != "podcast" || done[feedURL] || ctx.Err() != nil {
				continue
			}
			done[feedURL] = true
			fetchCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			if _, err := a.podcastClient().FetchFresh(fetchCtx, feedURL); err == nil {
				a.noteFeed(feedURL)
			}
			cancel()
		}
	}
}

// StartPodcastMarkRefresh runs the refresh after the start and every hour,
// only while the marker is on.
func (a *API) StartPodcastMarkRefresh(ctx context.Context) {
	go func() {
		wait := 2 * time.Minute
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = time.Hour
			a.refreshMarkedPodcasts(ctx)
		}
	}()
}

// chosenCached are the downloads the selection offers, judged by the feed as
// last read. While the feed is unknown, positions cannot be told from the
// downloads alone, so all of them stay.
func (a *API) chosenCached(feedURL string, cached []podcastOfflineMeta) []podcastOfflineMeta {
	feed, known := a.podcastClient().Peek(feedURL)
	if !known {
		return cached
	}
	keep := map[string]bool{}
	for _, ep := range a.chosenEpisodes(feed).Episodes {
		keep[ep.ID] = true
	}
	var out []podcastOfflineMeta
	for _, entry := range cached {
		if keep[entry.MediaID] || entry.Pinned {
			out = append(out, entry)
		}
	}
	return out
}
