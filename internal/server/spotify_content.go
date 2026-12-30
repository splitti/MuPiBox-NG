package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"mupibox/internal/artwork"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

// spotifyContentItemsForRow renders a "spotify" navigation row's bound
// artists/albums/playlists/shows as HomeItems -- mirrors localLibraryItems'
// shape in server.go.
//
// Tap target per ROADMAP.md "Category Navigation": artists and Shows are
// browse containers (albums / episodes respectively). Albums, playlists and
// any legacy standalone track binding are directly playable. This keeps the
// Home contract explicit instead of treating every unknown Spotify type as a
// browse container.
func (a *API) spotifyContentItemsForRow(row HomeRowConfig) []HomeItem {
	if a.Store == nil || !a.spotifyUseAllowed() {
		return []HomeItem{}
	}
	items, err := a.Store.ListSpotifyContentItems(row.ID)
	if err != nil {
		return []HomeItem{}
	}
	out := make([]HomeItem, 0, len(items))
	fresh := a.newSubscriptionItems(time.Now())
	for _, item := range items {
		if !profileSpotifyItemAllowed(row, item.ID) {
			continue
		}
		kind := "spotify-" + item.ProviderType
		home := HomeItem{
			ID: item.ID, Kind: kind, Title: item.DisplayName,
			Subtitle: providerTypeLabel(item.ProviderType), Cover: a.spotifyItemCover(item), Provider: "spotify",
			OfflineAvailable: false, CreatedAt: item.CreatedAt,
			Capabilities:     CapabilitiesForKind(kind),
			SpeechSourceType: "spotify-item", SpeechSourceRef: item.ID,
			New: fresh[item.ProviderType+":"+item.ProviderID],
		}
		switch item.ProviderType {
		case "album", "playlist", "track", "episode":
			home.SpotifyPlayURI = "spotify:" + item.ProviderType + ":" + item.ProviderID
		case "artist", "show":
			home.SpotifyBrowse = &SpotifyBrowseTarget{ProviderType: item.ProviderType, ProviderID: item.ProviderID}
		default:
			continue
		}
		out = append(out, home)
	}
	return out
}

// spotifyItemCover picks the best available cover for an already-added
// item: the locally cached copy first (see internal/artwork -- never
// re-hit Spotify's CDN on every Home render), then the remote URL Spotify
// reported at add time, then (for an item added before artwork caching
// existed) the older ad-hoc metadata-response cache, and finally "" --
// never a broken image, the client falls back to its own placeholder.
func (a *API) spotifyItemCover(item store.SpotifyContentItem) string {
	if item.ArtworkCachePath != "" {
		return item.ArtworkCachePath
	}
	if item.ArtworkURL != "" {
		return item.ArtworkURL
	}
	if raw, found, _, err := a.Store.GetSpotifyCache("meta:"+item.ProviderType, item.ProviderID); err == nil && found {
		var meta struct {
			Cover string `json:"cover"`
		}
		if json.Unmarshal([]byte(raw), &meta) == nil {
			return meta.Cover
		}
	}
	return ""
}

// cacheSpotifyArtwork best-effort downloads and caches coverURL for item
// under the stable key "spotify:<provider_type>:<provider_id>" and
// persists the resulting locally-servable path. Returns "" on any failure
// (no cache configured, empty URL, download error) -- a caller must never
// let this fail the surrounding request, see docs "Fehler beim
// Cover-Download dürfen das Medium selbst nicht unbrauchbar machen".
func (a *API) cacheSpotifyArtwork(ctx context.Context, item store.SpotifyContentItem, coverURL string) string {
	if a.ArtworkCache == nil || strings.TrimSpace(coverURL) == "" {
		return ""
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(coverURL); err != nil {
			log.Printf("artwork: refusing to fetch cover url for %s:%s: %v", item.ProviderType, item.ProviderID, err)
			return ""
		}
	}
	key := "spotify:" + item.ProviderType + ":" + item.ProviderID
	diskPath, err := a.ArtworkCache.Fetch(ctx, key, coverURL)
	if err != nil {
		log.Printf("artwork: caching %s failed, falling back to remote url: %v", key, err)
		return ""
	}
	served := "/api/artwork/" + filepath.Base(diskPath)
	if a.Store != nil {
		if err := a.Store.UpdateSpotifyContentItemArtwork(item.ID, coverURL, served); err != nil {
			log.Printf("artwork: persisting cache path for %s failed: %v", item.ID, err)
		}
	}
	return served
}

// albumCoverURL prefers an already-prefetched local cache file (see
// prefetchArtistAlbums) over Spotify's own CDN URL, mirroring
// spotifyItemCover's cached-first-then-remote pattern for explicitly-added
// content items -- but for an album that was only ever *browsed* under an
// artist, never separately added, so there is no store.SpotifyContentItem
// row to read ArtworkCachePath from. CachedPath is a cheap on-disk stat,
// never a network call, so this never delays the browse response even
// while a background prefetch for the same artist is still running.
func (a *API) albumCoverURL(albumID, remote string) string {
	if a.ArtworkCache != nil {
		if diskPath := a.ArtworkCache.CachedPath("spotify:album:" + albumID); diskPath != "" {
			return "/api/artwork/" + filepath.Base(diskPath)
		}
	}
	return remote
}

func (a *API) episodeCoverURL(episodeID, remote string) string {
	if a.ArtworkCache != nil {
		if diskPath := a.ArtworkCache.CachedPath("spotify:episode:" + episodeID); diskPath != "" {
			return "/api/artwork/" + filepath.Base(diskPath)
		}
	}
	return remote
}

func (a *API) prefetchShowEpisodes(ctx context.Context, episodes []spotify.CatalogEpisode) {
	limit := len(episodes)
	if limit > 20 {
		limit = 20
	}
	for _, episode := range episodes[:limit] {
		if ctx.Err() != nil {
			return
		}
		a.autoEnsureTTS(ctx, "spotify-browse-episode", episode.ID, episode.Name, tts.PriorityLow)
		coverURL := spotify.PreferredImage(episode.Images, 300)
		if a.ArtworkCache == nil || coverURL == "" {
			continue
		}
		if !a.AllowInsecureArtworkURLs {
			if err := validateArtworkCoverURL(coverURL); err != nil {
				continue
			}
		}
		if _, err := a.ArtworkCache.Fetch(ctx, "spotify:episode:"+episode.ID, coverURL); err != nil && ctx.Err() == nil {
			log.Printf("artwork: prefetching Spotify episode cover %s failed: %v", episode.ID, err)
		}
	}
}

