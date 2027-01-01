package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

const externalProviderTimeout = 12 * time.Second

type externalSearchItem struct {
	Provider    string `json:"provider"`
	MediaType   string `json:"media_type"`
	ProviderID  string `json:"provider_id"`
	ProviderURI string `json:"provider_uri"`
	Source      string `json:"source,omitempty"`
	Name        string `json:"name"`
	Subtitle    string `json:"subtitle,omitempty"`
	Cover       string `json:"cover,omitempty"`
	// Creator is the artist alone, used to recognise the same work at
	// several providers.
	Creator string `json:"-"`
}

type externalContentCreateRequest struct {
	RowID       string `json:"row_id"`
	MediaType   string `json:"media_type"`
	ProviderID  string `json:"provider_id"`
	ProviderURI string `json:"provider_uri"`
	Source      string `json:"source,omitempty"`
	Name        string `json:"name"`
	Subtitle    string `json:"subtitle,omitempty"`
	Cover       string `json:"cover,omitempty"`
}

type externalPlayRequest struct {
	MediaType   string `json:"media_type"`
	ProviderID  string `json:"provider_id"`
	ProviderURI string `json:"provider_uri"`
	Name        string `json:"name,omitempty"`
	Cover       string `json:"cover,omitempty"`
}

type maRPCResponse struct {
	Result    json.RawMessage `json:"result"`
	ErrorCode int             `json:"error_code"`
	Details   string          `json:"details"`
}

type maMediaImage struct {
	Path               string `json:"path"`
	Provider           string `json:"provider"`
	RemotelyAccessible bool   `json:"remotely_accessible"`
	ProxyID            string `json:"proxy_id"`
}

type maMediaItem struct {
	ItemID    string  `json:"item_id"`
	Provider  string  `json:"provider"`
	Name      string  `json:"name"`
	URI       string  `json:"uri"`
	MediaType string  `json:"media_type"`
	Duration  float64 `json:"duration"`
	Artists   []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Authors maNames `json:"authors"` // audiobooks
	Album   *struct {
		Name string `json:"name"`
	} `json:"album"`
	Metadata struct {
		Images []maMediaImage `json:"images"`
	} `json:"metadata"`
}

type jellyfinItem struct {
	ID              string   `json:"Id"`
	Name            string   `json:"Name"`
	Type            string   `json:"Type"`
	MediaType       string   `json:"MediaType"`
	AlbumArtist     string   `json:"AlbumArtist"`
	Album           string   `json:"Album"`
	ProductionYear  int      `json:"ProductionYear"`
	PrimaryImageTag string   `json:"PrimaryImageTag"`
	CollectionType  string   `json:"CollectionType"`
	RunTimeTicks    int64    `json:"RunTimeTicks"`
	Artists         []string `json:"Artists"`
	UserData        struct {
		PlaybackPositionTicks int64  `json:"PlaybackPositionTicks"`
		Played                bool   `json:"Played"`
		LastPlayedDate        string `json:"LastPlayedDate"`
	} `json:"UserData"`
}

type jellyfinItemsResponse struct {
	Items            []jellyfinItem `json:"Items"`
	TotalRecordCount int            `json:"TotalRecordCount"`
}

type jellyfinUser struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

func externalProviderValid(provider string) bool {
	return provider == "music-assistant" || provider == "jellyfin"
}

func externalProviderSettings(settings store.BoxSettings, provider string) store.RemoteMediaProviderSettings {
	if provider == "music-assistant" {
		return settings.Providers.MusicAssistant
	}
	return settings.Providers.Jellyfin
}

func (a *API) externalProviderConfig(provider string) (store.RemoteMediaProviderSettings, string, error) {
	if a.Store == nil {
		return store.RemoteMediaProviderSettings{}, "", errors.New("persistent store unavailable")
	}
	if !externalProviderValid(provider) {
		return store.RemoteMediaProviderSettings{}, "", fmt.Errorf("unsupported provider %q", provider)
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		return store.RemoteMediaProviderSettings{}, "", err
	}
	if !ok {
		return store.RemoteMediaProviderSettings{}, "", errors.New("settings not initialized")
	}
	cfg := externalProviderSettings(settings, provider)
	token, _, err := a.Store.LoadExternalProviderToken(provider)
	if err != nil {
		return cfg, "", err
	}
	return cfg, token, nil
}

func providerHTTPClient() *http.Client {
	return &http.Client{
		Timeout: externalProviderTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) == 0 {
				return nil
			}
			// Never forward provider credentials across hosts.
			if !strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname()) {
				req.Header.Del("Authorization")
				req.Header.Del("X-Emby-Token")
			}
			if len(via) >= 5 {
				return errors.New("too many provider redirects")
			}
			return nil
		},
	}
}

