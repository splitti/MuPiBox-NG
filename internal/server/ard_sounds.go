package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/core"
	ardsoundsprovider "mupibox/internal/providers/ardsounds"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

type ardSoundsEpisodeItem struct {
	ProviderType       string            `json:"provider_type"`
	ProviderID         string            `json:"provider_id"`
	Name               string            `json:"name"`
	Subtitle           string            `json:"subtitle,omitempty"`
	Cover              string            `json:"cover,omitempty"`
	DurationMS         int64             `json:"duration_ms,omitempty"`
	Description        string            `json:"description,omitempty"`
	PublishedAt        string            `json:"published_at,omitempty"`
	ShowRef            string            `json:"show_ref"`
	ShowTitle          string            `json:"show_title"`
	Capabilities       MediaCapabilities `json:"capabilities"`
	SpeechSourceType   string            `json:"speech_source_type,omitempty"`
	SpeechSourceRef    string            `json:"speech_source_ref,omitempty"`
	DownloadAllowed    bool              `json:"download_allowed,omitempty"`
	OfflineState       string            `json:"offline_state,omitempty"`
	OfflineProgress    int               `json:"offline_progress,omitempty"`
	OfflineSizeBytes   int64             `json:"offline_size_bytes,omitempty"`
	OfflineChildManage bool              `json:"offline_child_manage,omitempty"`
}

type ardSoundsShowResponse struct {
	ParentType string                 `json:"parent_type"`
	ParentID   string                 `json:"parent_id"`
	Title      string                 `json:"title"`
	Cover      string                 `json:"cover,omitempty"`
	Items      []ardSoundsEpisodeItem `json:"items"`
	Complete   bool                   `json:"complete"`
	Total      int                    `json:"total"`
}

func validateARDSoundsNavigation(nav store.Navigation) error {
	for _, category := range nav.Categories {
		for _, row := range category.Rows {
			if row.Provider != "ard-sounds" {
				continue
			}
			if row.SourceType != "show" {
				return fmt.Errorf("media %s: ARD Sounds source_type must be show", row.ID)
			}
			if _, err := ardsoundsprovider.ParseShowReference(row.SourceRef); err != nil {
				return fmt.Errorf("media %s: %w", row.ID, err)
			}
		}
	}
	return nil
}

func (a *API) ardSoundsClient() *ardsoundsprovider.Client {
	a.ardSoundsOnce.Do(func() {
		if a.ARDSounds == nil {
			a.ARDSounds = ardsoundsprovider.NewClient()
		}
	})
	return a.ARDSounds
}

func (a *API) ardSoundsItemsForRow(row HomeRowConfig) []HomeItem {
	reference := strings.TrimSpace(row.SourceRef)
	if row.SourceType != "show" {
		return []HomeItem{}
	}
	showID, err := ardsoundsprovider.ParseShowReference(reference)
	if err != nil {
		return []HomeItem{}
	}
	title := "ARD Sounds"
	// The on-disk cover is stable across backend restarts; PeekShow is not.
	cover := a.cachedARDSoundsArtwork(showID)
	if cached, ok := a.ardSoundsClient().PeekShow(showID); ok {
		if cover == "" {
			cover = cached.Cover
		}
		if strings.TrimSpace(cached.Title) != "" {
			title = cached.Title
		}
	}
	return []HomeItem{{
		ID:               "ard-sounds-" + row.ID,
		Kind:             "ard-sounds-show",
		Title:            title,
		Subtitle:         "ARD Sounds",
		Cover:            cover,
		Provider:         "ard-sounds",
		OfflineAvailable: len(a.offlineEntries("ard-sounds", showID)) > 0,
		Capabilities:     CapabilitiesForKind("ard-sounds-show"),
		SpeechSourceType: "ard-sounds-show",
		SpeechSourceRef:  showID,
		ARDSoundsBrowse:  &ARDSoundsBrowseTarget{ShowRef: showID},
	}}
}

func (a *API) ardSoundsOfflineStatus(episodeID string, downloadAllowed bool) podcastOfflineStatus {
	canManage := downloadAllowed
	if meta, ok := a.readPodcastOfflineMeta(episodeID); ok && meta.Provider == "ard-sounds" {
		// A previously permitted local copy must always remain deletable even
		// if ARD later withdraws the download permission for the source asset.
		canManage = true
	}
	return a.offlineStatusFor(episodeID, "ard-sounds", canManage)
}

