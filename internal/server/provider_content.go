package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
)

// SpeechSource is the provider-neutral TTS identity attached to one content
// item. Keeping type/ref together lets clients treat speech exactly like
// browse/play targets instead of knowing provider-specific cache keys.
type SpeechSource struct {
	Type string `json:"type"`
	Ref  string `json:"ref"`
}

// ProviderContentItem is the Phase-17 shared browse representation. The
// compatibility aliases (provider_type/provider_id/name/cover/...) are kept so
// older QML/web clients can consume the generic endpoint during migration.
type ProviderContentItem struct {
	Provider    string `json:"provider"`
	Type        string `json:"type"`
	ID          string `json:"id"`
	ParentID    string `json:"parent_id,omitempty"`
	DisplayName string `json:"display_name"`
	Subtitle    string `json:"subtitle,omitempty"`
	Artwork     string `json:"artwork,omitempty"`
	ReleaseDate string `json:"release_date,omitempty"`
	DurationMS  int64  `json:"duration_ms,omitempty"`
	// Creator is the artist, author or publisher alone; Subtitle may mix it
	// with translated words. The keys below are set for search results only,
	// see finishSearchItem.
	Creator     string `json:"creator,omitempty"`
	SearchKey   string `json:"search_key,omitempty"`
	GroupKey    string `json:"group_key,omitempty"`
	IsPlayable  *bool  `json:"is_playable,omitempty"`
	Description string `json:"description,omitempty"`

	Capabilities   MediaCapabilities    `json:"capabilities"`
	SpeechSource   *SpeechSource        `json:"speech_source,omitempty"`
	BrowseTarget   *ContentBrowseTarget `json:"browse_target,omitempty"`
	PlaybackTarget *PlaybackTarget      `json:"playback_target,omitempty"`

	// Temporary compatibility aliases for the established native browse UI.
	ProviderType string `json:"provider_type"`
	ProviderID   string `json:"provider_id"`
	ProviderURI  string `json:"provider_uri,omitempty"`
	Name         string `json:"name"`
	Cover        string `json:"cover,omitempty"`
	PublishedAt  string `json:"published_at,omitempty"`

	SpeechSourceType string `json:"speech_source_type,omitempty"`
	SpeechSourceRef  string `json:"speech_source_ref,omitempty"`
	ResolveKey       string `json:"resolve_key,omitempty"`
	CollectionItem   bool   `json:"collection_item,omitempty"`
	DisplayMode      string `json:"display_mode,omitempty"`
	ResumeHere       bool   `json:"resume_here,omitempty"`

	// Offline actions are capability metadata rather than navigation semantics,
	// so they remain flat while Podcast/ARD use the shared content model.
	OfflineAvailable   bool   `json:"offline_available,omitempty"`
	Requires           string `json:"requires,omitempty"`
	OfflineState       string `json:"offline_state,omitempty"`
	OfflineProgress    int    `json:"offline_progress,omitempty"`
	OfflineSizeBytes   int64  `json:"offline_size_bytes,omitempty"`
	OfflineChildManage bool   `json:"offline_child_manage,omitempty"`
	DownloadAllowed    bool   `json:"download_allowed,omitempty"`
	FeedURL            string `json:"feed_url,omitempty"`
	ShowRef            string `json:"show_ref,omitempty"`
}

type ProviderContentResponse struct {
	ParentProvider   string                `json:"parent_provider"`
	ParentType       string                `json:"parent_type"`
	ParentID         string                `json:"parent_id"`
	Title            string                `json:"title,omitempty"`
	Artwork          string                `json:"artwork,omitempty"`
	Items            []ProviderContentItem `json:"items"`
	Complete         bool                  `json:"complete"`
	IncompleteReason string                `json:"incomplete_reason,omitempty"`
	Total            int                   `json:"total"`
}

func speechSource(sourceType, sourceRef string) *SpeechSource {
	if strings.TrimSpace(sourceType) == "" || strings.TrimSpace(sourceRef) == "" {
		return nil
	}
	return &SpeechSource{Type: sourceType, Ref: sourceRef}
}