func maCall(ctx context.Context, baseURL, token, command string, args map[string]any, out any) error {
	if strings.TrimSpace(baseURL) == "" {
		return errors.New("Music Assistant server URL is not configured")
	}
	payload, err := json.Marshal(map[string]any{
		"message_id": "mupibox-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		"command":    command,
		"args":       args,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/api", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	resp, err := providerHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errors.New("Music Assistant authentication failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &maStatusError{status: resp.StatusCode, detail: strings.TrimSpace(string(body))}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read Music Assistant response: %w", err)
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		if out != nil {
			return errors.New("decode Music Assistant response: empty response")
		}
		return nil
	}

	// Music Assistant's current HTTP /api endpoint returns the command result
	// directly (for example players/all is a top-level JSON array and
	// music/search a top-level object). Older MA releases returned the
	// websocket-style envelope {message_id,result,error_code,...}. Accept both
	// shapes so existing installations keep working across MA upgrades.
	result := json.RawMessage(body)
	if body[0] == '{' {
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(body, &probe); err != nil {
			return fmt.Errorf("decode Music Assistant response: %w", err)
		}
		_, hasMessageID := probe["message_id"]
		_, hasResult := probe["result"]
		_, hasErrorCode := probe["error_code"]
		if hasMessageID && (hasResult || hasErrorCode) {
			var rpc maRPCResponse
			if err := json.Unmarshal(body, &rpc); err != nil {
				return fmt.Errorf("decode Music Assistant response: %w", err)
			}
			if rpc.ErrorCode != 0 {
				return &maCommandError{code: rpc.ErrorCode, detail: rpc.Details}
			}
			result = rpc.Result
		}
	}
	if out != nil && len(result) > 0 && string(result) != "null" {
		if err := json.Unmarshal(result, out); err != nil {
			return fmt.Errorf("decode Music Assistant result: %w", err)
		}
	}
	return nil
}

// jellyfinAuthorize signs a request in. Jellyfin 12 only reads the
// Authorization header, older servers know both.
func jellyfinAuthorize(req *http.Request, token string) {
	if token == "" {
		return
	}
	req.Header.Set("X-Emby-Token", token)
	req.Header.Set("Authorization", `MediaBrowser Client="MuPiBox", Device="MuPiBox", DeviceId="mupibox", Version="0.1", Token="`+strings.ReplaceAll(token, `"`, "")+`"`)
}

func jellyfinRequest(ctx context.Context, baseURL, token, method, requestPath string, out any) error {
	return jellyfinRequestBody(ctx, baseURL, token, method, requestPath, nil, out)
}

func jellyfinRequestBody(ctx context.Context, baseURL, token, method, requestPath string, content io.Reader, out any) error {
	if strings.TrimSpace(baseURL) == "" {
		return errors.New("Jellyfin server URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(baseURL, "/")+requestPath, content)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if content != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	jellyfinAuthorize(req, token)
	resp, err := providerHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errors.New("Jellyfin authentication failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("Jellyfin returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
			return fmt.Errorf("decode Jellyfin response: %w", err)
		}
	}
	return nil
}

func maImageURL(item maMediaItem) string {
	for _, img := range item.Metadata.Images {
		if strings.TrimSpace(img.ProxyID) != "" {
			return "/api/external/music-assistant/image/" + url.PathEscape(img.ProxyID)
		}
		if img.RemotelyAccessible {
			if parsed, err := url.Parse(img.Path); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
				return img.Path
			}
		}
	}
	return ""
}

func maCreator(item maMediaItem) string {
	names := []string{}
	for _, artist := range item.Artists {
		if name := strings.TrimSpace(artist.Name); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func maSubtitle(item maMediaItem) string {
	parts := make([]string, 0, 2)
	if len(item.Artists) > 0 {
		names := make([]string, 0, len(item.Artists))
		for _, artist := range item.Artists {
			if strings.TrimSpace(artist.Name) != "" {
				names = append(names, strings.TrimSpace(artist.Name))
			}
		}
		if len(names) > 0 {
			parts = append(parts, strings.Join(names, ", "))
		}
	}
	if len(parts) == 0 && len(item.Authors) > 0 {
		parts = append(parts, strings.Join(item.Authors, ", "))
	}
	if item.Album != nil && strings.TrimSpace(item.Album.Name) != "" && item.MediaType == "track" {
		parts = append(parts, strings.TrimSpace(item.Album.Name))
	}
	return strings.Join(parts, " · ")
}

func normalizeMAItem(item maMediaItem, fallbackType string) externalSearchItem {
	mediaType := strings.TrimSpace(item.MediaType)
	if mediaType == "" {
		mediaType = fallbackType
	}
	providerID := strings.TrimSpace(item.ItemID)
	providerURI := strings.TrimSpace(item.URI)
	if providerID == "" {
		providerID = providerURI
	}
	return externalSearchItem{
		Provider: "music-assistant", MediaType: mediaType,
		ProviderID: providerID, ProviderURI: providerURI,
		Name: strings.TrimSpace(item.Name), Subtitle: maSubtitle(item),
		Cover: maImageURL(item), Source: strings.TrimSpace(item.Provider), Creator: maCreator(item),
	}
}

func (a *API) musicAssistantSearch(ctx context.Context, query string) ([]externalSearchItem, error) {
	return a.musicAssistantSearchFiltered(ctx, query, "")
}

// musicAssistantSearchFiltered narrows a search to a Music Assistant provider
// such as TIDAL. It still returns the ordinary music-assistant media type so
// queue controls, parental restrictions and resume follow the existing route.
func (a *API) musicAssistantSearchFiltered(ctx context.Context, query, source string) ([]externalSearchItem, error) {
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"search_query": query,
		"media_types":  []string{"artist", "album", "track", "playlist", "radio", "audiobook", "podcast"},
		"limit":        12,
	}
	if source == "tidal" {
		// Music Assistant accepts provider domains (not account credentials).
		args["providers"] = []string{"tidal"}
	}
	var result map[string]json.RawMessage
	err = maCall(ctx, cfg.ServerURL, token, "music/search", args, &result)
	if err != nil {
		return nil, err
	}
	order := []string{"artists", "albums", "tracks", "playlists", "radio", "radios", "audiobooks", "podcasts"}
	typeFor := map[string]string{"artists": "artist", "albums": "album", "tracks": "track", "playlists": "playlist", "radio": "radio", "radios": "radio", "audiobooks": "audiobook", "podcasts": "podcast"}
	items := []externalSearchItem{}
	for _, key := range order {
		raw := result[key]
		if len(raw) == 0 {
			continue
		}
		var rows []maMediaItem
		if err := json.Unmarshal(raw, &rows); err != nil {
			continue
		}
		for _, item := range rows {
			normalized := normalizeMAItem(item, typeFor[key])
			if normalized.Name != "" && normalized.ProviderURI != "" {
				if source != "tidal" || tidalMAItem(normalized) {
					items = append(items, normalized)
				}
			}
		}
	}
	return items, nil
}

// The TIDAL source picker must not quietly mix in Spotify, Jellyfin or
// the Music Assistant library. Provider is a MA instance ID or domain;
// URI may be tidal://... when MA resolves it via the library.
func tidalMAItem(item externalSearchItem) bool {
	src := strings.ToLower(strings.TrimSpace(item.Source))
	if src == "tidal" || strings.HasPrefix(src, "tidal--") {
		return true
	}
	uri := strings.ToLower(strings.TrimSpace(item.ProviderURI))
	return strings.HasPrefix(uri, "tidal://")
}

func (a *API) musicAssistantChildren(ctx context.Context, mediaType, providerID, providerURI, providerSource, sortMode string) (spotifyChildrenResponse, error) {
	if mediaType == maLibraryType {
		return a.maLibraryChildren(ctx, providerID, sortMode)
	}
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return spotifyChildrenResponse{}, err
	}
	resp := spotifyChildrenResponse{ParentType: mediaType, ParentID: providerID, Items: []spotifyChild{}, Complete: true}
	source := strings.TrimSpace(providerSource)
	if source == "" {
		source = "library"
		if parsed, err := url.Parse(providerURI); err == nil && parsed.Scheme != "" {
			source = parsed.Scheme
		}
	}
	var command string
	args := map[string]any{"item_id": providerID, "provider_instance_id_or_domain": source}
	switch mediaType {
	case "artist":
		command = "music/artists/artist_albums"
	case "album":
		command = "music/albums/album_tracks"
	case "playlist":
		command = "music/playlists/playlist_tracks"
	default:
		return resp, fmt.Errorf("Music Assistant %q is not browsable", mediaType)
	}
	var rows []maMediaItem
	if err := maCall(ctx, cfg.ServerURL, token, command, args, &rows); err != nil {
		current, err := a.currentMAReference(ctx, source+"://"+mediaType+"/"+providerID, err)
		if err != nil {
			return resp, err
		}
		args["provider_instance_id_or_domain"], _, _ = strings.Cut(current, "://")
		if err := maCall(ctx, cfg.ServerURL, token, command, args, &rows); err != nil {
			return resp, err
		}
	}
	for _, item := range rows {
		child, ok := maChild(item, "")
		if !ok {
			continue
		}
		child.Capabilities = musicAssistantAlbumCapabilities(cfg, child.ProviderType, child.ProviderURI)
		resp.Items = append(resp.Items, child)
	}
	// Album lists have no user-defined playback sequence. Tracks and playlists
	// do: never reorder those, even when the parent requests numeric sorting.
	if mediaType == "artist" {
		sortMusicAssistantAlbums(resp.Items, sortMode)
	}
	resp.Total = len(resp.Items)
	return resp, nil
}

// The default for an artist's remote albums is numeric (including mixed
// titles such as "Folge 1" and "002/..."). Manual row ordering still applies
// to the explicitly selected sources, not to the provider's nested albums.
func sortMusicAssistantAlbums(items []spotifyChild, mode string) {
	if mode == "" || mode == "manual" {
		mode = "numeric_asc"
	}
	switch mode {
	case "alpha_asc", "alpha_desc", "natural_asc", "natural_desc", "numeric_asc", "numeric_desc":
	default:
		// MA does not supply reliable added dates for these nested albums.
		return
	}
	desc := strings.HasSuffix(mode, "_desc")
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].Name, items[j].Name
		if strings.HasPrefix(mode, "numeric_") {
			an, aok := firstNumberInTitle(a)
			bn, bok := firstNumberInTitle(b)
			if aok != bok {
				return aok // Unnumbered albums follow numbered ones in either direction.
			}
			if aok {
				if cmp := compareNumberRuns(an, bn); cmp != 0 {
					if desc {
						return cmp > 0
					}
					return cmp < 0
				}
			}
		}
		cmp := compareNaturalTitle(a, b)
		if strings.HasPrefix(mode, "alpha_") {
			cmp = strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		if desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

func (a *API) musicAssistantPlayers(ctx context.Context) ([]map[string]any, error) {
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return nil, err
	}
	var localClientID string
	if a.Store != nil {
		if settings, ok, loadErr := a.Store.LoadBoxSettings(); loadErr == nil && ok && settings.Services.Sendspin.Enabled {
			localClientID = legacySendspinClientID(settings)
		}
	}
	var players []map[string]any
	if err := maCall(ctx, cfg.ServerURL, token, "players/all", nil, &players); err != nil {
		return nil, err
	}
	localIndex := selectLocalSendspinPlayer(players, localClientID)
	var cppStatus cppLabStatus
	cpp := a.cppLabSelected()
	if cpp {
		localIndex = -1
		if status, err := readCppLabStatus(ctx); err == nil {
			localIndex = selectPairedCppPlayer(players, status)
			cppStatus = status
		}
	}
	out := make([]map[string]any, 0, len(players))
	for i, player := range players {
		id, _ := player["player_id"].(string)
		name, _ := player["name"].(string)
		if name == "" {
			name, _ = player["display_name"].(string)
		}
		if id == "" {
			continue
		}
		item := map[string]any{"id": id, "name": name, "available": player["available"], "provider": player["provider"], "device_info": player["device_info"], "volume_level": player["volume_level"], "state": firstText(maText(player["playback_state"]), maText(player["state"])), "active_source": player["active_source"], "current_media": player["current_media"], "media_title": player["media_title"], "media_artist": player["media_artist"], "media_image_url": player["media_image_url"], "elapsed_time": player["elapsed_time"], "elapsed_time_last_updated": player["elapsed_time_last_updated"], "media_album_name": player["media_album_name"], "media_duration": player["media_duration"]}
		if i == localIndex {
			item["local"] = true
			if cpp {
				item["volume_level"] = float64(cppEffectiveVolume(cppStatus))
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (a *API) musicAssistantPlay(ctx context.Context, providerURI string) error {
	return a.musicAssistantPlayFrom(ctx, providerURI, "")
}

// musicAssistantPlayFrom plays a full context (album) from the selected
// track. Without startURI it preserves the existing single-media behavior.
func (a *API) musicAssistantPlayFrom(ctx context.Context, providerURI, startURI string) error {
	return a.musicAssistantPlayWithUIResult(ctx, providerURI, startURI, nil)
}

func (a *API) musicAssistantPlayWithUIResult(ctx context.Context, providerURI, startURI string, openNowPlaying *bool) (err error) {
	keys := a.mediaTileKeys("music-assistant", "", providerURI)
	addTileKey(keys, "ma-track", startURI)
	if err := a.checkTileKeys(keys, time.Now()); err != nil {
		return err
	}
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return err
	}
	playerID := strings.TrimSpace(cfg.PlayerID)
	if playerID == "" {
		return errors.New("Music Assistant player is not selected")
	}
	if playerID == musicAssistantLocalPlayerID {
		playerID, err = a.resolveLocalMusicAssistantPlayerID(ctx)
		if err != nil {
			return err
		}
	}
	// Only this box's Sendspin output follows the box volume. A separately
	// selected Music Assistant speaker must never be adjusted by MuPiBox.
	localTarget := cfg.PlayerID == musicAssistantLocalPlayerID
	if !localTarget {
		if localID, _, lookupErr := a.localMusicAssistantVolume(ctx); lookupErr == nil {
			localTarget = localID == playerID
		}
	}
	// Replacing media on the same local MA queue is not a handoff to
	// another engine. Pausing that queue first adds a potentially blocking
	// probe/pause cycle, including when a Sendspin state report is stale.
	// Retain the existing cross-output handoff for a remote MA target.
	if localTarget {
		if err := a.pauseSpotifyForOtherPlayback(); err != nil {
			return err
		}
	} else if err := a.pauseSpotifyIfPlaying("folder"); err != nil {
		return err
	}
	if a.Player != nil && a.Player.Status().State == "playing" {
		if err := a.Player.Execute(core.Command{Action: "pause"}); err != nil {
			return fmt.Errorf("pause local player before Music Assistant: %w", err)
		}
	}
	desired := 0
	if localTarget {
		// Volume commands belong to this player from here on, although the
		// session is reported as active only after a later probe.
		finish := a.beginMusicAssistantStart()
		defer func() { finish(err == nil) }()
		// Apply before play_media so a retained loud MA volume cannot be
		// heard at the beginning of a new track.
		if desired, err = a.applyMusicAssistantStartVolume(ctx, playerID); err != nil {
			return err
		}
	}
	args := map[string]any{"queue_id": playerID, "media": providerURI}
	if startURI = strings.TrimSpace(startURI); startURI != "" {
		args["start_item"] = startURI
	}
	if store.MusicAssistantAlbumURI(providerURI) && cfg.DirectAlbumTap(providerURI) {
		if err := maCall(ctx, cfg.ServerURL, token, "player_queues/shuffle", map[string]any{"queue_id": playerID, "shuffle_enabled": false}, nil); err != nil {
			return err
		}
		if err := maCall(ctx, cfg.ServerURL, token, "player_queues/repeat", map[string]any{"queue_id": playerID, "repeat_mode": "off"}, nil); err != nil {
			return err
		}
		args["option"] = "replace"
		args["radio_mode"] = false
	} else if localTarget && startURI == "" && store.MusicAssistantTrackURI(providerURI) {
		// Without an option MA inserts a single title into a queue that is
		// playing, and "next" then goes on with the album before it.
		args["option"] = "replace"
	}
	if localTarget {
		// Disable recommendations on the box's queue before it can fill.
		if err := disableMAAutoplay(ctx, cfg.ServerURL, token, playerID); err != nil {
			return err
		}
	}
	a.cancelMAAlbumStop()
	if err := maCall(ctx, cfg.ServerURL, token, "player_queues/play_media", args, nil); err != nil {
		current, err := a.currentMAReference(ctx, providerURI, err)
		if err != nil {
			return err
		}
		args["media"] = current
		if instance, title, ok := strings.Cut(startURI, "://"); ok && strings.HasPrefix(providerURI, instance+"://") {
			replacement, _, _ := strings.Cut(current, "://")
			startURI = replacement + "://" + title
			args["start_item"] = startURI
		}
		// The current address may carry a time limit of its own.
		keys := a.mediaTileKeys("music-assistant", "", current)
		addTileKey(keys, "ma-track", startURI)
		if err := a.checkTileKeys(keys, time.Now()); err != nil {
			return err
		}
		if err := maCall(ctx, cfg.ServerURL, token, "player_queues/play_media", args, nil); err != nil {
			_, err = a.currentMAReference(ctx, current, err)
			return err
		}
	}
	a.releaseSendspinLocalHandoff(localTarget)
	if localTarget {
		a.reconcileMusicAssistantStartVolume(ctx, playerID, desired)
	}
	if openNowPlaying != nil {
		*openNowPlaying = localTarget && !cfg.KeepBrowseAfterPlay
	}
	return nil
}

func (a *API) musicAssistantPause(ctx context.Context) error {
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return err
	}
	playerID := strings.TrimSpace(cfg.PlayerID)
	if playerID == "" {
		return errors.New("Music Assistant player is not selected")
	}
	if playerID == musicAssistantLocalPlayerID {
		playerID, err = a.resolveLocalMusicAssistantPlayerID(ctx)
		if err != nil {
			return err
		}
	}
	if err := maCall(ctx, cfg.ServerURL, token, "player_queues/pause", map[string]any{"queue_id": playerID}, nil); err != nil {
		return err
	}
	return nil
}

func (a *API) jellyfinUsers(ctx context.Context) ([]jellyfinUser, store.RemoteMediaProviderSettings, string, string, error) {
	cfg, token, err := a.externalProviderConfig("jellyfin")
	if err != nil {
		return nil, cfg, token, "", err
	}
	if token == "" {
		return nil, cfg, token, "", errors.New("Jellyfin access token is not configured")
	}

	// A user-bound access token resolves directly through /Users/Me. Server
	// API keys are not bound to a user and Jellyfin 12 returns HTTP 400 for
	// that endpoint; those keys can enumerate /Users instead. Supporting both
	// matches the Admin UI's documented "Access Token / API Key" contract.
	var me jellyfinUser
	if err := jellyfinRequest(ctx, cfg.ServerURL, token, http.MethodGet, "/Users/Me", &me); err == nil && me.ID != "" {
		return []jellyfinUser{me}, cfg, token, "user-token", nil
	}

	var users []jellyfinUser
	if err := jellyfinRequest(ctx, cfg.ServerURL, token, http.MethodGet, "/Users", &users); err != nil {
		return nil, cfg, token, "", err
	}
	filtered := users[:0]
	for _, user := range users {
		if strings.TrimSpace(user.ID) != "" {
			filtered = append(filtered, user)
		}
	}
	if len(filtered) == 0 {
		return nil, cfg, token, "api-key", errors.New("Jellyfin returned no users")
	}
	return filtered, cfg, token, "api-key", nil
}

func (a *API) jellyfinMe(ctx context.Context) (jellyfinUser, store.RemoteMediaProviderSettings, string, error) {
	users, cfg, token, authMode, err := a.jellyfinUsers(ctx)
	if err != nil {
		return jellyfinUser{}, cfg, token, err
	}
	if authMode == "user-token" {
		return users[0], cfg, token, nil
	}
	if cfg.UserID != "" {
		for _, user := range users {
			if user.ID == cfg.UserID {
				return user, cfg, token, nil
			}
		}
		return jellyfinUser{}, cfg, token, errors.New("configured Jellyfin user no longer exists")
	}
	if len(users) == 1 {
		return users[0], cfg, token, nil
	}
	return jellyfinUser{}, cfg, token, errors.New("Jellyfin API key can access multiple users; select a Jellyfin user")
}

func jellyfinType(item jellyfinItem) string {
	switch item.Type {
	case "MusicArtist":
		return "artist"
	case "MusicAlbum":
		return "album"
	case "Playlist":
		return "playlist"
	case "Audio":
		return "track"
	default:
		if strings.EqualFold(item.MediaType, "Audio") {
			return "track"
		}
		return strings.ToLower(item.Type)
	}
}

func jellyfinSubtitle(item jellyfinItem) string {
	parts := []string{}
	if strings.TrimSpace(item.AlbumArtist) != "" {
		parts = append(parts, strings.TrimSpace(item.AlbumArtist))
	} else if len(item.Artists) > 0 {
		parts = append(parts, strings.Join(item.Artists, ", "))
	}
	if item.ProductionYear > 0 && jellyfinType(item) == "album" {
		parts = append(parts, strconv.Itoa(item.ProductionYear))
	}
	return strings.Join(parts, " · ")
}

func jellyfinCoverPath(item jellyfinItem) string {
	if item.ID == "" || item.PrimaryImageTag == "" {
		return ""
	}
	return "/api/external/jellyfin/image/" + url.PathEscape(item.ID) + "?tag=" + url.QueryEscape(item.PrimaryImageTag)
}

func jellyfinCreator(item jellyfinItem) string {
	if artist := strings.TrimSpace(item.AlbumArtist); artist != "" {
		return artist
	}
	return strings.Join(item.Artists, ", ")
}

func normalizeJellyfinItem(item jellyfinItem) externalSearchItem {
	mediaType := jellyfinType(item)
	return externalSearchItem{
		Provider: "jellyfin", MediaType: mediaType, ProviderID: item.ID,
		ProviderURI: "jellyfin://" + mediaType + "/" + item.ID,
		Name:        strings.TrimSpace(item.Name), Subtitle: jellyfinSubtitle(item),
		Cover: jellyfinCoverPath(item), Source: "Jellyfin", Creator: jellyfinCreator(item),
	}
}

func (a *API) jellyfinLibraries(ctx context.Context) ([]map[string]string, error) {
	user, cfg, token, err := a.jellyfinMe(ctx)
	if err != nil {
		return nil, err
	}
	var result jellyfinItemsResponse
	if err := jellyfinRequest(ctx, cfg.ServerURL, token, http.MethodGet, "/Users/"+url.PathEscape(user.ID)+"/Views", &result); err != nil {
		return nil, err
	}
	out := []map[string]string{}
	for _, item := range result.Items {
		if item.ID == "" || item.Name == "" {
			continue
		}
		if item.CollectionType != "" && !strings.EqualFold(item.CollectionType, "music") {
			continue
		}
		out = append(out, map[string]string{"id": item.ID, "name": item.Name})
	}
	return out, nil
}

func (a *API) jellyfinSearch(ctx context.Context, query string) ([]externalSearchItem, error) {
	user, cfg, token, err := a.jellyfinMe(ctx)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	params.Set("UserId", user.ID)
	params.Set("Recursive", "true")
	params.Set("SearchTerm", query)
	params.Set("IncludeItemTypes", "MusicArtist,MusicAlbum,Audio,Playlist")
	params.Set("Fields", "PrimaryImageAspectRatio,ProductionYear,Artists,AlbumArtist,Album")
	params.Set("EnableImages", "true")
	params.Set("ImageTypeLimit", "1")
	params.Set("Limit", "32")
	if cfg.LibraryID != "" {
		params.Set("ParentId", cfg.LibraryID)
	}
	var result jellyfinItemsResponse
	if err := jellyfinRequest(ctx, cfg.ServerURL, token, http.MethodGet, "/Items?"+params.Encode(), &result); err != nil {
		return nil, err
	}
	items := make([]externalSearchItem, 0, len(result.Items))
	for _, row := range result.Items {
		item := normalizeJellyfinItem(row)
		if item.Name != "" && item.ProviderID != "" {
			items = append(items, item)
		}
	}
	return items, nil
}

func (a *API) jellyfinChildren(ctx context.Context, mediaType, providerID string) (spotifyChildrenResponse, error) {
	user, cfg, token, err := a.jellyfinMe(ctx)
	if err != nil {
		return spotifyChildrenResponse{}, err
	}
	resp := spotifyChildrenResponse{ParentType: mediaType, ParentID: providerID, Items: []spotifyChild{}, Complete: true}
	params := url.Values{}
	params.Set("UserId", user.ID)
	params.Set("Recursive", "true")
	params.Set("Fields", "PrimaryImageAspectRatio,ProductionYear,Artists,AlbumArtist,Album")
	params.Set("EnableImages", "true")
	params.Set("ImageTypeLimit", "1")
	params.Set("Limit", "500")
	requestPath := "/Items"
	switch mediaType {
	case "artist":
		params.Set("IncludeItemTypes", "MusicAlbum")
		params.Set("AlbumArtistIds", providerID)
		params.Set("SortBy", "ProductionYear,SortName")
	case "album":
		params.Set("ParentId", providerID)
		params.Set("IncludeItemTypes", "Audio")
		params.Set("SortBy", "ParentIndexNumber,IndexNumber,SortName")
	case "playlist":
		requestPath = "/Playlists/" + url.PathEscape(providerID) + "/Items"
		params.Set("IncludeItemTypes", "Audio")
	default:
		return resp, fmt.Errorf("Jellyfin %q is not browsable", mediaType)
	}
	var result jellyfinItemsResponse
	if err := jellyfinRequest(ctx, cfg.ServerURL, token, http.MethodGet, requestPath+"?"+params.Encode(), &result); err != nil {
		return resp, err
	}
	for _, row := range result.Items {
		normalized := normalizeJellyfinItem(row)
		if normalized.Name == "" || normalized.ProviderID == "" {
			continue
		}
		resp.Items = append(resp.Items, spotifyChild{
			ProviderType: normalized.MediaType, ProviderID: normalized.ProviderID, ProviderURI: normalized.ProviderURI,
			Name: normalized.Name, Subtitle: normalized.Subtitle, Cover: normalized.Cover,
			DurationMS:       row.RunTimeTicks / 10000,
			heardMS:          row.UserData.PlaybackPositionTicks / 10000,
			heardAll:         row.UserData.Played && row.UserData.PlaybackPositionTicks == 0,
			heardAt:          jellyfinDate(row.UserData.LastPlayedDate),
			Capabilities:     externalCapabilities("jellyfin", normalized.MediaType),
			ExternalProvider: "jellyfin", ExternalSource: normalized.Source,
			SpeechSourceType: "jellyfin-" + normalized.MediaType, SpeechSourceRef: normalized.ProviderID,
		})
	}
	resp.Total = len(resp.Items)
	return resp, nil
}

func externalCapabilities(provider, mediaType string) MediaCapabilities {
	switch provider {
	case "music-assistant":
		switch mediaType {
		case "artist", maLibraryType:
			return MediaCapabilities{CanBrowse: true, HasArtwork: true, CanTTS: true}
		case "album", "playlist":
			return MediaCapabilities{CanBrowse: true, CanPlay: true, HasArtwork: true, CanTTS: true}
		default:
			return MediaCapabilities{CanPlay: true, HasArtwork: true, CanTTS: true}
		}
	case "jellyfin":
		switch mediaType {
		case "artist", "album", "playlist":
			return MediaCapabilities{CanBrowse: true, HasArtwork: true, CanTTS: true}
		case "track":
			return MediaCapabilities{CanPlay: true, HasArtwork: true, CanTTS: true}
		}
	}
	return MediaCapabilities{}
}

func (a *API) registerExternalSpeech(ctx context.Context) {
	if a.Store == nil || a.CurrentTTSManager() == nil {
		return
	}
	items, err := a.Store.ListAllExternalContentItems()
	if err != nil {
		return
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		_ = a.CurrentTTSManager().EnsureText(ctx, item.Provider+"-"+item.MediaType, item.ProviderURI, item.Name, tts.PriorityLow)
	}
}

func (a *API) externalContentItemsForRow(row HomeRowConfig) []HomeItem {
	if a.Store == nil {
		return []HomeItem{}
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok || !externalProviderSettings(settings, row.Provider).Enabled {
		return []HomeItem{}
	}
	items, err := a.Store.ListExternalContentItems(row.ID, row.Provider)
	if err != nil {
		log.Printf("external media: list %s row %s: %v", row.Provider, row.ID, err)
		return []HomeItem{}
	}
	out := make([]HomeItem, 0, len(items))
	for _, item := range items {
		cover := item.ArtworkCachePath
		if cover == "" {
			cover = item.ArtworkURL
		}
		cap := externalCapabilities(item.Provider, item.MediaType)
		if item.Provider == "music-assistant" {
			cap = musicAssistantAlbumCapabilities(settings.Providers.MusicAssistant, item.MediaType, item.ProviderURI)
		}
		home := HomeItem{
			ID: item.ID, Kind: item.Provider + "-" + item.MediaType, Title: item.Name, Subtitle: item.Subtitle,
			Cover: cover, Provider: item.Provider, Capabilities: cap, CreatedAt: item.CreatedAt,
			SpeechSourceType: item.Provider + "-" + item.MediaType, SpeechSourceRef: item.ProviderURI,
		}
		if cap.CanBrowse {
			home.ExternalBrowse = &ExternalBrowseTarget{
				Provider: item.Provider, MediaType: item.MediaType, ProviderID: item.ProviderID, ProviderURI: item.ProviderURI, Source: item.Source,
			}
			if item.Provider == "music-assistant" && (item.MediaType == "artist" || item.MediaType == maLibraryType) {
				normalizeHomeItemTargets(&home)
				home.BrowseTarget.SortMode = row.SortMode
			}
		} else if cap.CanPlay {
			home.ExternalPlay = &ExternalPlayTarget{
				Provider: item.Provider, MediaType: item.MediaType, ProviderID: item.ProviderID, ProviderURI: item.ProviderURI, Source: item.Source,
			}
		}
		out = append(out, home)
	}
	return out
}

func (a *API) cacheExternalArtwork(ctx context.Context, item store.ExternalContentItem, coverURL string) string {
	if a.ArtworkCache == nil || strings.TrimSpace(coverURL) == "" {
		return ""
	}
	// MuPiBox-owned proxy URLs need provider credentials and therefore are
	// intentionally kept as local URLs rather than fetched through the
	// external-only artwork downloader. Public https covers may be cached.
	if strings.HasPrefix(coverURL, "/api/external/") {
		return ""
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(coverURL); err != nil {
			return ""
		}
	}
	diskPath, err := a.ArtworkCache.Fetch(ctx, item.Provider+":"+item.ProviderURI, coverURL)
	if err != nil {
		return ""
	}
	served := "/api/artwork/" + path.Base(diskPath)
	_ = a.Store.UpdateExternalContentArtwork(item.ID, coverURL, served)
	return served
}

func (a *API) externalProviderStatus(ctx context.Context, provider string) (map[string]any, error) {
	cfg, token, err := a.externalProviderConfig(provider)
	if err != nil {
		return nil, err
	}
	status := map[string]any{
		"provider": provider, "enabled": cfg.Enabled, "server_url": cfg.ServerURL,
		"token_configured": token != "",
	}
	// Merely opening the provider admin page must not contact a provider
	// that the user has not enabled yet, even if stale connection details
	// happen to exist from an older configuration.
	if !cfg.Enabled {
		status["connected"] = false
		return status, nil
	}
	if cfg.ServerURL == "" {
		status["connected"] = false
		return status, nil
	}
	switch provider {
	case "music-assistant":
		var info any
		if err := maCall(ctx, cfg.ServerURL, token, "players/all", nil, &info); err != nil {
			status["connected"] = false
			status["error"] = err.Error()
			return status, nil
		}
		status["connected"] = true
		status["player_id"] = cfg.PlayerID
	case "jellyfin":
		user, _, _, err := a.jellyfinMe(ctx)
		if err != nil {
			status["connected"] = false
			status["error"] = err.Error()
			return status, nil
		}
		status["connected"] = true
		status["user"] = user.Name
		status["user_id"] = user.ID
		status["library_id"] = cfg.LibraryID
	}
	return status, nil
}

func (a *API) proxyExternalImage(w http.ResponseWriter, r *http.Request, provider, id string) {
	cfg, token, err := a.externalProviderConfig(provider)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, err)
		return
	}
	var upstream string
	switch provider {
	case "music-assistant":
		upstream = strings.TrimRight(cfg.ServerURL, "/") + "/imageproxy/" + url.PathEscape(id) + "?size=512"
	case "jellyfin":
		params := url.Values{}
		if tag := strings.TrimSpace(r.URL.Query().Get("tag")); tag != "" {
			params.Set("tag", tag)
		}
		params.Set("maxWidth", "400")
		params.Set("quality", "90")
		upstream = strings.TrimRight(cfg.ServerURL, "/") + "/Items/" + url.PathEscape(id) + "/Images/Primary?" + params.Encode()
	default:
		problem(w, http.StatusNotFound, errors.New("unsupported image provider"))
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream, nil)
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	if token != "" {
		if provider == "music-assistant" {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			jellyfinAuthorize(req, token)
		}
	}
	resp, err := providerHTTPClient().Do(req)
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		problem(w, http.StatusBadGateway, fmt.Errorf("%s image returned HTTP %d", provider, resp.StatusCode))
		return
	}
	if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(ct, "image/") {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "image/jpeg")
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 8<<20))
}