// artistAlbumsPrefetchConcurrency bounds how many album covers are
// downloaded at once when prefetching a Spotify artist's albums (see
// prefetchArtistAlbums). Pi 3 has little spare CPU/RAM -- an artist with
// 200+ albums (NAV10 acceptance: "LEGO Ninjago") must never fire hundreds
// of concurrent HTTP downloads at once, which would starve TTS synthesis,
// mpv and the UI itself of CPU.
const artistAlbumsPrefetchConcurrency = 3

// prefetchArtistAlbums proactively registers LOW-priority TTS for every
// album title (NAV10 acceptance §3: album TTS was not being generated at
// all for a freshly-added artist) and caches every album's cover (§4),
// using only the existing pipelines -- tts.Manager.EnsureText and
// artwork.Cache.Fetch -- never a second TTS system or a separate download
// path. Always runs as a background task (see runBackground's own
// lifecycle context), never on the request path that returns the artist's
// children to the UI: the UI must not wait for the full artwork/TTS set to
// become usable.
//
// Both EnsureText and Fetch are already idempotent against their own
// cache (a cache hit is a fast no-op), so calling this on every artist add
// AND every artist open -- there is deliberately no separate periodic
// refresh job -- never redownloads unchanged artwork or regenerates
// already-cached speech. Albums are processed in the order Spotify
// returned them (newest/most relevant first, the same order the browse
// list renders), so covers for the albums a family sees first tend to
// finish first even though concurrency is bounded. Never fetches album
// tracks -- that stays lazy, only resolved when an album is actually
// opened (see spotifyChildren's ResourceAlbum branch).
func (a *API) prefetchArtistAlbums(ctx context.Context, albums []spotify.CatalogAlbum) {
	for _, album := range albums {
		if ctx.Err() != nil {
			return
		}
		a.autoEnsureTTS(ctx, "spotify-browse-album", album.ID, album.Name, tts.PriorityLow)
	}
	if a.ArtworkCache == nil {
		return
	}
	sem := make(chan struct{}, artistAlbumsPrefetchConcurrency)
	var wg sync.WaitGroup
	for _, album := range albums {
		coverURL := spotify.PreferredImage(album.Images, 300)
		if coverURL == "" {
			continue
		}
		if !a.AllowInsecureArtworkURLs {
			if err := validateArtworkCoverURL(coverURL); err != nil {
				continue
			}
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Add(1)
		go func(albumID, url string) {
			defer wg.Done()
			defer func() { <-sem }()
			if _, err := a.ArtworkCache.Fetch(ctx, "spotify:album:"+albumID, url); err != nil {
				log.Printf("artwork: prefetching cover for album %s failed: %v", albumID, err)
			}
		}(album.ID, coverURL)
	}
	wg.Wait()
}

// validateArtworkCoverURL rejects a cover URL before it is ever fetched
// (and before it is persisted as ArtworkURL) unless it is a plain https
// URL with a real, non-obviously-local hostname. This is the fast,
// network-free half of the SSRF defense against the admin-supplied
// "cover" field (POST /api/admin/spotify/content, currently reachable by
// an authenticated admin, or by anyone on the LAN on a box that has not
// set an admin password yet): it rejects an obviously bad URL immediately
// with a clear error instead of a generic network failure a minute
// later.
//
// It is deliberately not the authoritative check: a hostname that
// resolves to a private/loopback address (or is switched via DNS
// rebinding to one after this check passes) is not caught here, since
// that needs an actual DNS lookup. That part is handled at the real
// network boundary by artwork.NewSafeClient (see its wiring in
// cmd/mupibox/main.go), which resolves and validates the IP it is about
// to dial for every connection it makes, including redirects -- so a
// URL that passes this check can still be refused when actually fetched.
func validateArtworkCoverURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid cover url: %w", err)
	}
	if parsed.Scheme != "https" {
		return errors.New("cover url must use https")
	}
	host := strings.TrimSuffix(parsed.Hostname(), ".")
	if host == "" {
		return errors.New("cover url must have a host")
	}
	if strings.EqualFold(host, "localhost") {
		return errors.New("cover url must not point at localhost")
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := artwork.DisallowLocalAndPrivate(ip); err != nil {
			return fmt.Errorf("cover url must not point at a private/loopback/link-local address: %w", err)
		}
	}
	return nil
}

// removeCachedArtwork deletes the on-disk file behind a servedPath (as
// stored in SpotifyContentItem.ArtworkCachePath), if any. A no-op for an
// empty path (item never had cached artwork) or a missing ArtworkCache. A
// deletion failure is logged, never returned -- removing a content item
// must never fail just because its cover file could not be removed, see
// docs "Fehler beim Dateilöschen dürfen das Entfernen des Content-Items
// nicht blockieren".
func (a *API) removeCachedArtwork(servedPath string) {
	if a.ArtworkCache == nil || strings.TrimSpace(servedPath) == "" {
		return
	}
	diskPath := filepath.Join(a.ArtworkCache.Dir, filepath.Base(servedPath))
	if err := os.Remove(diskPath); err != nil && !os.IsNotExist(err) {
		log.Printf("artwork: removing cached file %s failed: %v", diskPath, err)
	}
}

// spotifyContentItemView is a store.SpotifyContentItem plus its derived,
// provider-neutral capability set -- the admin portal decides whether to
// offer "RFID zuordnen" from Capabilities.CanBindRFID, never from a
// hardcoded "if provider_type == artist" check.
type spotifyContentItemView struct {
	store.SpotifyContentItem
	Capabilities MediaCapabilities `json:"capabilities"`
	// Crawl is the album-list progress of an artist (nil for other types).
	Crawl *spotifyCrawlView `json:"crawl,omitempty"`
}

// spotifyCrawlView mirrors artistCrawl progress for the admin list.
type spotifyCrawlView struct {
	Loaded   int  `json:"loaded"`
	Total    int  `json:"total,omitempty"`
	Complete bool `json:"complete"`
	Queued   bool `json:"queued"`
}