func (a *API) ardSoundsEpisodeItemFromMeta(meta podcastOfflineMeta) ardSoundsEpisodeItem {
	childManage := !a.parentalOfflineChangesBlocked()
	return ardSoundsEpisodeItem{
		ProviderType: "ard-sounds-episode", ProviderID: meta.MediaID,
		Name: meta.Title, Subtitle: meta.Subtitle, Cover: meta.Cover,
		DurationMS: meta.DurationMS, PublishedAt: meta.PublishedAt,
		ShowRef: meta.ContextID, ShowTitle: meta.ContextTitle,
		Capabilities:       CapabilitiesForKind("ard-sounds-episode"),
		SpeechSourceType:   "ard-sounds-episode",
		SpeechSourceRef:    meta.MediaID,
		OfflineState:       "offline",
		OfflineSizeBytes:   meta.SizeBytes,
		OfflineChildManage: childManage,
	}
}

func ardSoundsEpisodeSubtitle(ep ardsoundsprovider.Episode) string {
	parts := []string{}
	if strings.TrimSpace(ep.Publisher) != "" {
		parts = append(parts, strings.TrimSpace(ep.Publisher))
	}
	if !ep.Published.IsZero() {
		parts = append(parts, ep.Published.Local().Format("02.01.2006"))
	}
	if ep.DurationSec > 0 {
		minutes := (ep.DurationSec + 30) / 60
		if minutes < 60 {
			parts = append(parts, fmt.Sprintf("%d min", minutes))
		} else {
			hours, rest := minutes/60, minutes%60
			if rest == 0 {
				parts = append(parts, fmt.Sprintf("%d h", hours))
			} else {
				parts = append(parts, fmt.Sprintf("%d h %d min", hours, rest))
			}
		}
	}
	return strings.Join(parts, " · ")
}

func (a *API) ardSoundsShow(ctx context.Context, reference string) (ardSoundsShowResponse, error) {
	showID, err := ardsoundsprovider.ParseShowReference(reference)
	if err != nil {
		return ardSoundsShowResponse{}, err
	}
	show, err := a.ardSoundsClient().FetchShow(ctx, showID)
	if err != nil {
		a.RequestInternetCheck()
		cached := a.offlineEntries("ard-sounds", showID)
		if len(cached) == 0 {
			return ardSoundsShowResponse{}, err
		}
		items := make([]ardSoundsEpisodeItem, 0, len(cached))
		title := "ARD Sounds"
		cover := ""
		for _, meta := range cached {
			if strings.TrimSpace(meta.ContextTitle) != "" {
				title = meta.ContextTitle
			}
			if cover == "" {
				cover = meta.Cover
			}
			items = append(items, a.ardSoundsEpisodeItemFromMeta(meta))
		}
		return ardSoundsShowResponse{
			ParentType: "ard-sounds-show", ParentID: showID, Title: title,
			Cover: cover, Items: items, Complete: true, Total: len(items),
		}, nil
	}
	a.registerARDSoundsSpeech(ctx, show)
	a.scheduleARDSoundsArtwork(show.ID, show.Cover)
	items := make([]ardSoundsEpisodeItem, 0, len(show.Episodes))
	for _, ep := range show.Episodes {
		published := ""
		if !ep.Published.IsZero() {
			published = ep.Published.UTC().Format(time.RFC3339)
		}
		status := a.ardSoundsOfflineStatus(ep.ID, ep.DownloadAllowed)
		if a.parentalOfflineChangesBlocked() {
			status.ChildManage = false
		}
		items = append(items, ardSoundsEpisodeItem{
			ProviderType:       "ard-sounds-episode",
			ProviderID:         ep.ID,
			Name:               ep.Title,
			Subtitle:           ardSoundsEpisodeSubtitle(ep),
			Cover:              ep.Cover,
			DurationMS:         ep.DurationSec * 1000,
			Description:        ep.Description,
			PublishedAt:        published,
			ShowRef:            show.ID,
			ShowTitle:          show.Title,
			Capabilities:       CapabilitiesForKind("ard-sounds-episode"),
			SpeechSourceType:   "ard-sounds-episode",
			SpeechSourceRef:    ep.ID,
			DownloadAllowed:    ep.DownloadAllowed,
			OfflineState:       status.State,
			OfflineProgress:    status.Progress,
			OfflineSizeBytes:   status.SizeBytes,
			OfflineChildManage: status.ChildManage,
		})
	}
	return ardSoundsShowResponse{
		ParentType: "ard-sounds-show", ParentID: show.ID, Title: show.Title,
		Cover: show.Cover, Items: items, Complete: show.Complete, Total: len(items),
	}, nil
}