// jellyfinStreamURL is the address the local player streams from. It carries a
// key made at every start: the box's web port forwards to the core, so a
// request from the network looks like one from the box itself.
func (a *API) jellyfinStreamURL(itemID string) string {
	return "http://127.0.0.1:8090/api/external/jellyfin/stream/" + a.localStreamKey() + "/" + url.PathEscape(itemID)
}

func (a *API) localStreamKey() string {
	a.streamKeyOnce.Do(func() {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err == nil {
			a.streamKey = hex.EncodeToString(raw)
		}
	})
	return a.streamKey
}

// jellyfinStreamClient waits for the answer, but not for the end of it: the
// player reads a title for as long as it plays. (A limit for the whole
// answer cut every title after twelve seconds and made mpv connect again,
// which an MP3 made on the way cannot do.) The request ends with the player's.
var jellyfinStreamClient = &http.Client{
	Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 20 * time.Second,
		MaxIdleConns: 4, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
	CheckRedirect: providerHTTPClient().CheckRedirect,
}

// jellyfinAudioURL is the original file, or for a weak Wi-Fi an MP3 with 192
// kbit/s that Jellyfin makes while it plays, from startMS on.
func jellyfinAudioURL(cfg store.RemoteMediaProviderSettings, userID, itemID string, startMS int64) string {
	address := strings.TrimRight(cfg.ServerURL, "/") + "/Audio/" + url.PathEscape(itemID)
	if !cfg.SmallStream {
		return address + "/stream?static=true"
	}
	params := url.Values{}
	params.Set("userId", userID)
	params.Set("deviceId", "mupibox")
	params.Set("container", "mp3")
	params.Set("transcodingContainer", "mp3")
	params.Set("transcodingProtocol", "http")
	params.Set("audioCodec", "mp3")
	params.Set("maxStreamingBitrate", "192000")
	params.Set("audioBitRate", "192000")
	params.Set("enableRedirection", "false")
	if startMS > 0 {
		params.Set("startTimeTicks", strconv.FormatInt(startMS*10_000, 10))
	}
	return address + "/universal?" + params.Encode()
}

