package server

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Browsers only need the latest known publication date for each followed
// series/artist. The badge itself is time-based, never a claim that a user
// hasn't listened yet. No Spotify Web API calls are made by this endpoint.
const releaseCheckInterval = 6 * time.Hour

type releaseDiscoveryState struct {
	mu      sync.Mutex
	running bool
	checked map[string]time.Time
}

func releaseBrowseKey(target ContentBrowseTarget) string {
	return target.Provider + ":" + target.Type + ":" + target.ID
}

func maxPublishedDate(dates ...string) string {
	latest := time.Time{}
	result := ""
	for _, raw := range dates {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var parsed time.Time
		var err error
		switch {
		case len(raw) == len("2006-01-02"):
			parsed, err = time.Parse("2006-01-02", raw)
		default:
			parsed, err = time.Parse(time.RFC3339, raw)
		}
		if err == nil && parsed.After(latest) {
			latest, result = parsed, raw
		}
	}
	return result
}

// recentKnownFor is cache-only. Each provider's normal browse path still
// owns its own metadata; checking this endpoint must never trigger a Spotify
// discovery crawl or consume additional Spotify API quota.
func (a *API) recentKnownFor(target ContentBrowseTarget) string {
	switch target.Provider {
	case "podcast":
		if target.Type == "feed" {
			if feed, ok := a.podcastClient().Peek(target.ID); ok {
				dates := make([]string, 0, len(feed.Episodes))
				for _, episode := range feed.Episodes {
					if !episode.Published.IsZero() {
						dates = append(dates, episode.Published.UTC().Format(time.RFC3339))
					}
				}
				return maxPublishedDate(dates...)
			}
		}
	case "ard-sounds":
		if target.Type == "show" {
			if show, ok := a.ardSoundsClient().PeekShow(target.ID); ok {
				dates := make([]string, 0, len(show.Episodes))
				for _, episode := range show.Episodes {
					if !episode.Published.IsZero() {
						dates = append(dates, episode.Published.UTC().Format(time.RFC3339))
					}
				}
				return maxPublishedDate(dates...)
			}
		}
	case "spotify":
		if a.Store == nil {
			return ""
		}
		switch target.Type {
		case "artist":
			var dates []string
			if ctx, ok := a.loadCtxAlbums(target.ID); ok {
				for _, album := range ctx.Albums {
					dates = append(dates, album.ReleaseDate)
				}
			}
			if crawl, ok := a.loadCrawl(target.ID); ok {
				for _, album := range crawl.Albums {
					dates = append(dates, album.ReleaseDate)
				}
			}
			return maxPublishedDate(dates...)
		case "show":
			if episodes, ok, _ := a.cachedShowEpisodes(target.ID); ok {
				dates := make([]string, 0, len(episodes))
				for _, episode := range episodes {
					dates = append(dates, episode.ReleaseDate)
				}
				return maxPublishedDate(dates...)
			}
		}
	}
	return ""
}

// Include configured child rows even when the Home screen groups them into
// a mixed collection. Those child covers only appear after navigating inside.
func (a *API) recentConfiguredTargets(home Home) []ContentBrowseTarget {
	seen := make(map[string]struct{})
	out := make([]ContentBrowseTarget, 0)
	add := func(target ContentBrowseTarget) {
		if target.Provider == "" || target.ID == "" || target.Type == "" {
			return
		}
		key := releaseBrowseKey(target)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, target)
	}
	for _, category := range home.Categories {
		for _, row := range category.Rows {
			for _, item := range row.Items {
				if item.BrowseTarget != nil {
					add(*item.BrowseTarget)
				}
			}
		}
	}
	for _, category := range a.profileHomeConfig().Categories {
		for _, row := range category.Rows {
			switch row.Provider {
			case "podcast":
				add(ContentBrowseTarget{Provider: "podcast", Type: "feed", ID: strings.TrimSpace(row.SourceRef)})
			case "ard-sounds":
				if row.SourceType == "show" {
					add(ContentBrowseTarget{Provider: "ard-sounds", Type: "show", ID: strings.TrimSpace(row.SourceRef)})
				}
			case "spotify":
				if a.Store == nil {
					continue
				}
				items, err := a.Store.ListSpotifyContentItems(row.ID)
				if err != nil {
					continue
				}
				for _, item := range items {
					if !profileSpotifyItemAllowed(row, item.ID) {
						continue
					}
					if item.ProviderType == "artist" || item.ProviderType == "show" {
						add(ContentBrowseTarget{Provider: "spotify", Type: item.ProviderType, ID: item.ProviderID})
					}
				}
			}
		}
	}
	return out
}

// Refresh subscribed RSS/ARD shows at most every six hours while the browser
// library is in use. Work is serial and cancellable: opening /library/ never
// blocks on the provider and repeated tabs don't create request bursts.
func (a *API) scheduleReleaseChecks(home Home) bool {
	var targets []ContentBrowseTarget
	for _, target := range a.recentConfiguredTargets(home) {
		if (target.Provider == "podcast" && target.Type == "feed") ||
			(target.Provider == "ard-sounds" && target.Type == "show") {
			targets = append(targets, target)
		}
	}
	r := &a.releases
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return true
	}
	now := time.Now()
	var due []ContentBrowseTarget
	if r.checked == nil {
		r.checked = make(map[string]time.Time)
	}
	for _, target := range targets {
		key := releaseBrowseKey(target)
		if now.Sub(r.checked[key]) >= releaseCheckInterval {
			r.checked[key] = now
			due = append(due, target)
		}
	}
	r.running = len(due) != 0
	r.mu.Unlock()
	if len(due) == 0 {
		return false
	}
	a.runBackground(func(ctx context.Context) {
		defer func() {
			r.mu.Lock()
			r.running = false
			r.mu.Unlock()
		}()
		for _, target := range due {
			if ctx.Err() != nil {
				return
			}
			requestCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			var err error
			switch target.Provider {
			case "podcast":
				_, err = a.podcastClient().Fetch(requestCtx, target.ID)
			case "ard-sounds":
				_, err = a.ardSoundsClient().FetchShow(requestCtx, target.ID)
			}
			cancel()
			if err != nil {
				log.Printf("library new releases: %s check failed: %v", target.Provider, err)
			}
		}
	})
	return true
}

func (a *API) registerLibraryReleaseRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/library/recent", func(w http.ResponseWriter, r *http.Request) {
		home := a.Home()
		checking := a.scheduleReleaseChecks(home)
		latest := make(map[string]string)
		for _, target := range a.recentConfiguredTargets(home) {
			if date := a.recentKnownFor(target); date != "" {
				latest[releaseBrowseKey(target)] = date
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"latest": latest, "checking": checking})
	})
}