func (a *API) spotifyContentItemViews(items []store.SpotifyContentItem) []spotifyContentItemView {
	out := make([]spotifyContentItemView, 0, len(items))
	for _, item := range items {
		view := spotifyContentItemView{SpotifyContentItem: item, Capabilities: CapabilitiesForKind("spotify-" + item.ProviderType)}
		if item.ProviderType == "artist" && a.Store != nil {
			loaded, total, complete, queued := a.crawlStatus(item.ProviderID)
			view.Crawl = &spotifyCrawlView{Loaded: loaded, Total: total, Complete: complete, Queued: queued}
		}
		out = append(out, view)
	}
	return out
}

func providerTypeLabel(t string) string {
	switch t {
	case "artist":
		return "Künstler"
	case "album":
		return "Album"
	case "playlist":
		return "Playlist"
	case "show":
		return "Show / Podcast"
	case "episode":
		return "Episode"
	default:
		return ""
	}
}

// spotifyReady reports whether both halves of the Spotify Web API stack
// (an app registered by SpotifyAuth.SetClientID, and a completed account
// pairing) are present, and returns a clear error naming whichever is not.
func (a *API) spotifyReady() error {
	if !a.spotifyUseAllowed() {
		return spotify.ErrUseDisabled
	}
	if a.SpotifyAuth == nil || a.SpotifyWebAPI == nil {
		return errors.New("spotify web api is not available")
	}
	if a.SpotifyAuth.ClientID() == "" {
		return errors.New("spotify client_id is not configured")
	}
	if !a.SpotifyAuth.CatalogReady() {
		return errors.New("no spotify account is connected and no client secret is set")
	}
	return nil
}

// spotifyProblem answers a failed Web API call: a rate limit becomes 429 with
// Retry-After (the UI shows a dedicated message instead of a generic error),
// everything else stays 502.
func spotifyProblem(w http.ResponseWriter, err error) {
	if rl, ok := spotify.IsRateLimited(err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(rl.RetryAfter().Seconds())+1))
		problem(w, http.StatusTooManyRequests, err)
		return
	}
	problem(w, http.StatusBadGateway, err)
}

func (a *API) registerSpotifyAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/spotify/status", func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"configured": false, "connected": false, "enabled": a.spotifyUseAllowed(), "redirect_uri": spotify.HostedRedirectURI,
			"soloist_key_configured": false, "playback_scopes_granted": false, "reauthorization_required": false,
		}
		if a.SpotifyAuth != nil {
			resp["configured"] = a.SpotifyAuth.ClientID() != ""
			resp["connected"] = a.SpotifyAuth.Connected()
			resp["playback_scopes_granted"] = a.SpotifyAuth.PlaybackControlScopesGranted()
			resp["reauthorization_required"] = a.SpotifyAuth.NeedsPlaybackReauthorization()
			resp["client_secret_configured"] = a.SpotifyAuth.HasClientSecret()
		}
		if a.Store != nil {
			// Spotify ends an account authorization six months after it was
			// given; with a client secret the catalog no longer depends on it.
			if at, ok, err := a.Store.LoadSpotifyAuthorizedAt(); err == nil && ok && a.SpotifyAuth != nil && a.SpotifyAuth.Connected() {
				resp["authorized_at"] = at.UTC().Format(time.RFC3339)
				resp["authorization_expires_at"] = at.AddDate(0, 6, 0).UTC().Format(time.RFC3339)
			}
			if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
				resp["playback_backend"] = settings.Providers.Spotify.PlaybackBackend
			}
			if _, ok, err := a.Store.LoadSpotifySoloistAPIKey(); err == nil {
				resp["soloist_key_configured"] = ok
			}
		}
		if a.SpotifyWebAPI != nil {
			if until := a.SpotifyWebAPI.BlockedUntil(); !until.IsZero() {
				resp["rate_limited_until"] = until.UTC().Format(time.RFC3339)
			}
		}
		resp["soloist_update"] = a.currentSoloistUpdateStatus()
		// Without a player session the box greys out every Spotify cover; a
		// fresh Soloist gets one once the box is picked in the Spotify app.
		resp["session_ready"] = a.spotifyPlayerReady()
		jsonResponse(w, http.StatusOK, resp)
	})
	mux.HandleFunc("PUT /api/admin/spotify/soloist-key", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			APIKey string `json:"api_key"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SaveSpotifySoloistAPIKey(input.APIKey); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err == nil && ok && a.SpotifyConfigDir != "" {
			key, _, _ := a.Store.LoadSpotifySoloistAPIKey()
			_ = spotify.WriteSoloistRuntimeConfig(a.SpotifyConfigDir, key, settings.Providers.Spotify.PlaybackBackend, settings.Audio.StartupVolume)
		}
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true, "configured": strings.TrimSpace(input.APIKey) != "", "restart_required": true})
	})
	mux.HandleFunc("POST /api/admin/spotify/soloist-update", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := a.Connectivity.TriggerSoloistUpdate(ctx); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{"started": true})
	})

	mux.HandleFunc("PUT /api/admin/spotify/client-secret", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.SpotifyAuth == nil || a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api is not available"))
			return
		}
		var input struct {
			ClientSecret string `json:"client_secret"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		secret := strings.TrimSpace(input.ClientSecret)
		if secret != "" && !spotifyClientSecretPattern.MatchString(secret) {
			problem(w, http.StatusBadRequest, errors.New("the client secret is the 32-character code from the Spotify app's settings"))
			return
		}
		if err := a.Store.SaveSpotifyClientSecret(secret); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.SpotifyAuth.SetClientSecret(secret)
		jsonResponse(w, http.StatusOK, map[string]bool{"saved": true, "configured": secret != ""})
	})
	mux.HandleFunc("PUT /api/admin/spotify/client-id", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.SpotifyAuth == nil || a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api is not available"))
			return
		}
		var input struct {
			ClientID string `json:"client_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		clientID := strings.TrimSpace(input.ClientID)
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = errors.New("settings not initialized")
			}
			problem(w, http.StatusInternalServerError, err)
			return
		}
		settings.Providers.Spotify.ClientID = clientID
		if err := a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		a.SpotifyAuth.SetClientID(clientID)
		// Spotify's limit belongs to the app: a new client id starts clean.
		a.adoptSpotifyClient()
		jsonResponse(w, http.StatusOK, map[string]bool{"saved": true})
	})
	mux.HandleFunc("POST /api/admin/spotify/auth/start", func(w http.ResponseWriter, r *http.Request) {
		if a.SpotifyAuth == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api is not available"))
			return
		}
		authorizeURL, state, err := a.SpotifyAuth.StartAuth()
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{
			"authorize_url": authorizeURL, "state": state, "redirect_uri": spotify.HostedRedirectURI,
		})
	})
	mux.HandleFunc("POST /api/admin/spotify/auth/complete", func(w http.ResponseWriter, r *http.Request) {
		if a.SpotifyAuth == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api is not available"))
			return
		}
		var input struct {
			Pasted string `json:"pasted"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		code, state, err := spotify.ParseCallback(input.Pasted)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if err := a.SpotifyAuth.CompleteAuth(ctx, code, state); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if a.Store != nil {
			_ = a.Store.SaveSpotifyAuthorizedAt(time.Now())
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"connected": true})
	})
	mux.HandleFunc("POST /api/admin/spotify/auth/disconnect", func(w http.ResponseWriter, r *http.Request) {
		if a.SpotifyAuth == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify web api is not available"))
			return
		}
		if err := a.SpotifyAuth.Disconnect(); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"connected": false})
	})
}