func spotifyTargetType(providerType string) string {
	providerType = strings.TrimSpace(providerType)
	if providerType == "" {
		return ""
	}
	if strings.HasPrefix(providerType, "spotify-") {
		return providerType
	}
	return "spotify-" + providerType
}

// normalizeHomeItemTargets bridges all existing provider-specific HomeItem
// fields into the shared Phase-17 contract. It is intentionally additive: old
// fields remain serialized until downstream clients no longer need them.
func normalizeHomeItemTargets(item *HomeItem) {
	if item == nil {
		return
	}
	if item.BrowseTarget == nil {
		switch {
		case item.CollectionBrowse != nil:
			item.BrowseTarget = &ContentBrowseTarget{Provider: "collection", Type: "collection", ID: item.CollectionBrowse.RowID}
		case item.AudibleBrowse != nil:
			item.BrowseTarget = &ContentBrowseTarget{Provider: "audible", Type: "collection", ID: item.AudibleBrowse.RowID}
		case item.ExternalBrowse != nil:
			t := item.ExternalBrowse
			item.BrowseTarget = &ContentBrowseTarget{Provider: t.Provider, Type: t.MediaType, ID: t.ProviderID, URI: t.ProviderURI, Source: t.Source}
		case item.SpotifyBrowse != nil:
			t := item.SpotifyBrowse
			item.BrowseTarget = &ContentBrowseTarget{Provider: "spotify", Type: t.ProviderType, ID: t.ProviderID, URI: "spotify:" + t.ProviderType + ":" + t.ProviderID}
		case item.PodcastBrowse != nil:
			item.BrowseTarget = &ContentBrowseTarget{Provider: "podcast", Type: "feed", ID: item.PodcastBrowse.FeedURL}
		case item.ARDSoundsBrowse != nil:
			item.BrowseTarget = &ContentBrowseTarget{Provider: "ard-sounds", Type: "show", ID: item.ARDSoundsBrowse.ShowRef}
		case item.NASBrowse != nil:
			item.BrowseTarget = &ContentBrowseTarget{Provider: "nas-library", Type: "folder", ID: item.NASBrowse.SourceRef, Path: item.NASBrowse.Path}
		case item.LocalBrowse != nil:
			item.BrowseTarget = &ContentBrowseTarget{Provider: "local-library", Type: "folder", ID: item.LocalBrowse.Path, Path: item.LocalBrowse.Path}
		}
	}
	if item.PlaybackTarget != nil {
		return
	}
	switch {
	case item.ResumeTarget != nil:
		copyTarget := *item.ResumeTarget
		item.PlaybackTarget = &PlaybackTarget{Provider: copyTarget.Provider, Type: "resume", ID: copyTarget.MediaID, Resume: &copyTarget}
	case strings.TrimSpace(item.AudiblePlayASIN) != "":
		item.PlaybackTarget = &PlaybackTarget{Provider: "audible", Type: "audible-book", ID: item.AudiblePlayASIN, Name: item.Title, Cover: item.Cover}
	case item.ExternalPlay != nil:
		t := item.ExternalPlay
		item.PlaybackTarget = &PlaybackTarget{Provider: t.Provider, Type: t.MediaType, ID: t.ProviderID, URI: t.ProviderURI, Source: t.Source, Name: item.Title, Cover: item.Cover}
	case item.SpotifyAlbumResolve != nil:
		copyTarget := *item.SpotifyAlbumResolve
		item.PlaybackTarget = &PlaybackTarget{Provider: "spotify", Type: "spotify-album-resolve", Resolve: &copyTarget, Name: item.Title, Cover: item.Cover}
	case strings.TrimSpace(item.SpotifyPlayURI) != "":
		kind := "track"
		parts := strings.Split(item.SpotifyPlayURI, ":")
		if len(parts) == 3 && parts[0] == "spotify" && parts[1] != "" {
			kind = parts[1]
		}
		item.PlaybackTarget = &PlaybackTarget{Provider: "spotify", Type: spotifyTargetType(kind), ID: item.ID, URI: item.SpotifyPlayURI, Name: item.Title, Cover: item.Cover}
	case item.Command.Action == "folder":
		targetType := "local-folder"
		if item.Kind == "local-playlist" {
			targetType = "local-playlist"
		}
		item.PlaybackTarget = &PlaybackTarget{Provider: item.Provider, Type: targetType, ID: item.Command.FolderID, Name: item.Title, Cover: item.Cover}
	case item.Command.Action == "radio":
		item.PlaybackTarget = &PlaybackTarget{Provider: "radio", Type: "radio-station", ID: item.Command.TrackID, Name: item.Title, Cover: item.Cover}
	}
}

