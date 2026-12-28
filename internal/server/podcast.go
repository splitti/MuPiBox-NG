package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"mupibox/internal/core"
	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/tts"
)

type podcastEpisodeItem struct {
	ProviderType       string            `json:"provider_type"`
	ProviderID         string            `json:"provider_id"`
	Name               string            `json:"name"`
	Subtitle           string            `json:"subtitle,omitempty"`
	Cover              string            `json:"cover,omitempty"`
	DurationMS         int64             `json:"duration_ms,omitempty"`
	Description        string            `json:"description,omitempty"`
	PublishedAt        string            `json:"published_at,omitempty"`
	Fresh              bool              `json:"fresh,omitempty"`
	StreamURL          string            `json:"stream_url"`
	FeedURL            string            `json:"feed_url"`
	FeedTitle          string            `json:"feed_title"`
	Capabilities       MediaCapabilities `json:"capabilities"`
	SpeechSourceType   string            `json:"speech_source_type,omitempty"`
	SpeechSourceRef    string            `json:"speech_source_ref,omitempty"`
	OfflineState       string            `json:"offline_state,omitempty"`
	OfflineProgress    int               `json:"offline_progress,omitempty"`
	OfflineSizeBytes   int64             `json:"offline_size_bytes,omitempty"`
	OfflineChildManage bool              `json:"offline_child_manage,omitempty"`
}

type podcastFeedResponse struct {
	ParentType string               `json:"parent_type"`
	ParentID   string               `json:"parent_id"`
	Title      string               `json:"title"`
	Cover      string               `json:"cover,omitempty"`
	Items      []podcastEpisodeItem `json:"items"`
	Complete   bool                 `json:"complete"`
	Total      int                  `json:"total"`
}

func (a *API) podcastClient() *podcastprovider.Client {
	a.podcastOnce.Do(func() {
		if a.Podcast == nil {
			a.Podcast = podcastprovider.NewClient()
		}
	})
	return a.Podcast
}

func podcastFeedArtworkKey(feedURL string) string {
	return "podcast:feed:" + podcastprovider.FeedID(strings.TrimSpace(feedURL))
}

func podcastEpisodeArtworkKey(episodeID string) string {
	return "podcast:episode:" + strings.TrimSpace(episodeID)
}

func (a *API) cachedPodcastArtwork(key string) string {
	if a.ArtworkCache == nil || strings.TrimSpace(key) == "" {
		return ""
	}
	if diskPath := a.ArtworkCache.CachedPath(key); diskPath != "" {
		return "/api/artwork/" + filepath.Base(diskPath)
	}
	return ""
}

func (a *API) cachePodcastArtwork(ctx context.Context, key, remote string) string {
	remote = strings.TrimSpace(remote)
	if a.ArtworkCache == nil || strings.TrimSpace(key) == "" || remote == "" {
		return ""
	}
	if served := a.cachedPodcastArtwork(key); served != "" {
		return served
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(remote); err != nil {
			log.Printf("podcast artwork: refusing %s: %v", remote, err)
			return ""
		}
	}
	diskPath, err := a.ArtworkCache.Fetch(ctx, key, remote)
	if err != nil {
		log.Printf("podcast artwork: caching %s failed: %v", key, err)
		return ""
	}
	return "/api/artwork/" + filepath.Base(diskPath)
}

func (a *API) schedulePodcastArtwork(key, remote string) {
	remote = strings.TrimSpace(remote)
	if a.ArtworkCache == nil || remote == "" || a.cachedPodcastArtwork(key) != "" {
		return
	}
	a.runBackground(func(ctx context.Context) {
		a.cachePodcastArtwork(ctx, key, remote)
	})
}

func (a *API) podcastHomeCover(feedURL string) string {
	key := podcastFeedArtworkKey(feedURL)
	if served := a.cachedPodcastArtwork(key); served != "" {
		return served
	}
	if feed, ok := a.podcastClient().Peek(feedURL); ok {
		if remote := strings.TrimSpace(feed.ArtworkURL); remote != "" {
			a.schedulePodcastArtwork(key, remote)
			return remote
		}
	}
	// Offline episode metadata survives a backend/UI restart. Use its cover
	// immediately instead of showing an empty podcast tile until the feed is
	// opened again. This also lets an existing offline podcast seed the
	// persistent feed-artwork cache in the background.
	for _, meta := range a.podcastOfflineEntries(feedURL) {
		if served := a.cachedPodcastArtwork(podcastEpisodeArtworkKey(meta.MediaID)); served != "" {
			return served
		}
		if cover := strings.TrimSpace(meta.Cover); cover != "" {
			if strings.HasPrefix(cover, "http://") || strings.HasPrefix(cover, "https://") {
				a.schedulePodcastArtwork(key, cover)
				a.schedulePodcastArtwork(podcastEpisodeArtworkKey(meta.MediaID), cover)
			}
			return cover
		}
	}
	return ""
}