type spotifyResolveResponse struct {
	ProviderType string `json:"provider_type"`
	ProviderID   string `json:"provider_id"`
	ProviderURI  string `json:"provider_uri"`
	ProviderName string `json:"provider_name"`
	Cover        string `json:"cover,omitempty"`
}

// spotifyClientSecretPattern: Spotify shows client secrets as 32 hex digits.
var spotifyClientSecretPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

type spotifySearchItem struct {
	ProviderType string `json:"provider_type"`
	ProviderID   string `json:"provider_id"`
	ProviderURI  string `json:"provider_uri"`
	ProviderName string `json:"provider_name"`
	Subtitle     string `json:"subtitle,omitempty"`
	Cover        string `json:"cover,omitempty"`
}

// Spotify's search order often puts an unrelated artist ahead of an exact
// album match. Re-rank only the already-fetched results, never issue extra
// API searches (especially important for shared family API quotas).
func normalizeSpotifySearchText(text string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, text)), " ")
}

func spotifySearchRank(query string, item spotifySearchItem) int {
	q := normalizeSpotifySearchText(query)
	name := normalizeSpotifySearchText(item.ProviderName)
	if q == "" || name == "" {
		return 100
	}
	rank := 80
	switch {
	case name == q:
		rank = 0
	case strings.HasPrefix(name, q+" "):
		rank = 12
	case strings.Contains(" "+name+" ", " "+q+" "):
		rank = 24
	case strings.Contains(name, q):
		rank = 35
	default:
		words := strings.Fields(q)
		matches := 0
		for _, word := range words {
			if strings.Contains(name, word) {
				matches++
			}
		}
		rank = 70 - 15*matches/max(1, len(words))
	}
	if strings.HasPrefix(q, "folge ") || strings.ContainsAny(q, "0123456789") {
		if item.ProviderType == "album" {
			rank -= 3
		}
	}
	return rank
}

func rankSpotifySearchItems(query, category string, items []spotifySearchItem) []spotifySearchItem {
	filtered := make([]spotifySearchItem, 0, len(items))
	for _, item := range items {
		if category != "" && item.ProviderType != category {
			continue
		}
		filtered = append(filtered, item)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return spotifySearchRank(query, filtered[i]) < spotifySearchRank(query, filtered[j])
	})
	return filtered
}