func providerContentBase(provider, itemType, id, parentID, name, subtitle, cover, releaseDate string, durationMS int64, caps MediaCapabilities, sourceType, sourceRef string) ProviderContentItem {
	return ProviderContentItem{
		Provider: provider, Type: itemType, ID: id, ParentID: parentID,
		DisplayName: name, Subtitle: subtitle, Artwork: cover, ReleaseDate: releaseDate, DurationMS: durationMS,
		Capabilities: caps, SpeechSource: speechSource(sourceType, sourceRef),
		ProviderType: itemType, ProviderID: id, Name: name, Cover: cover, PublishedAt: releaseDate,
		SpeechSourceType: sourceType, SpeechSourceRef: sourceRef,
	}
}

func contentFromHomeItem(parentID string, home HomeItem) ProviderContentItem {
	normalizeHomeItemTargets(&home)
	item := providerContentBase(home.Provider, home.Kind, home.ID, parentID, home.Title, home.Subtitle, home.Cover, "", 0, home.Capabilities, home.SpeechSourceType, home.SpeechSourceRef)
	item.BrowseTarget = home.BrowseTarget
	item.PlaybackTarget = home.PlaybackTarget
	item.CollectionItem = home.CollectionItem
	item.OfflineAvailable = home.OfflineAvailable
	item.Requires = home.Requires
	item.DisplayMode = home.DisplayMode
	return item
}

func contentFromSpotifyChild(parent ContentBrowseTarget, child spotifyChild) ProviderContentItem {
	provider := parent.Provider
	if child.ExternalProvider != "" {
		provider = child.ExternalProvider
	}
	item := providerContentBase(provider, child.ProviderType, child.ProviderID, parent.ID, child.Name, child.Subtitle, child.Cover, child.ReleaseDate, child.DurationMS, child.Capabilities, child.SpeechSourceType, child.SpeechSourceRef)
	item.ProviderURI = child.ProviderURI
	item.IsPlayable = child.IsPlayable
	item.ResolveKey = child.ResolveKey
	if child.ExternalProvider != "" {
		if child.Capabilities.CanBrowse {
			item.BrowseTarget = &ContentBrowseTarget{Provider: child.ExternalProvider, Type: child.ProviderType, ID: child.ProviderID, URI: child.ProviderURI, Source: child.ExternalSource}
		} else if child.Capabilities.CanPlay {
			// Starting a track from a Music Assistant album must retain its
			// album context so MA queues the complete ordered album instead
			// of just the selected track.
			contextURI := ""
			if child.ExternalProvider == "music-assistant" && parent.Type == "album" && child.ProviderType == "track" {
				contextURI = strings.TrimSpace(parent.URI)
			}
			item.PlaybackTarget = &PlaybackTarget{Provider: child.ExternalProvider, Type: child.ProviderType, ID: child.ProviderID, URI: child.ProviderURI, ContextURI: contextURI, Source: child.ExternalSource, Name: child.Name, Cover: child.Cover}
		}
		return item
	}
	if child.ResolveKey != "" {
		item.PlaybackTarget = &PlaybackTarget{Provider: "spotify", Type: "spotify-album-resolve", Resolve: &SpotifyAlbumResolveTarget{ArtistID: parent.ID, Key: child.ResolveKey}, Name: child.Name, Cover: child.Cover}
		return item
	}
	switch child.ProviderType {
	case "artist", "show":
		item.BrowseTarget = &ContentBrowseTarget{Provider: "spotify", Type: child.ProviderType, ID: child.ProviderID, URI: child.ProviderURI}
	default:
		// Do not offer a generic playback target for Spotify-confirmed
		// unavailable tracks. Unknown availability remains playable.
		if child.IsPlayable != nil && !*child.IsPlayable {
			return item
		}
		contextURI := ""
		if child.ProviderType == "track" || child.ProviderType == "episode" {
			contextURI = strings.TrimSpace(parent.URI)
			if contextURI == "" && parent.Provider == "spotify" && parent.Type != "" && parent.ID != "" {
				contextURI = "spotify:" + parent.Type + ":" + parent.ID
			}
		}
		item.PlaybackTarget = &PlaybackTarget{Provider: "spotify", Type: spotifyTargetType(child.ProviderType), ID: child.ProviderID, URI: child.ProviderURI, ContextURI: contextURI, Name: child.Name, Cover: child.Cover}
	}
	return item
}