func (a *API) podcastItemsForRow(row HomeRowConfig) []HomeItem {
	feedURL := strings.TrimSpace(row.SourceRef)
	if podcastprovider.ValidateFeedURL(feedURL) != nil {
		return []HomeItem{}
	}
	title := "Podcast"
	cover := a.podcastHomeCover(feedURL)
	fresh := false
	if feed, ok := a.podcastClient().Peek(feedURL); ok {
		marks, now := a.podcastMarks(), time.Now()
		for _, ep := range a.chosenEpisodes(feed).Episodes {
			fresh = fresh || a.freshEpisode(marks, feed.URL, ep, now)
		}
	}
	if feed, ok := a.podcastClient().Peek(feedURL); ok {
		if strings.TrimSpace(feed.Title) != "" {
			title = feed.Title
		}
	}
	return []HomeItem{{
		ID:               "podcast-" + podcastprovider.FeedID(feedURL),
		Kind:             "podcast-feed",
		Title:            title,
		Subtitle:         "Podcast",
		Cover:            cover,
		Fresh:            fresh,
		Provider:         "podcast",
		OfflineAvailable: len(a.podcastOfflineEntries(feedURL)) > 0, // podcastFeed falls back to downloaded episodes
		Capabilities:     CapabilitiesForKind("podcast-feed"),
		SpeechSourceType: "podcast-feed",
		SpeechSourceRef:  podcastprovider.FeedID(feedURL),
		PodcastBrowse:    &PodcastBrowseTarget{FeedURL: feedURL},
	}}
}

func podcastEpisodeSubtitle(ep podcastprovider.Episode) string {
	parts := []string{}
	if !ep.Published.IsZero() {
		parts = append(parts, ep.Published.Format("02.01.2006"))
	}
	if ep.DurationSec > 0 {
		minutes := (ep.DurationSec + 30) / 60
		if minutes < 60 {
			parts = append(parts, fmt.Sprintf("%d min", minutes))
		} else {
			hours := minutes / 60
			rest := minutes % 60
			if rest == 0 {
				parts = append(parts, fmt.Sprintf("%d h", hours))
			} else {
				parts = append(parts, fmt.Sprintf("%d h %d min", hours, rest))
			}
		}
	}
	return strings.Join(parts, " · ")
}