func (a *API) proxyJellyfinAudio(w http.ResponseWriter, r *http.Request, itemID string) {
	user, cfg, token, err := a.jellyfinMe(r.Context())
	if err != nil {
		problem(w, http.StatusServiceUnavailable, err)
		return
	}
	startMS, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
	upstream := jellyfinAudioURL(cfg, user.ID, itemID, startMS)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream, nil)
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	jellyfinAuthorize(req, token)
	if rangeHeader := r.Header.Get("Range"); rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := jellyfinStreamClient.Do(req)
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("Jellyfin audio unavailable"))
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := resp.Header.Get(h); value != "" {
			w.Header().Set(h, value)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (a *API) registerExternalMediaRoutes(mux *http.ServeMux) {
	a.registerMALibraryRoutes(mux)
	mux.HandleFunc("GET /api/admin/external/{provider}/status", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		status, err := a.externalProviderStatus(ctx, provider)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("PUT /api/admin/external/{provider}/token", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) || a.Store == nil {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		var body struct {
			Token string `json:"token"`
		}
		if err := decode(w, r, &body); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(body.Token) == "" {
			problem(w, http.StatusBadRequest, errors.New("token is required"))
			return
		}
		if err := a.Store.SaveExternalProviderToken(provider, body.Token); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true, "token_configured": true})
	})

	mux.HandleFunc("DELETE /api/admin/external/{provider}/token", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) || a.Store == nil {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		if err := a.Store.SaveExternalProviderToken(provider, ""); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true, "token_configured": false})
	})

	mux.HandleFunc("POST /api/admin/external/{provider}/test", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		status, err := a.externalProviderStatus(ctx, provider)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("GET /api/admin/external/music-assistant/players", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		players, err := a.musicAssistantPlayers(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": players})
	})

	mux.HandleFunc("GET /api/admin/external/jellyfin/users", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		users, cfg, _, authMode, err := a.jellyfinUsers(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		items := make([]map[string]string, 0, len(users))
		for _, user := range users {
			items = append(items, map[string]string{"id": user.ID, "name": user.Name})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items, "auth_mode": authMode, "selected_id": cfg.UserID})
	})

	mux.HandleFunc("GET /api/admin/external/jellyfin/libraries", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		items, err := a.jellyfinLibraries(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})

	// This is a provider-scoped Music Assistant catalogue, NOT an unofficial
	// native TIDAL stream endpoint. Credentials remain only in Music Assistant.
	mux.HandleFunc("GET /api/admin/tidal/music-assistant/search", func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		if n := len([]rune(query)); n < 2 || n > 150 {
			problem(w, http.StatusBadRequest, errors.New("TIDAL search needs 2..150 characters"))
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok || !settings.Providers.MusicAssistant.Enabled {
			problem(w, http.StatusServiceUnavailable, errors.New("Music Assistant is not enabled"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		items, err := a.musicAssistantSearchFiltered(ctx, query, "tidal")
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})

	mux.HandleFunc("GET /api/admin/external/{provider}/search", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("provider")
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		if !externalProviderValid(provider) {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		if len([]rune(query)) < 2 {
			problem(w, http.StatusBadRequest, errors.New("search requires at least 2 characters"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		var items []externalSearchItem
		var err error
		if provider == "music-assistant" {
			items, err = a.musicAssistantSearch(ctx, query)
		} else {
			items, err = a.jellyfinSearch(ctx, query)
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})

	mux.HandleFunc("GET /api/admin/external/{provider}/content", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		provider := r.PathValue("provider")
		rowID := strings.TrimSpace(r.URL.Query().Get("row_id"))
		if !externalProviderValid(provider) || rowID == "" {
			problem(w, http.StatusBadRequest, errors.New("valid provider and row_id are required"))
			return
		}
		items, err := a.Store.ListExternalContentItems(rowID, provider)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})

	mux.HandleFunc("POST /api/admin/external/{provider}/content", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		var body externalContentCreateRequest
		if err := decode(w, r, &body); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		title := store.ExternalContentItem{
			RowID: body.RowID, Provider: provider, MediaType: body.MediaType,
			ProviderID: body.ProviderID, ProviderURI: body.ProviderURI, Source: body.Source,
			Name: body.Name, Subtitle: body.Subtitle, ArtworkURL: body.Cover,
		}
		if err := checkMALibraryItem(&title); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		item, err := a.Store.InsertExternalContentItem(title)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if cached := a.cacheExternalArtwork(r.Context(), item, body.Cover); cached != "" {
			item.ArtworkCachePath = cached
		}
		a.autoEnsureTTS(r.Context(), provider+"-"+item.MediaType, item.ProviderURI, item.Name, tts.PriorityLow)
		jsonResponse(w, http.StatusOK, item)
	})

	// A person assigns another title to an existing tile, which keeps its row
	// and position. Nothing else that refers to the old title is changed.
	mux.HandleFunc("PUT /api/admin/external/{provider}/content/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var body externalContentCreateRequest
		if err := decode(w, r, &body); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		old, ok, err := a.Store.GetExternalContentItem(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !ok || old.Provider != r.PathValue("provider") {
			problem(w, http.StatusNotFound, errors.New("content item not found"))
			return
		}
		title := store.ExternalContentItem{
			Provider: old.Provider, MediaType: body.MediaType, ProviderID: body.ProviderID, ProviderURI: body.ProviderURI, Source: body.Source,
			Name: body.Name, Subtitle: body.Subtitle, ArtworkURL: body.Cover,
		}
		if err := checkMALibraryItem(&title); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		item, err := a.Store.ReassignExternalContentItem(old.ID, title)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, store.ErrExternalContentExists) {
				code = http.StatusConflict
			}
			problem(w, code, err)
			return
		}
		if old.ArtworkCachePath != "" {
			a.removeCachedRadioArtwork(old.ArtworkCachePath)
		}
		if cached := a.cacheExternalArtwork(r.Context(), item, body.Cover); cached != "" {
			item.ArtworkCachePath = cached
		}
		a.autoEnsureTTS(r.Context(), item.Provider+"-"+item.MediaType, item.ProviderURI, item.Name, tts.PriorityLow)
		jsonResponse(w, http.StatusOK, item)
	})

	mux.HandleFunc("DELETE /api/admin/external/{provider}/content/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		item, ok, err := a.Store.GetExternalContentItem(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !ok || item.Provider != provider {
			problem(w, http.StatusNotFound, errors.New("content item not found"))
			return
		}
		if item.ArtworkCachePath != "" {
			a.removeCachedRadioArtwork(item.ArtworkCachePath)
		}
		if err := a.Store.DeleteExternalContentItem(item.ID); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"deleted": item.ID})
	})

	mux.HandleFunc("GET /api/external/{provider}/content/{type}/{id}/children", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("provider")
		mediaType := r.PathValue("type")
		id := r.PathValue("id")
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		var result spotifyChildrenResponse
		var err error
		if provider == "music-assistant" {
			result, err = a.musicAssistantChildren(ctx, mediaType, id, r.URL.Query().Get("uri"), r.URL.Query().Get("source"), r.URL.Query().Get("sort_mode"))
		} else if provider == "jellyfin" {
			result, err = a.jellyfinChildren(ctx, mediaType, id)
		} else {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, result)
	})

	mux.HandleFunc("POST /api/external/{provider}/play", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		var body externalPlayRequest
		if err := decode(w, r, &body); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if provider == "music-assistant" {
			var openNowPlaying bool
			if err := a.musicAssistantPlayWithUIResult(r.Context(), body.ProviderURI, "", &openNowPlaying); err != nil {
				problem(w, http.StatusBadGateway, err)
				return
			}
			jsonResponse(w, http.StatusOK, map[string]any{"started": true, "provider": provider, "external_player": true, "open_now_playing": openNowPlaying})
			return
		}
		if a.Player == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("player unavailable"))
			return
		}
		if err := a.playJellyfinTrack(r.Context(), body.ProviderID, body.Name, body.Cover, false); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"started": true, "provider": provider, "status": a.Player.Status()})
	})

	mux.HandleFunc("GET /api/external/{provider}/image/{id}", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("provider")
		if !externalProviderValid(provider) {
			problem(w, http.StatusNotFound, errors.New("unsupported provider"))
			return
		}
		a.proxyExternalImage(w, r, provider, r.PathValue("id"))
	})

	mux.HandleFunc("GET /api/external/jellyfin/stream/{key}/{id}", func(w http.ResponseWriter, r *http.Request) {
		key := a.localStreamKey()
		if key == "" || subtle.ConstantTimeCompare([]byte(r.PathValue("key")), []byte(key)) != 1 || !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("local player only"))
			return
		}
		a.proxyJellyfinAudio(w, r, r.PathValue("id"))
	})
}