func (a *API) registerSpotifyContentRoutes(mux *http.ServeMux) {
	a.registerSpotifyArtistExclusionRoutes(mux)
	spotifyLibraryCatalogSearch := func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		if len([]rune(query)) < 3 {
			problem(w, http.StatusBadRequest, errors.New("spotify search requires at least 3 characters"))
			return
		}
		// The same search within spotifySearchCacheTTL costs no request
		// (like MuPiBox Classic: parents add several hits of one search).
		cacheKey := strings.ToLower(query)
		var result spotify.CatalogSearchResult
		if raw, found, stale, err := a.Store.GetSpotifyCache("search", cacheKey); err != nil || !found || stale || json.Unmarshal([]byte(raw), &result) != nil {
			if err := a.spotifyReady(); err != nil {
				problem(w, http.StatusServiceUnavailable, err)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			if result, err = a.SpotifyWebAPI.SearchCatalog(ctx, query, 6); err != nil {
				spotifyProblem(w, err)
				return
			}
			a.cacheMeta("search", cacheKey, result, spotifySearchCacheTTL)
		}
		items := make([]spotifySearchItem, 0, len(result.Artists)+len(result.Albums)+len(result.Playlists)+len(result.Shows))
		for _, artist := range result.Artists {
			if strings.TrimSpace(artist.ID) == "" {
				continue
			}
			items = append(items, spotifySearchItem{
				ProviderType: "artist", ProviderID: artist.ID, ProviderURI: artist.URI,
				ProviderName: artist.Name, Subtitle: providerTypeLabel("artist"),
				Cover: spotify.PreferredImage(artist.Images, 300),
			})
		}
		for _, album := range result.Albums {
			if strings.TrimSpace(album.ID) == "" {
				continue
			}
			artistNames := make([]string, 0, len(album.Artists))
			for _, artist := range album.Artists {
				if name := strings.TrimSpace(artist.Name); name != "" {
					artistNames = append(artistNames, name)
				}
			}
			subtitle := providerTypeLabel("album")
			if len(artistNames) > 0 {
				subtitle += " · " + strings.Join(artistNames, ", ")
			}
			items = append(items, spotifySearchItem{
				ProviderType: "album", ProviderID: album.ID, ProviderURI: album.URI,
				ProviderName: album.Name, Subtitle: subtitle,
				Cover: spotify.PreferredImage(album.Images, 300),
			})
		}
		for _, playlist := range result.Playlists {
			if strings.TrimSpace(playlist.ID) == "" {
				continue
			}
			items = append(items, spotifySearchItem{
				ProviderType: "playlist", ProviderID: playlist.ID, ProviderURI: playlist.URI,
				ProviderName: playlist.Name, Subtitle: providerTypeLabel("playlist"),
				Cover: spotify.PreferredImage(playlist.Images, 300),
			})
		}
		for _, show := range result.Shows {
			if strings.TrimSpace(show.ID) == "" {
				continue
			}
			subtitle := providerTypeLabel("show")
			if publisher := strings.TrimSpace(show.Publisher); publisher != "" {
				subtitle += " · " + publisher
			}
			items = append(items, spotifySearchItem{
				ProviderType: "show", ProviderID: show.ID, ProviderURI: show.URI,
				ProviderName: show.Name, Subtitle: subtitle,
				Cover: spotify.PreferredImage(show.Images, 300),
			})
		}
		category := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
		if category != "" && category != "album" && category != "artist" && category != "playlist" && category != "show" {
			problem(w, http.StatusBadRequest, errors.New("unsupported Spotify search type"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": rankSpotifySearchItems(query, category, items)})
	}
	mux.HandleFunc("GET /api/admin/spotify/search", spotifyLibraryCatalogSearch)
	mux.HandleFunc("GET /api/library/spotify/search", func(w http.ResponseWriter, r *http.Request) {
		if parentalProviderBlocked(a.parentalSettings(), "spotify") {
			problem(w, http.StatusForbidden, errors.New("Spotify ist durch die Elternkontrolle gesperrt"))
			return
		}
		// This page needs no login. Without one, the rule of the display
		// search applies: parents have to approve the catalogue first.
		if !a.parentActionAuthorized(r) {
			approved, err := a.approvedMediaCatalogs()
			if err != nil {
				problem(w, http.StatusServiceUnavailable, err)
				return
			}
			if !slices.ContainsFunc(approved, func(c mediaCatalog) bool { return c.ID == "spotify" }) {
				mediaCatalogProblem(w, "spotify", errMediaCatalogLocked)
				return
			}
		}
		spotifyLibraryCatalogSearch(w, r)
	})

	mux.HandleFunc("POST /api/admin/spotify/resolve", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			URL string `json:"url"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		resourceType, id, err := spotify.ParseURL(input.URL)
		if err == nil {
			// oEmbed answers name/cover without the Web API, so the Web API
			// only has to be ready when that source is off.
			err = a.spotifyResolveReadyFor(resourceType)
			if err != nil {
				problem(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if resourceType == spotify.ResourceTrack {
			problem(w, http.StatusBadRequest, errors.New("adding a single track directly is not supported yet -- add its album or playlist"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		resp, err := a.resolveSpotifyResource(ctx, resourceType, id)
		if err != nil {
			spotifyProblem(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, resp)
	})

	mux.HandleFunc("GET /api/admin/spotify/content", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		rowID := strings.TrimSpace(r.URL.Query().Get("row_id"))
		if rowID == "" {
			problem(w, http.StatusBadRequest, errors.New("row_id is required"))
			return
		}
		items, err := a.Store.ListSpotifyContentItems(rowID)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": a.spotifyContentItemViews(items)})
	})

	mux.HandleFunc("POST /api/admin/spotify/content", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			RowID        string `json:"row_id"`
			ProviderType string `json:"provider_type"`
			ProviderID   string `json:"provider_id"`
			ProviderURI  string `json:"provider_uri"`
			ProviderName string `json:"provider_name"`
			DisplayName  string `json:"display_name"`
			Cover        string `json:"cover"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		item, err := a.Store.InsertSpotifyContentItem(store.SpotifyContentItem{
			RowID: input.RowID, ProviderType: input.ProviderType, ProviderID: input.ProviderID,
			ProviderURI: input.ProviderURI, ProviderName: input.ProviderName, DisplayName: input.DisplayName,
			ArtworkURL: input.Cover,
		})
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		// Best-effort, synchronous (this is an explicit "add this medium"
		// admin action, not a hot/polled path): a failed download must
		// never fail the add itself, see cacheSpotifyArtwork.
		if served := a.cacheSpotifyArtwork(r.Context(), item, input.Cover); served != "" {
			item.ArtworkCachePath = served
		}
		// Register immediately (LOW priority): a newly-added visible Spotify
		// name should not wait for the next full bulk sync to become
		// speakable -- see docs/tts.md's "content created -> EnsureText
		// immediately" rule, same as navigation labels. A TTS failure must
		// never fail the add itself -- EnsureText already guarantees that
		// (see its own doc comment), so its return value is intentionally
		// ignored here, same as everywhere else this is called.
		a.autoEnsureTTS(r.Context(), "spotify-item", item.ID, item.DisplayName, tts.PriorityLow)
		// NAV10 acceptance §3/§4: an added artist's albums must start
		// getting TTS/artwork prefetched right away, not only the first
		// time a family happens to open it (registerSpotifySpeech never
		// walks browse children, see its doc comment). Fetching the album
		// list itself hits the Spotify Web API, so it goes through the same
		// background task as the actual prefetch work rather than the
		// synchronous add response.
		// Nothing below the added level is fetched here: an artist's albums
		// are only loaded when somebody opens the artist (see
		// spotify_crawl.go), an album's tracks only when it is opened.
		// Everything that can be loaded without the Web API is fetched now,
		// and speech is queued if TTS is active (see spotify_warm.go).
		a.warmAddedItem(item)
		jsonResponse(w, http.StatusOK, spotifyContentItemView{SpotifyContentItem: item, Capabilities: CapabilitiesForKind("spotify-" + item.ProviderType)})
	})

	mux.HandleFunc("PUT /api/admin/spotify/content/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			DisplayName  *string `json:"display_name"`
			PlaybackSort *string `json:"playback_sort"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		id := r.PathValue("id")
		if input.DisplayName == nil && input.PlaybackSort == nil {
			problem(w, http.StatusBadRequest, errors.New("display_name or playback_sort is required"))
			return
		}
		if input.PlaybackSort != nil {
			if err := a.Store.UpdateSpotifyContentItemPlaybackSort(id, *input.PlaybackSort); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
		}
		if input.DisplayName != nil {
			if err := a.Store.UpdateSpotifyContentItemDisplayName(id, *input.DisplayName); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
			a.autoEnsureTTS(r.Context(), "spotify-item", id, *input.DisplayName, tts.PriorityLow)
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"saved": true})
	})

	mux.HandleFunc("POST /api/admin/spotify/content/{id}/refresh", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		item, found, err := a.Store.GetSpotifyContentItemByID(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !found || item.ProviderType != "artist" {
			problem(w, http.StatusNotFound, errors.New("only added artists have an album list to refresh"))
			return
		}
		a.forceArtistRefresh(item.ProviderID)
		jsonResponse(w, http.StatusOK, map[string]bool{"queued": true})
	})

	mux.HandleFunc("DELETE /api/admin/spotify/content/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		id := r.PathValue("id")
		// Look the item up first (best-effort) so its cached artwork file,
		// if any, can be removed once the row itself is gone -- item.ID is
		// derived solely from provider_type+provider_id (see
		// InsertSpotifyContentItem), so exactly one row can ever own a
		// given artwork cache key; no other item can be pointing at the
		// same file.
		item, found, _ := a.Store.GetSpotifyContentItemByID(id)
		if err := a.Store.DeleteSpotifyContentItem(id); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if found {
			a.removeCachedArtwork(item.ArtworkCachePath)
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"deleted": true})
	})

	mux.HandleFunc("GET /api/spotify/content/{type}/{id}/children", func(w http.ResponseWriter, r *http.Request) {
		resourceType := spotify.ResourceType(r.PathValue("type"))
		id := r.PathValue("id")
		// A cached show list is shown even without the Web API.
		if err := a.spotifyReadyFor(resourceType); err != nil && !(resourceType == spotify.ResourceShow && a.hasCached("show-episodes", id)) {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		ctx = context.WithValue(ctx, spotifyBrowseFlagsKey{}, spotifyBrowseFlagsFromRequest(r))
		if r.URL.Query().Get("poll") == "" {
			a.touchSpotifyUse()
		}
		resp, err := a.spotifyChildren(ctx, resourceType, id)
		if err != nil {
			spotifyProblem(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, resp)
	})
}

// cacheTTL by resource (artist album lists have their own crawl state, see
// spotify_crawl.go): album track lists change rarely once released; playlists (including collaborative ones) can
// change at any time, so they get a much shorter TTL.
const (
	albumTracksCacheTTL   = 7 * 24 * time.Hour
	playlistTracksCacheTL = 2 * time.Hour
	spotifySearchCacheTTL = 6 * time.Hour
	metadataCacheTTL      = 7 * 24 * time.Hour
)

func (a *API) resolveSpotifyResource(ctx context.Context, resourceType spotify.ResourceType, id string) (spotifyResolveResponse, error) {
	switch resourceType {
	case spotify.ResourceArtist:
		artist, err := cachedSWR(a, ctx, "meta:artist", id, metadataCacheTTL, func(ctx context.Context) (spotify.CatalogArtist, error) {
			return a.fetchArtistMeta(ctx, id)
		})
		if err != nil {
			return spotifyResolveResponse{}, err
		}
		return spotifyResolveResponse{ProviderType: "artist", ProviderID: artist.ID, ProviderURI: artist.URI, ProviderName: artist.Name, Cover: spotify.PreferredImage(artist.Images, 300)}, nil
	case spotify.ResourceAlbum:
		album, err := cachedSWR(a, ctx, "meta:album", id, metadataCacheTTL, func(ctx context.Context) (spotify.CatalogAlbum, error) {
			return a.fetchAlbumMeta(ctx, id)
		})
		if err != nil {
			return spotifyResolveResponse{}, err
		}
		return spotifyResolveResponse{ProviderType: "album", ProviderID: album.ID, ProviderURI: album.URI, ProviderName: album.Name, Cover: spotify.PreferredImage(album.Images, 300)}, nil
	case spotify.ResourcePlaylist:
		playlist, err := cachedSWR(a, ctx, "meta:playlist", id, metadataCacheTTL, func(ctx context.Context) (spotify.CatalogPlaylist, error) {
			return a.fetchPlaylistMeta(ctx, id)
		})
		if err != nil {
			return spotifyResolveResponse{}, err
		}
		return spotifyResolveResponse{ProviderType: "playlist", ProviderID: playlist.ID, ProviderURI: playlist.URI, ProviderName: playlist.Name, Cover: spotify.PreferredImage(playlist.Images, 300)}, nil
	case spotify.ResourceShow:
		show, err := cachedSWR(a, ctx, "meta:show", id, metadataCacheTTL, func(ctx context.Context) (spotify.CatalogShow, error) {
			return a.fetchShowMeta(ctx, id)
		})
		if err != nil {
			return spotifyResolveResponse{}, err
		}
		return spotifyResolveResponse{ProviderType: "show", ProviderID: show.ID, ProviderURI: show.URI, ProviderName: show.Name, Cover: spotify.PreferredImage(show.Images, 300)}, nil
	default:
		return spotifyResolveResponse{}, fmt.Errorf("unsupported resource type %q", resourceType)
	}
}

// spotifyChild is one entry of a children listing -- a generic shape so
// QML never needs Spotify-specific rendering logic (see docs/spotify.md's
// Phase 3B "QML muss mit einem generischen Navigationsmodell arbeiten").
type spotifyChild struct {
	ProviderType     string            `json:"provider_type"`
	ProviderID       string            `json:"provider_id"`
	ProviderURI      string            `json:"provider_uri"`
	Name             string            `json:"name"`
	Subtitle         string            `json:"subtitle,omitempty"`
	Cover            string            `json:"cover,omitempty"`
	DurationMS       int64             `json:"duration_ms,omitempty"`
	ReleaseDate      string            `json:"release_date,omitempty"`
	IsPlayable       *bool             `json:"is_playable,omitempty"`
	Capabilities     MediaCapabilities `json:"capabilities"`
	ExternalProvider string            `json:"external_provider,omitempty"`
	ExternalSource   string            `json:"external_source,omitempty"`
	// What the media server's account heard of a title (Jellyfin); only for
	// the box itself.
	heardMS  int64
	heardAll bool
	heardAt  time.Time
	// SpeechSourceType/SpeechSourceRef mirror HomeItem's fields of the same
	// name (see server.go) so the same generic short-tap/long-press touch
	// pattern works for dynamically browsed content too. An artist's own
	// album children are now proactively registered into tts_jobs by
	// prefetchArtistAlbums (LOW priority, on add and on every open) --
	// registerSpotifySpeech still only walks admin-added content, see its
	// doc comment. A track (album/playlist contents) is still never
	// proactively registered, only album-level browse children -- but every
	// speakable item here goes through the exact same POST /api/speak ->
	// TTSManager.ResolveSpeech on-demand path everything else uses either
	// way: a cache hit plays immediately, a miss renders in bounded time
	// server-side without ever blocking the QML UI thread. No second TTS
	// engine, no synchronous generation on the UI thread.
	SpeechSourceType string `json:"speech_source_type,omitempty"`
	SpeechSourceRef  string `json:"speech_source_ref,omitempty"`
	// ResolveKey is set for an album derived from an artist listing that has no
	// ID yet: the UI asks POST /api/spotify/content/artist/{id}/album-target
	// what to play when it is tapped.
	ResolveKey string `json:"resolve_key,omitempty"`
}
type spotifyChildrenResponse struct {
	ParentType string         `json:"parent_type"`
	ParentID   string         `json:"parent_id"`
	Items      []spotifyChild `json:"items"`
	// Complete is false for an artist crawl in progress OR an incomplete
	// playlist track listing (the latter is shown with a warning, not polled).
	Complete         bool   `json:"complete"`
	IncompleteReason string `json:"incomplete_reason,omitempty"`
	// Total is Spotify's album count for an artist (0 when unknown); with
	// Complete=false the UI shows "N of Total".
	Total int `json:"total,omitempty"`
}

// Browse polls must be read-only. Load-more is an explicit user action that
// may request one additional page. Neither flag is a provider-level setting.
type spotifyBrowseFlags struct {
	cacheOnly, loadMore bool
	knownCount          int // -1 for callers without a visible item count
}
type spotifyBrowseFlagsKey struct{}

func spotifyBrowseFlagsFromRequest(r *http.Request) spotifyBrowseFlags {
	flags := spotifyBrowseFlags{
		cacheOnly:  r.URL.Query().Get("poll") != "",
		loadMore:   r.URL.Query().Get("load_more") != "",
		knownCount: -1,
	}
	if count, err := strconv.Atoi(r.URL.Query().Get("known_count")); err == nil && count >= 0 {
		flags.knownCount = count
	}
	return flags
}

func (a *API) spotifyChildren(ctx context.Context, resourceType spotify.ResourceType, id string) (spotifyChildrenResponse, error) {
	resp := spotifyChildrenResponse{ParentType: string(resourceType), ParentID: id, Items: []spotifyChild{}, Complete: true}
	flags, _ := ctx.Value(spotifyBrowseFlagsKey{}).(spotifyBrowseFlags)
	switch resourceType {
	case spotify.ResourceArtist:
		// A positive selection is already complete for child-facing browsing;
		// never crawl hundreds of unrelated singles or show "Weitere laden".
		onlySelected := false
		if a.Store != nil {
			if keys, err := a.Store.HiddenSpotifyArtistAlbums(id); err == nil && artistAllowlistEnabled(keys) {
				onlySelected = true
				flags.cacheOnly = true
				flags.loadMore = false
			}
		}
		// A complete Web API crawl (with album IDs) is used as it is. Otherwise
		// go-librespot's artist listing gives the album list without any Web
		// API request (see spotify_ctxalbums.go).
		if st, found := a.loadCrawl(id); !flags.cacheOnly && !flags.loadMore && (!found || !st.Complete) {
			if c, ok := a.librespotArtistAlbums(ctx, id); ok {
				resp.Items = a.ctxAlbumChildren(id, c)
				resp.Complete, resp.Total = true, len(resp.Items)
				return resp, nil
			}
		}
		crawl, found := a.loadCrawl(id)
		if onlySelected && (!found || len(crawl.Albums) == 0) {
			if ctxAlbums, ctxFound := a.loadCtxAlbums(id); ctxFound {
				resp.Items = a.ctxAlbumChildren(id, ctxAlbums)
				resp.Complete, resp.Total = true, len(resp.Items)
				return resp, nil
			}
		}
		if flags.loadMore && found && !crawl.Complete {
			// The idle preloader may already have prepared the next page.
			// Reveal that cache for free before spending another request.
			// known_count is the number of VISIBLE albums reported by the
			// client; comparing it to the unfiltered cache count causes the
			// "load more" button to do nothing after most albums are hidden.
			cachedVisible := 0
			excluded := a.artistExcludedKeys(id)
			for _, album := range crawl.Albums {
				if !excluded[album.ID] {
					cachedVisible++
				}
			}
			if flags.knownCount < 0 || cachedVisible <= flags.knownCount {
				if _, err := a.crawlStep(ctx, id); err != nil {
					return resp, err
				}
				crawl, _ = a.loadCrawl(id)
			}
		} else if !flags.cacheOnly && (!found || len(crawl.Albums) == 0) {
			var err error
			crawl, err = a.artistFirstChunk(ctx, id)
			if err != nil {
				return resp, err
			}
		}
		if !flags.cacheOnly && !onlySelected {
			// A real open (not a poll) of a series listed through the Web
			// API: after the tap got its first page, the series sync
			// completes and refreshes it in the background
			// (spotify_crawl.go). go-librespot listings above stay free of
			// Web API requests, polls never add any.
			a.noteArtistOpened(id)
		}
		resp.Complete = crawl.Complete
		resp.Total = crawl.Total
		albums := crawl.Albums
		// Cover/TTS prefetch is bounded; further albums load their cover on
		// demand instead of hundreds of downloads and speech jobs per open.
		prefetch := albums
		if len(prefetch) > artistPrefetchLimit {
			prefetch = prefetch[:artistPrefetchLimit]
		}
		if !flags.cacheOnly {
			// One prefetch per artist at a time: opening it again while
			// covers are still loading must not start the same downloads
			// and speech jobs twice (audit FINDING-021).
			if _, running := a.artistPrefetching.LoadOrStore(id, true); !running {
				ctx := a.spotifyJobContext()
				a.runBackground(func(_ context.Context) {
					defer a.artistPrefetching.Delete(id)
					a.prefetchArtistAlbums(ctx, prefetch)
				})
			}
		}
		hidden := a.artistExcludedKeys(id)
		for _, album := range albums {
			if hidden[album.ID] {
				continue
			}
			year := album.ReleaseDate
			if len(year) >= 4 {
				year = year[:4]
			}
			resp.Items = append(resp.Items, spotifyChild{
				ProviderType: "album", ProviderID: album.ID, ProviderURI: album.URI, Name: album.Name,
				Subtitle: strings.TrimSpace(year + " · " + album.AlbumType), Cover: a.albumCoverURL(album.ID, spotify.PreferredImage(album.Images, 300)), ReleaseDate: album.ReleaseDate,
				Capabilities:     CapabilitiesForKind("spotify-album"),
				SpeechSourceType: "spotify-browse-album", SpeechSourceRef: album.ID,
			})
		}
		if onlySelected {
			resp.Complete = true
			resp.Total = len(resp.Items)
		}
	case spotify.ResourceAlbum:
		var tracks []spotify.CatalogTrack
		if flags.cacheOnly {
			raw, found, _, err := a.Store.GetSpotifyCache("album-tracks", id)
			if err != nil || !found || json.Unmarshal([]byte(raw), &tracks) != nil {
				return resp, nil
			}
		} else {
			var err error
			tracks, err = cachedSWR(a, ctx, "album-tracks", id, albumTracksCacheTTL, func(ctx context.Context) ([]spotify.CatalogTrack, error) {
				return a.fetchAlbumTracks(ctx, id)
			})
			if err != nil {
				return resp, err
			}
		}
		for _, track := range tracks {
			resp.Items = append(resp.Items, spotifyChild{
				ProviderType: "track", ProviderID: track.ID, ProviderURI: track.URI, Name: track.Name,
				Subtitle: artistNames(track.Artists), DurationMS: track.DurationMS,
				IsPlayable: track.IsPlayable, Capabilities: spotifyTrackCapabilities(track),
				SpeechSourceType: "spotify-browse-track", SpeechSourceRef: track.ID,
			})
		}
	case spotify.ResourcePlaylist:
		mode, modeErr := a.spotifyPlaylistPlaybackSort(id)
		if modeErr != nil {
			return resp, modeErr
		}
		var listing playlistTrackListing
		if mode != "spotify" {
			if flags.cacheOnly {
				return resp, nil // No network fetch for cache-only requests.
			}
			tracks, err := cachedSWR(a, ctx, "playlist-tracks-"+mode, id, 5*time.Minute, func(ctx context.Context) ([]spotify.CatalogTrack, error) {
				return a.sortedSpotifyPlaylistTracks(ctx, id, mode)
			})
			if err != nil {
				return resp, err
			}
			listing = playlistTrackListing{Tracks: tracks, Complete: true}
		} else if flags.cacheOnly {
			cached, found, _, err := a.loadPlaylistTrackListing(id)
			if err != nil || !found {
				return resp, nil
			}
			listing = cached
		} else {
			var err error
			listing, err = a.playlistTrackListingCached(ctx, id)
			if err != nil {
				return resp, err
			}
		}
		resp.Complete = listing.Complete
		resp.IncompleteReason = listing.IncompleteReason
		resp.Total = len(listing.Tracks)
		for _, track := range listing.Tracks {
			resp.Items = append(resp.Items, spotifyChild{
				ProviderType: "track", ProviderID: track.ID, ProviderURI: track.URI, Name: track.Name,
				Subtitle: artistNames(track.Artists), DurationMS: track.DurationMS,
				IsPlayable: track.IsPlayable, Capabilities: spotifyTrackCapabilities(track),
				SpeechSourceType: "spotify-browse-track", SpeechSourceRef: track.ID,
			})
		}
	case spotify.ResourceShow:
		var episodes []spotify.CatalogEpisode
		if flags.cacheOnly {
			episodes, _, _ = a.cachedShowEpisodes(id)
		} else if flags.loadMore {
			cached, found, _ := a.cachedShowEpisodes(id)
			if found && flags.knownCount >= 0 && len(cached) > flags.knownCount {
				// Display only had the first page; the next one is already warm.
				episodes = cached
			} else {
				var err error
				episodes, err = a.loadMoreShowEpisodes(ctx, id)
				if err != nil {
					return resp, err
				}
			}
		} else {
			var err error
			episodes, err = a.showEpisodes(ctx, id)
			if err != nil {
				return resp, err
			}
		}
		progress, hasProgress := a.showProgress(id)
		if hasProgress {
			resp.Complete, resp.Total = !progress.More, progress.Total
		}
		if !flags.cacheOnly {
			prefetch := append([]spotify.CatalogEpisode(nil), episodes...)
			ctx := a.spotifyJobContext()
			a.runBackground(func(_ context.Context) { a.prefetchShowEpisodes(ctx, prefetch) })
		}
		for _, episode := range episodes {
			resp.Items = append(resp.Items, spotifyChild{
				ProviderType: "episode", ProviderID: episode.ID, ProviderURI: episode.URI, Name: episode.Name,
				Subtitle: strings.TrimSpace(episode.ReleaseDate), DurationMS: episode.DurationMS, ReleaseDate: episode.ReleaseDate,
				Cover:            a.episodeCoverURL(episode.ID, spotify.PreferredImage(episode.Images, 300)),
				Capabilities:     CapabilitiesForKind("spotify-episode"),
				SpeechSourceType: "spotify-browse-episode", SpeechSourceRef: episode.ID,
			})
		}
	default:
		return resp, fmt.Errorf("resource type %q has no browsable children", resourceType)
	}
	return resp, nil
}

// spotifyTrackCapabilities only denies playback when Spotify actually provides
// is_playable=false; the generic can_play flag is a capability, not a
// guarantee that Soloist will accept a track under this account.
func spotifyTrackCapabilities(track spotify.CatalogTrack) MediaCapabilities {
	caps := CapabilitiesForKind("spotify-track")
	if track.IsPlayable != nil && !*track.IsPlayable {
		caps.CanPlay = false
	}
	return caps
}

func artistNames(artists []spotify.CatalogArtist) string {
	names := make([]string, 0, len(artists))
	for _, a := range artists {
		names = append(names, a.Name)
	}
	return strings.Join(names, ", ")
}

// registerSpotifySpeech registers every currently-bound Spotify item's
// display name (LOW priority, per docs/spotify.md's Phase 3B section) --
// called from RegisterAllSpeakableContent alongside the local library walk.
// Deliberately does not walk cached children (albums/tracks): those are
// fetched/cached lazily on browse, not proactively synced, so registering
// their speech here would either be empty (nothing cached yet) or grow
// unbounded as a family browses more content over time.
func (a *API) registerSpotifySpeech(ctx context.Context) {
	items, err := a.Store.ListAllSpotifyContentItems()
	if err != nil {
		return
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		_ = a.CurrentTTSManager().EnsureText(ctx, "spotify-item", item.ID, item.DisplayName, tts.PriorityLow)
	}
}