func (a *API) podcastFeed(ctx context.Context, feedURL string) (podcastFeedResponse, error) {
	// Opening a podcast is the refresh trigger. The client still falls back
	// to its last successful in-memory entry when the refresh fails.
	feed, err := a.podcastClient().FetchFresh(ctx, feedURL)
	if err != nil {
		a.RequestInternetCheck()
	}
	mode, childManage := a.podcastPolicy(feedURL)
	if a.parentalOfflineChangesBlocked() {
		childManage = false
	}
	if err != nil {
		cached := a.chosenCached(feedURL, a.podcastOfflineEntries(feedURL))
		if len(cached) == 0 {
			return podcastFeedResponse{}, err
		}
		items := make([]podcastEpisodeItem, 0, len(cached))
		title := "Podcast"
		cover := ""
		for _, meta := range cached {
			if meta.ContextTitle != "" {
				title = meta.ContextTitle
			}
			itemCover := meta.Cover
			if served := a.cachedPodcastArtwork(podcastEpisodeArtworkKey(meta.MediaID)); served != "" {
				itemCover = served
			}
			if cover == "" {
				cover = itemCover
			}
			status := a.podcastOfflineStatusFor(meta.MediaID, childManage)
			items = append(items, podcastEpisodeItem{
				ProviderType: "podcast-episode", ProviderID: meta.MediaID,
				Name: meta.Title, Subtitle: meta.Subtitle, Cover: itemCover,
				DurationMS: meta.DurationMS, PublishedAt: meta.PublishedAt,
				FeedURL: feedURL, FeedTitle: title,
				Capabilities:     CapabilitiesForKind("podcast-episode"),
				SpeechSourceType: "podcast-episode", SpeechSourceRef: meta.MediaID,
				OfflineState: status.State, OfflineProgress: status.Progress,
				OfflineSizeBytes: status.SizeBytes, OfflineChildManage: childManage,
			})
		}
		return podcastFeedResponse{
			ParentType: "feed", ParentID: podcastprovider.FeedID(feedURL),
			Title: title, Cover: cover, Items: items, Complete: true, Total: len(items),
		}, nil
	}
	a.registerPodcastFeedSpeech(ctx, feed)
	feedCover := a.cachedPodcastArtwork(podcastFeedArtworkKey(feed.URL))
	if feedCover == "" {
		feedCover = feed.ArtworkURL
		a.schedulePodcastArtwork(podcastFeedArtworkKey(feed.URL), feed.ArtworkURL)
	}
	autoDesired := map[string]bool{}
	chosen := a.chosenEpisodes(feed)
	a.noteFeed(feed.URL)
	marks, now := a.podcastMarks(), time.Now()
	ordered := orderedPodcastEpisodes(chosen)
	for _, ep := range ordered[:podcastCacheCount(mode, len(ordered))] {
		autoDesired[ep.ID] = true
	}
	items := make([]podcastEpisodeItem, 0, len(chosen.Episodes))
	for _, ep := range chosen.Episodes {
		published := ""
		if !ep.Published.IsZero() {
			published = ep.Published.UTC().Format(time.RFC3339)
		}
		status := a.podcastOfflineStatusFor(ep.ID, childManage)
		if status.State == "online" && autoDesired[ep.ID] {
			status.State = "queued"
		}
		items = append(items, podcastEpisodeItem{
			ProviderType: "podcast-episode",
			ProviderID:   ep.ID,
			Name:         ep.Title,
			Subtitle:     podcastEpisodeSubtitle(ep),
			Cover: func() string {
				if cached := a.cachedPodcastArtwork(podcastEpisodeArtworkKey(ep.ID)); cached != "" {
					return cached
				}
				return ep.ArtworkURL
			}(),
			DurationMS:         ep.DurationSec * 1000,
			Description:        ep.Description,
			PublishedAt:        published,
			Fresh:              a.freshEpisode(marks, feed.URL, ep, now),
			StreamURL:          ep.AudioURL,
			FeedURL:            feed.URL,
			FeedTitle:          feed.Title,
			Capabilities:       CapabilitiesForKind("podcast-episode"),
			SpeechSourceType:   "podcast-episode",
			SpeechSourceRef:    ep.ID,
			OfflineState:       status.State,
			OfflineProgress:    status.Progress,
			OfflineSizeBytes:   status.SizeBytes,
			OfflineChildManage: childManage,
		})
	}
	a.schedulePodcastAutoCache(feed, mode)
	return podcastFeedResponse{
		ParentType: "feed",
		ParentID:   podcastprovider.FeedID(feedURL),
		Title:      feed.Title,
		Cover:      feedCover,
		Items:      items,
		Complete:   true,
		Total:      len(items),
	}, nil
}

func (a *API) registerPodcastFeedSpeech(ctx context.Context, feed podcastprovider.Feed) {
	if !a.automaticTTSPreRenderingEnabled() || a.Store == nil {
		return
	}
	if _, ok, err := a.Store.CurrentTTSGeneration(); err != nil || !ok {
		return
	}
	// Feed/episode titles are only registered after the user opened that
	// feed. This keeps Phase 16 free of scheduled/background feed crawling.
	a.autoEnsureTTS(ctx, "podcast-feed", podcastprovider.FeedID(feed.URL), feed.Title, tts.PriorityLow)
	for _, ep := range feed.Episodes {
		if ctx.Err() != nil {
			return
		}
		a.autoEnsureTTS(ctx, "podcast-episode", ep.ID, ep.Title, tts.PriorityLow)
	}
}