// Album sort mode follows the artist's navigation row. The optional source
// disambiguates a single artist reused in multiple differently sorted rows.
var firstAlbumNumber = regexp.MustCompile(`[0-9]+`)

func (a *API) spotifyArtistSortMode(artistID, sourceRow string) string {
	if a.Store == nil {
		return ""
	}
	rowID := strings.TrimSpace(sourceRow)
	if rowID == "" {
		item, found, err := a.Store.FindSpotifyContentItemByProvider("artist", artistID)
		if err != nil || !found {
			return ""
		}
		rowID = item.RowID
	}
	for _, cat := range a.currentHomeConfig().Categories {
		for _, row := range cat.Rows {
			if row.ID == rowID && row.Provider == "spotify" {
				return row.SortMode
			}
		}
	}
	return ""
}

func sortSpotifyArtistAlbums(items []ProviderContentItem, mode string) {
	switch mode {
	case "alpha_asc":
		sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
	case "alpha_desc":
		sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Name) > strings.ToLower(items[j].Name) })
	case "natural_asc", "natural_desc":
		sort.SliceStable(items, func(i, j int) bool {
			cmp := compareNaturalTitle(items[i].Name, items[j].Name)
			if mode == "natural_desc" {
				return cmp > 0
			}
			return cmp < 0
		})
	case "date_asc", "date_desc":
		sort.SliceStable(items, func(i, j int) bool {
			ai, aj := items[i].ReleaseDate, items[j].ReleaseDate
			if ai == "" {
				return false
			}
			if aj == "" {
				return true
			}
			if mode == "date_asc" {
				return ai < aj
			}
			return ai > aj
		})
	case "numeric_asc", "numeric_desc":
		number := func(name string) (int, bool) {
			s := firstAlbumNumber.FindString(name)
			if s == "" {
				return 0, false
			}
			n, err := strconv.Atoi(s)
			return n, err == nil
		}
		sort.SliceStable(items, func(i, j int) bool {
			ni, oki := number(items[i].Name)
			nj, okj := number(items[j].Name)
			if !oki {
				return false
			}
			if !okj {
				return true
			}
			if ni == nj {
				return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
			}
			if mode == "numeric_asc" {
				return ni < nj
			}
			return ni > nj
		})
	}
}