func (a *API) registerARDSoundsSpeech(ctx context.Context, show ardsoundsprovider.Show) {
	if !a.automaticTTSPreRenderingEnabled() || a.Store == nil {
		return
	}
	if _, ok, err := a.Store.CurrentTTSGeneration(); err != nil || !ok {
		return
	}
	a.autoEnsureTTS(ctx, "ard-sounds-show", show.ID, show.Title, tts.PriorityLow)
	for _, ep := range show.Episodes {
		if ctx.Err() != nil {
			return
		}
		a.autoEnsureTTS(ctx, "ard-sounds-episode", ep.ID, ep.Title, tts.PriorityLow)
	}
}

func (a *API) playARDSounds(ctx context.Context, episodeID, showRef string) error {
	return a.playARDSoundsWithRestart(ctx, episodeID, showRef, false)
}

func (a *API) playARDSoundsWithRestart(ctx context.Context, episodeID, showRef string, restart bool) error {
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	if meta, ok := a.readPodcastOfflineMeta(episodeID); ok && meta.Provider == "ard-sounds" {
		contextRef := meta.ContextID
		if strings.TrimSpace(contextRef) == "" {
			contextRef = strings.TrimSpace(showRef)
		}
		contextTitle := meta.ContextTitle
		if strings.TrimSpace(contextTitle) == "" {
			contextTitle = "ARD Sounds"
		}
		if err := a.checkTileKeys(a.mediaTileKeys("ard-sounds", contextRef, episodeID), time.Now()); err != nil {
			return err
		}
		if err := a.pauseSpotifyIfPlaying("ard-sounds"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Restart: restart,
			Action: "ard-sounds", StreamURL: "http://127.0.0.1:8090/api/podcast/offline/file/" + podcastOfflineKey(episodeID),
			Title: meta.Title, TrackID: episodeID, Cover: meta.Cover,
			ContextID: contextRef, ContextTitle: contextTitle,
		})
	}
	playback, err := a.ardSoundsClient().ResolveEpisode(ctx, episodeID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(playback.StreamURL) == "" {
		return errors.New("ARD Sounds returned no playable audio stream")
	}
	title := strings.TrimSpace(playback.Title)
	if title == "" {
		title = "ARD Sounds"
	}
	contextTitle := strings.TrimSpace(playback.ShowTitle)
	if contextTitle == "" {
		contextTitle = "ARD Sounds"
	}
	contextRef := strings.TrimSpace(playback.ShowRef)
	if contextRef == "" {
		contextRef = strings.TrimSpace(showRef)
	}
	if err := a.checkTileKeys(a.mediaTileKeys("ard-sounds", contextRef, episodeID), time.Now()); err != nil {
		return err
	}
	if err := a.pauseSpotifyIfPlaying("ard-sounds"); err != nil {
		return err
	}
	return a.Player.Execute(core.Command{Restart: restart,
		Action:       "ard-sounds",
		StreamURL:    playback.StreamURL,
		Title:        title,
		TrackID:      episodeID,
		Cover:        playback.Cover,
		ContextID:    contextRef,
		ContextTitle: contextTitle,
	})
}