func latestPodcastEpisode(feed podcastprovider.Feed) (podcastprovider.Episode, error) {
	if len(feed.Episodes) == 0 {
		return podcastprovider.Episode{}, errors.New("podcast feed contains no playable episodes")
	}
	best := feed.Episodes[0]
	for _, ep := range feed.Episodes[1:] {
		if !ep.Published.IsZero() && (best.Published.IsZero() || ep.Published.After(best.Published)) {
			best = ep
		}
	}
	return best, nil
}

func (a *API) playPodcastEpisode(ctx context.Context, feedURL, episodeID string) error {
	return a.playPodcastEpisodeWithRestart(ctx, feedURL, episodeID, false)
}

func (a *API) playPodcastEpisodeWithRestart(ctx context.Context, feedURL, episodeID string, restart bool) error {
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	feedURL = strings.TrimSpace(feedURL)
	episodeID = strings.TrimSpace(episodeID)
	if err := a.checkTileKeys(a.mediaTileKeys("podcast", feedURL, episodeID), time.Now()); err != nil {
		return err
	}
	if err := podcastprovider.ValidateFeedURL(feedURL); err != nil {
		return err
	}
	if episodeID == "" {
		return errors.New("podcast episode_id is required")
	}
	restart = restart || a.podcastPositionExpired(episodeID)
	if meta, ok := a.readPodcastOfflineMeta(episodeID); ok && meta.ContextID == feedURL {
		if err := a.pauseSpotifyIfPlaying("podcast"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Restart: restart,
			Action: "podcast", StreamURL: "http://127.0.0.1:8090/api/podcast/offline/file/" + podcastOfflineKey(episodeID),
			Title: meta.Title, TrackID: episodeID, Cover: meta.Cover,
			ContextID: feedURL, ContextTitle: meta.ContextTitle,
		})
	}
	feed, err := a.podcastClient().FetchFresh(ctx, feedURL)
	if err != nil {
		return err
	}
	for _, ep := range feed.Episodes {
		if ep.ID != episodeID {
			continue
		}
		if err := a.pauseSpotifyIfPlaying("podcast"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Restart: restart,
			Action: "podcast", StreamURL: ep.AudioURL, Title: ep.Title,
			TrackID: ep.ID, Cover: ep.ArtworkURL, ContextID: feed.URL, ContextTitle: feed.Title,
		})
	}
	return fmt.Errorf("podcast episode %q is no longer present in feed", episodeID)
}

func (a *API) registerPodcastRoutes(mux *http.ServeMux) {
	// Lightweight metadata for the Admin podcast cards. Unlike /api/podcast/feed
	// this does not fetch offline episode state or schedule automatic downloads.
	mux.HandleFunc("GET /api/admin/podcast/metadata", func(w http.ResponseWriter, r *http.Request) {
		feedURL := strings.TrimSpace(r.URL.Query().Get("url"))
		if err := podcastprovider.ValidateFeedURL(feedURL); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		feed, err := a.podcastClient().Fetch(ctx, feedURL)
		if err != nil {
			// The Admin can still display saved titles and previously cached
			// artwork when the RSS host is temporarily unavailable.
			if cached := a.cachedPodcastArtwork(podcastFeedArtworkKey(feedURL)); cached != "" {
				jsonResponse(w, http.StatusOK, map[string]string{"title": "", "cover": cached})
				return
			}
			problem(w, http.StatusBadGateway, err)
			return
		}
		cover := a.cachedPodcastArtwork(podcastFeedArtworkKey(feedURL))
		if cover == "" {
			cover = feed.ArtworkURL
			a.schedulePodcastArtwork(podcastFeedArtworkKey(feedURL), feed.ArtworkURL)
		}
		jsonResponse(w, http.StatusOK, map[string]string{"title": feed.Title, "cover": cover})
	})
	mux.HandleFunc("GET /api/podcast/feed", func(w http.ResponseWriter, r *http.Request) {
		feedURL := strings.TrimSpace(r.URL.Query().Get("url"))
		if err := podcastprovider.ValidateFeedURL(feedURL); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		resp, err := a.podcastFeed(ctx, feedURL)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, resp)
	})
	mux.HandleFunc("POST /api/podcast/play", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			FeedURL   string `json:"feed_url"`
			EpisodeID string `json:"episode_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := a.playPodcastEpisode(ctx, input.FeedURL, input.EpisodeID); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"provider": "podcast", "status": a.Player.Status()})
	})
}