func (a *API) browseProviderContent(ctx context.Context, target ContentBrowseTarget) (ProviderContentResponse, error) {
	resp := ProviderContentResponse{ParentProvider: target.Provider, ParentType: target.Type, ParentID: target.ID, Items: []ProviderContentItem{}, Complete: true}
	if target.Type == "album-tracks" && (target.Provider == "local-library" || target.Provider == "nas-library" || target.Provider == usbProvider && a.usbMediaVisible()) {
		return a.localAlbumTracks(target)
	}
	switch target.Provider {
	case "collection":
		if _, ok := a.collectionRow(target.ID); !ok {
			return resp, fmt.Errorf("collection %q not found", target.ID)
		}
		legacy := a.collectionChildren(target.ID)
		resp.ParentType, resp.ParentID, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Complete, legacy.Total
		for _, child := range legacy.Items {
			resp.Items = append(resp.Items, contentFromHomeItem(target.ID, child.HomeItem))
		}
	case "spotify":
		legacy, err := a.spotifyChildren(ctx, spotify.ResourceType(target.Type), target.ID)
		if err != nil {
			return resp, err
		}
		resp.ParentType, resp.ParentID, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Complete, legacy.Total
		resp.IncompleteReason = legacy.IncompleteReason
		for _, child := range legacy.Items {
			resp.Items = append(resp.Items, contentFromSpotifyChild(target, child))
		}
		if target.Type == "artist" {
			sortSpotifyArtistAlbums(resp.Items, a.spotifyArtistSortMode(target.ID, target.Source))
		}
	case "podcast":
		legacy, err := a.podcastFeed(ctx, target.ID)
		if err != nil {
			return resp, err
		}
		resp.ParentType, resp.ParentID, resp.Title, resp.Artwork, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Title, legacy.Cover, legacy.Complete, legacy.Total
		for _, child := range legacy.Items {
			item := providerContentBase("podcast", child.ProviderType, child.ProviderID, legacy.ParentID, child.Name, child.Subtitle, child.Cover, child.PublishedAt, child.DurationMS, child.Capabilities, child.SpeechSourceType, child.SpeechSourceRef)
			item.Description = child.Description
			item.FeedURL = child.FeedURL
			item.OfflineState, item.OfflineProgress, item.OfflineSizeBytes, item.OfflineChildManage = child.OfflineState, child.OfflineProgress, child.OfflineSizeBytes, child.OfflineChildManage
			item.PlaybackTarget = &PlaybackTarget{Provider: "podcast", Type: "podcast-episode", ID: child.ProviderID, ContextURI: child.FeedURL, Name: child.Name, Cover: child.Cover}
			resp.Items = append(resp.Items, item)
		}
	case "ard-sounds":
		legacy, err := a.ardSoundsShow(ctx, target.ID)
		if err != nil {
			return resp, err
		}
		resp.ParentType, resp.ParentID, resp.Title, resp.Artwork, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Title, legacy.Cover, legacy.Complete, legacy.Total
		for _, child := range legacy.Items {
			item := providerContentBase("ard-sounds", child.ProviderType, child.ProviderID, legacy.ParentID, child.Name, child.Subtitle, child.Cover, child.PublishedAt, child.DurationMS, child.Capabilities, child.SpeechSourceType, child.SpeechSourceRef)
			item.Description, item.ShowRef = child.Description, child.ShowRef
			item.DownloadAllowed = child.DownloadAllowed
			item.OfflineState, item.OfflineProgress, item.OfflineSizeBytes, item.OfflineChildManage = child.OfflineState, child.OfflineProgress, child.OfflineSizeBytes, child.OfflineChildManage
			item.PlaybackTarget = &PlaybackTarget{Provider: "ard-sounds", Type: "ard-sounds-episode", ID: child.ProviderID, ContextURI: child.ShowRef, Name: child.Name, Cover: child.Cover}
			resp.Items = append(resp.Items, item)
		}
	case "nas-library", usbProvider:
		if target.Provider == usbProvider && (!isUSBSource(target.ID) || !a.usbMediaVisible()) {
			return resp, errors.New("USB medium not available")
		} else if target.Provider != usbProvider && isUSBSource(target.ID) {
			return resp, errors.New("not a NAS source")
		}
		legacy, err := a.nasBrowseChildrenSorted(target.ID, target.Path, target.SortMode)
		if err != nil {
			return resp, err
		}
		resp.ParentType, resp.ParentID, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Complete, legacy.Total
		for _, child := range legacy.Items {
			item := providerContentBase(target.Provider, child.ProviderType, child.ProviderID, legacy.ParentID, child.Name, child.Subtitle, child.Cover, "", 0, child.Capabilities, child.SpeechSourceType, child.SpeechSourceRef)
			item.ProviderURI = child.ProviderURI
			if child.ProviderType == "nas-folder" {
				item.BrowseTarget = &ContentBrowseTarget{Provider: target.Provider, Type: "folder", ID: child.ProviderURI, Path: child.ProviderID, SortMode: target.SortMode}
			} else if child.ProviderType == "local-folder" {
				item.PlaybackTarget = &PlaybackTarget{Provider: target.Provider, Type: "local-folder", ID: child.ProviderID, Name: child.Name, Cover: child.Cover}
			}
			resp.Items = append(resp.Items, item)
		}
	case "local-library":
		if strings.HasPrefix(target.Type, "metadata-") {
			return a.localMetadataBrowse(target)
		}
		path := target.Path
		if path == "" {
			path = target.ID
		}
		legacy, err := a.localBrowseChildrenSorted(path, target.SortMode)
		if err != nil {
			return resp, err
		}
		resp.ParentType, resp.ParentID, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Complete, legacy.Total
		for _, child := range legacy.Items {
			item := providerContentBase("local-library", child.ProviderType, child.ProviderID, legacy.ParentID, child.Name, child.Subtitle, child.Cover, "", 0, child.Capabilities, child.SpeechSourceType, child.SpeechSourceRef)
			item.ProviderURI = child.ProviderURI
			switch child.ProviderType {
			case "local-directory":
				item.BrowseTarget = &ContentBrowseTarget{Provider: "local-library", Type: "folder", ID: child.ProviderID, Path: child.ProviderID, SortMode: target.SortMode}
			case "local-metadata-root":
				item.BrowseTarget = &ContentBrowseTarget{Provider: "local-library", Type: "metadata-root", ID: "metadata"}
			case "local-folder":
				item.PlaybackTarget = &PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: child.ProviderID, Name: child.Name, Cover: child.Cover}
			case "local-playlist":
				item.PlaybackTarget = &PlaybackTarget{Provider: "local-library", Type: "local-playlist", ID: child.ProviderID, Name: child.Name, Cover: child.Cover}
			}
			resp.Items = append(resp.Items, item)
		}
	case "audible":
		legacy := a.audibleCollectionChildren(target.ID)
		resp.ParentType, resp.ParentID, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Complete, legacy.Total
		for _, child := range legacy.Items {
			item := providerContentBase("audible", child.ProviderType, child.ProviderID, legacy.ParentID, child.Name, child.Subtitle, child.Cover, "", 0, child.Capabilities, "", "")
			item.PlaybackTarget = &PlaybackTarget{Provider: "audible", Type: "audible-book", ID: child.ProviderID, Name: child.Name, Cover: child.Cover}
			resp.Items = append(resp.Items, item)
		}
	case "tidal":
		return a.browseTIDALContent(ctx, target)
	case "music-assistant", "jellyfin":
		var legacy spotifyChildrenResponse
		var err error
		if target.Provider == "music-assistant" {
			legacy, err = a.musicAssistantChildren(ctx, target.Type, target.ID, target.URI, target.Source, target.SortMode)
		} else {
			legacy, err = a.jellyfinChildren(ctx, target.Type, target.ID)
		}
		if err != nil {
			return resp, err
		}
		resp.ParentType, resp.ParentID, resp.Complete, resp.Total = legacy.ParentType, legacy.ParentID, legacy.Complete, legacy.Total
		for _, child := range legacy.Items {
			item := contentFromSpotifyChild(target, child)
			if child.ProviderType == maLibraryType && item.BrowseTarget != nil {
				item.BrowseTarget.SortMode = target.SortMode // the letters of a long list
			}
			resp.Items = append(resp.Items, item)
		}
	default:
		return resp, fmt.Errorf("provider %q does not support browsing", target.Provider)
	}
	if target.Provider == "local-library" || target.Provider == "nas-library" {
		cfg := a.localAlbumTapSettings()
		for i := range resp.Items {
			applyLocalAlbumChild(cfg, &resp.Items[i])
		}
	}
	if resp.Total == 0 {
		resp.Total = len(resp.Items)
	}
	return resp, nil
}