func (a *API) registerARDSoundsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/ard-sounds/search", func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		if len([]rune(query)) < 3 {
			problem(w, http.StatusBadRequest, errors.New("ARD Sounds search requires at least 3 characters"))
			return
		}
		if len([]rune(query)) > 120 {
			problem(w, http.StatusBadRequest, errors.New("ARD Sounds search is too long"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		items, err := a.ardSoundsClient().SearchShows(ctx, query, 15)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})

	// Lightweight metadata lookup for existing Admin rows created before
	// the selected show title was used as the editor heading. Do not fetch
	// hundreds of episodes merely to resolve the name of a media source.
	mux.HandleFunc("GET /api/admin/ard-sounds/show-metadata", func(w http.ResponseWriter, r *http.Request) {
		reference := strings.TrimSpace(r.URL.Query().Get("ref"))
		if _, err := ardsoundsprovider.ParseShowReference(reference); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		title, cover, err := a.ardSoundsClient().FetchShowArtwork(ctx, reference)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{"title": title, "cover": cover})
	})

	mux.HandleFunc("GET /api/ard-sounds/show", func(w http.ResponseWriter, r *http.Request) {
		reference := strings.TrimSpace(r.URL.Query().Get("ref"))
		if _, err := ardsoundsprovider.ParseShowReference(reference); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		resp, err := a.ardSoundsShow(ctx, reference)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, resp)
	})

	mux.HandleFunc("GET /api/ard-sounds/offline/status", func(w http.ResponseWriter, r *http.Request) {
		episodeID := strings.TrimSpace(r.URL.Query().Get("episode_id"))
		showRef := strings.TrimSpace(r.URL.Query().Get("show_ref"))
		if episodeID == "" {
			problem(w, http.StatusBadRequest, errors.New("episode_id is required"))
			return
		}
		if showRef != "" {
			if _, err := ardsoundsprovider.ParseShowReference(showRef); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
		}
		downloadAllowed := false
		if ep, _, ok := a.ardSoundsClient().PeekEpisode(episodeID); ok {
			downloadAllowed = ep.DownloadAllowed
		} else if showRef != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			if show, err := a.ardSoundsClient().FetchShow(ctx, showRef); err == nil {
				for _, ep := range show.Episodes {
					if ep.ID == episodeID {
						downloadAllowed = ep.DownloadAllowed
						break
					}
				}
			}
		}
		jsonResponse(w, http.StatusOK, a.ardSoundsOfflineStatus(episodeID, downloadAllowed))
	})
	mux.HandleFunc("POST /api/ard-sounds/offline/download", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			EpisodeID string `json:"episode_id"`
			ShowRef   string `json:"show_ref"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(input.ShowRef) != "" {
			if _, err := ardsoundsprovider.ParseShowReference(input.ShowRef); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
		}
		storage, err := a.offlineStorageStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if storage.Critical {
			problem(w, http.StatusInsufficientStorage, errors.New("less than 5% free storage"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		playback, err := a.ardSoundsClient().ResolveEpisode(ctx, input.EpisodeID)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if !playback.DownloadAllowed || strings.TrimSpace(playback.DownloadURL) == "" {
			problem(w, http.StatusForbidden, errors.New("ARD Sounds does not permit an offline download for this episode"))
			return
		}
		token, owned := a.reservePodcastTransfer(playback.ID)
		if !owned {
			jsonResponse(w, http.StatusAccepted, map[string]any{"started": false, "episode_id": playback.ID})
			return
		}
		showRef := strings.TrimSpace(playback.ShowRef)
		if showRef == "" {
			showRef = strings.TrimSpace(input.ShowRef)
		}
		subtitle, published := "", ""
		if ep, _, ok := a.ardSoundsClient().PeekEpisode(playback.ID); ok {
			subtitle = ardSoundsEpisodeSubtitle(ep)
			if !ep.Published.IsZero() {
				published = ep.Published.UTC().Format(time.RFC3339)
			}
		}
		spec := offlineAudioSpec{
			Provider: "ard-sounds", MediaID: playback.ID, ContextID: showRef,
			ContextTitle: playback.ShowTitle, Title: playback.Title, Subtitle: subtitle,
			Cover: playback.Cover, SourceURL: playback.DownloadURL, SourceMIME: playback.DownloadMIME,
			DurationMS: playback.DurationSec * 1000, PublishedAt: published,
		}
		// downloadOfflineAudio owns the full reserve/finish lifecycle for
		// this token (see PROV-001) -- no separate finish call here.
		a.runBackground(func(ctx context.Context) {
			_ = a.downloadOfflineAudio(ctx, spec, true, token)
		})
		jsonResponse(w, http.StatusAccepted, map[string]any{"started": true, "episode_id": playback.ID})
	})
	mux.HandleFunc("POST /api/ard-sounds/offline/delete", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			EpisodeID string `json:"episode_id"`
			ShowRef   string `json:"show_ref"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		meta, ok := a.readPodcastOfflineMeta(input.EpisodeID)
		if ok {
			if meta.Provider != "ard-sounds" {
				problem(w, http.StatusBadRequest, errors.New("offline item is not an ARD Sounds episode"))
				return
			}
			if strings.TrimSpace(input.ShowRef) != "" && meta.ContextID != strings.TrimSpace(input.ShowRef) {
				problem(w, http.StatusBadRequest, errors.New("ARD Sounds offline item does not belong to this show"))
				return
			}
			if err := a.deletePodcastOffline(input.EpisodeID, meta.ContextID, false); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"deleted": true, "episode_id": input.EpisodeID})
	})

	mux.HandleFunc("POST /api/ard-sounds/play", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			EpisodeID string `json:"episode_id"`
			ShowRef   string `json:"show_ref"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if err := a.playARDSounds(ctx, input.EpisodeID, input.ShowRef); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"provider": "ard-sounds", "status": a.Player.Status()})
	})
}