func playbackProvider(target PlaybackTarget) string {
	if target.Resume != nil && strings.TrimSpace(target.Resume.Provider) != "" {
		return target.Resume.Provider
	}
	if strings.TrimSpace(target.Provider) != "" {
		return target.Provider
	}
	switch {
	case strings.HasPrefix(target.Type, "spotify-"):
		return "spotify"
	case strings.HasPrefix(target.Type, "ard-sounds-"):
		return "ard-sounds"
	case strings.HasPrefix(target.Type, "podcast-"):
		return "podcast"
	case strings.HasPrefix(target.Type, "audible-"):
		return "audible"
	case target.Type == audiobookshelfTargetType:
		return absProvider
	case target.Type == "radio-station" || target.Type == radioCatalogType:
		return "radio"
	case target.Type == "local-folder" || target.Type == "local-playlist":
		return "local-library"
	}
	return ""
}

func (a *API) registerProviderContentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/library/album-rules", a.serveLocalAlbumRules)
	mux.HandleFunc("GET /api/content/browse", func(w http.ResponseWriter, r *http.Request) {
		target := ContentBrowseTarget{
			Provider: strings.TrimSpace(r.URL.Query().Get("provider")),
			Type:     strings.TrimSpace(r.URL.Query().Get("type")),
			ID:       strings.TrimSpace(r.URL.Query().Get("id")),
			URI:      strings.TrimSpace(r.URL.Query().Get("uri")),
			Path:     strings.TrimSpace(r.URL.Query().Get("path")),
			Source:   strings.TrimSpace(r.URL.Query().Get("source")),
			SortMode: strings.TrimSpace(r.URL.Query().Get("sort_mode")),
		}
		if target.Provider == "" || target.Type == "" {
			problem(w, http.StatusBadRequest, errors.New("content browse target requires provider and type"))
			return
		}
		if target.Provider == "spotify" {
			resourceType := spotify.ResourceType(target.Type)
			if err := a.spotifyReadyFor(resourceType); err != nil {
				problem(w, http.StatusServiceUnavailable, err)
				return
			}
			if r.URL.Query().Get("poll") == "" {
				a.touchSpotifyUse()
			}
		}
		if settings := a.parentalSettings(); settings.Enabled && parentalProviderBlocked(settings, target.Provider) {
			problem(w, http.StatusForbidden, fmt.Errorf("parental control: provider %s is blocked", target.Provider))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if target.Provider == "spotify" {
			ctx = context.WithValue(ctx, spotifyBrowseFlagsKey{}, spotifyBrowseFlagsFromRequest(r))
		}
		response, err := a.browseProviderContent(ctx, target)
		if err != nil {
			if target.Provider == "spotify" {
				spotifyProblem(w, err)
				return
			}
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, response)
	})

	mux.HandleFunc("POST /api/content/play", func(w http.ResponseWriter, r *http.Request) {
		var target PlaybackTarget
		if err := decode(w, r, &target); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		playTimeout := 12 * time.Second
		if target.Provider == "tidal" {
			playTimeout = 45 * time.Second
		} else if target.Type == "spotify-album" {
			playTimeout = 45 * time.Second
		} else if target.Type == "spotify-playlist" {
			playTimeout = 50 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), playTimeout)
		defer cancel()
		target.resumeFolder = target.Type == "local-folder"
		if target.Type == "random-playback" {
			// The same timeout covers browsing and playback, and the chosen
			// source comes from the saved, server-validated audio allowlist.
			chosen, err := a.resolveRandomPlaybackTarget(ctx)
			if err != nil {
				code := http.StatusBadRequest
				if errors.Is(err, errParentalPlaybackLocked) || strings.Contains(err.Error(), "parental control") {
					code = http.StatusForbidden
				}
				problem(w, code, err)
				return
			}
			target = chosen
		}
		var openNowPlaying bool
		if err := a.executePlaybackTarget(ctx, target, &openNowPlaying); err != nil {
			code := http.StatusBadGateway
			if errors.Is(err, errParentalPlaybackLocked) || strings.Contains(err.Error(), "parental control") {
				code = http.StatusForbidden
			} else if strings.Contains(err.Error(), "incomplete") || strings.Contains(err.Error(), "unknown playback") {
				code = http.StatusBadRequest
			}
			problem(w, code, err)
			return
		}
		provider := playbackProvider(target)
		response := map[string]any{"started": true, "provider": provider, "player_source": "local"}
		if provider == "spotify" {
			response["player_source"] = "spotify"
			if a.Spotify != nil {
				response["status"] = a.spotifyStatusResponse(a.Spotify.Status())
			}
		} else if provider == "music-assistant" {
			response["player_source"] = "external"
			response["open_now_playing"] = openNowPlaying
			response["message"] = "Music Assistant gestartet."
		} else if a.Player != nil {
			response["status"] = a.Player.Status()
		}
		jsonResponse(w, http.StatusOK, response)
	})
}
