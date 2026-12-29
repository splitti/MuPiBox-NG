package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

type smartSyncJob struct {
	mu      sync.Mutex
	running bool
}

func syncPrefixMatches(name, prefix string) bool {
	return name == prefix || strings.HasPrefix(name, prefix+" ") || strings.HasPrefix(name, prefix+"-")
}

type syncCatalog interface {
	ListSyncPlaylists(context.Context) ([]spotify.CatalogPlaylist, error)
	SyncPlaylistItems(context.Context, string) ([]spotify.SyncPlaylistItem, int, error)
	GetAlbum(context.Context, string) (spotify.CatalogAlbum, error)
	SyncArtistAlbums(context.Context, string, string) ([]spotify.CatalogAlbum, error)
}

// syncSources tells where the items of a snapshot came from. A source is
// "album:ID", "artist:ID" or "playlist:ID".
type syncSources struct {
	// Origin lists every source of an item, keyed by "type:ID".
	Origin map[string][]string
	// Missing sources are gone for certain: Spotify answered "not found", or a
	// chosen playlist is no longer in the account. Everything else (network,
	// rate limit, server error) fails the whole run.
	Missing []string
	// Name, Cover and Items describe each subscription that was queried.
	Name, Cover map[string]string
	Items       map[string][]string
}

func spotifyNotFound(e error) bool {
	var status *spotify.WebAPIStatusError
	return errors.As(e, &status) && status.StatusCode == http.StatusNotFound
}

// collectSmartSync accepts a snapshot only if every source answered.
func collectSmartSync(ctx context.Context, c syncCatalog, cfg store.SpotifySmartSyncConfig) ([]store.SpotifyContentItem, []store.SpotifySyncPlaylist, error) {
	items, reports, sources, e := collectSmartSyncSources(ctx, c, cfg)
	if e == nil && len(sources.Missing) > 0 {
		e = errors.New("source not available: " + strings.Join(sources.Missing, ", "))
	}
	if e != nil {
		return nil, nil, e
	}
	return items, reports, nil
}

func collectSmartSyncSources(ctx context.Context, c syncCatalog, cfg store.SpotifySmartSyncConfig, plans ...map[string]store.SpotifySubscription) ([]store.SpotifyContentItem, []store.SpotifySyncPlaylist, syncSources, error) {
	sources := syncSources{Origin: map[string][]string{}, Name: map[string]string{}, Cover: map[string]string{}, Items: map[string][]string{}}
	var plan map[string]store.SpotifySubscription
	if len(plans) > 0 {
		plan = plans[0]
	}
	describe := func(source, name string, images []spotify.CatalogImage) {
		if name != "" {
			sources.Name[source] = name
		}
		if cover := spotify.PreferredImage(images, 300); cover != "" {
			sources.Cover[source] = cover
		}
		if sources.Items[source] == nil {
			sources.Items[source] = []string{}
		}
	}
	target := func(source, row string) string {
		if own := plan[source].RowID; own != "" {
			return own
		}
		return row
	}
	fail := func(e error) ([]store.SpotifyContentItem, []store.SpotifySyncPlaylist, syncSources, error) {
		return nil, nil, syncSources{}, e
	}
	playlists, e := c.ListSyncPlaylists(ctx)
	if e != nil {
		return fail(e)
	}
	sort.SliceStable(playlists, func(i, j int) bool { return playlists[i].Name < playlists[j].Name })
	explicit := map[string]bool{}
	foundExplicit := map[string]bool{}
	for _, id := range strings.Fields(cfg.ExplicitIDs) {
		explicit[id] = true
	}
	items := []store.SpotifyContentItem{}
	reports := []store.SpotifySyncPlaylist{}
	seen := map[string]bool{}
	add := func(source, row, kind, id, name string, images []spotify.CatalogImage) {
		if id == "" || strings.TrimSpace(name) == "" || slices.Contains(plan[source].Hidden, kind+":"+id) {
			return
		}
		if !slices.Contains(sources.Items[source], kind+":"+id) {
			sources.Items[source] = append(sources.Items[source], kind+":"+id)
		}
		row = target(source, row)
		if key := kind + ":" + id; !slices.Contains(sources.Origin[key], source) {
			sources.Origin[key] = append(sources.Origin[key], source)
		}
		if seen[kind+":"+id] {
			return
		}
		seen[kind+":"+id] = true
		items = append(items, store.SpotifyContentItem{RowID: row, ProviderType: kind, ProviderID: id, ProviderURI: "spotify:" + kind + ":" + id, ProviderName: name, ArtworkURL: spotify.PreferredImage(images, 300)})
	}
	pins, e := store.ParseSmartSyncAlbumIDs(cfg.PinnedAlbums)
	if e != nil {
		return fail(e)
	}
	artists, e := store.ParseSmartSyncArtists(cfg.ArtistSubscriptions)
	if e != nil {
		return fail(e)
	}
	for _, id := range pins {
		if plan["album:"+id].Paused {
			continue
		}
		album, e := c.GetAlbum(ctx, id)
		if spotifyNotFound(e) {
			sources.Missing = append(sources.Missing, "album:"+id)
			continue
		}
		if e != nil {
			return fail(e)
		}
		if album.ID != id || strings.TrimSpace(album.Name) == "" {
			return fail(errors.New("pinned album unavailable"))
		}
		describe("album:"+id, album.Name, album.Images)
		add("album:"+id, cfg.RowID, "album", album.ID, album.Name, album.Images)
	}
	for _, artist := range artists {
		source := "artist:" + artist.ID
		if plan[source].Paused {
			continue
		}
		albums, e := c.SyncArtistAlbums(ctx, artist.ID, artist.Groups)
		if spotifyNotFound(e) {
			sources.Missing = append(sources.Missing, "artist:"+artist.ID)
			continue
		}
		if e != nil {
			return fail(e)
		}
		sort.SliceStable(albums, func(i, j int) bool {
			if albums[i].ReleaseDate != albums[j].ReleaseDate {
				return albums[i].ReleaseDate < albums[j].ReleaseDate
			}
			if albums[i].Name != albums[j].Name {
				return albums[i].Name < albums[j].Name
			}
			return albums[i].ID < albums[j].ID
		})
		describe(source, "", nil)
		for _, album := range albums { // newest last
			for _, by := range album.Artists {
				if by.ID == artist.ID {
					describe(source, by.Name, album.Images)
				}
			}
		}
		// Apply range to the release-ordered album list before exclusions.
		for i, album := range albums {
			if (artist.From > 0 && (i+1 < artist.From || i+1 > artist.To)) || artist.Excluded[album.ID] {
				continue
			}
			add("artist:"+artist.ID, cfg.RowID, "album", album.ID, album.Name, album.Images)
			if len(items) > 5000 {
				return fail(errors.New("too many discovered items"))
			}
		}
	}
	for _, p := range playlists {
		if explicit[p.ID] {
			foundExplicit[p.ID] = true
		}
		if !syncPrefixMatches(p.Name, cfg.Prefix) && !explicit[p.ID] {
			continue
		}
		if len(reports) >= 100 {
			return fail(errors.New("too many matching playlists"))
		}
		source := "prefix"
		if explicit[p.ID] {
			source = "playlist:" + p.ID
		}
		if plan[source].Paused {
			continue
		}
		tracks, n, e := c.SyncPlaylistItems(ctx, p.ID)
		if spotifyNotFound(e) {
			sources.Missing = append(sources.Missing, "playlist:"+p.ID)
			continue
		}
		if e != nil {
			return fail(e)
		}
		name := p.Name
		if runes := []rune(name); len(runes) > 80 {
			name = string(runes[:80])
		}
		reports = append(reports, store.SpotifySyncPlaylist{Name: name, Items: n})
		if source == "prefix" {
			describe(source, cfg.Prefix, nil)
		} else {
			describe(source, p.Name, p.Images)
		}
		row := syncDestination(p, cfg)
		if cfg.ImportAlbums {
			for _, track := range tracks {
				kind, id, title, images, err := syncPlaylistSelection(track, p)
				if err != nil {
					return fail(err)
				}
				dest := row
				desc := strings.ToLower(p.Description)
				if cfg.AudiobookRowID != "" && !strings.Contains(desc, "[mupibox:category=music]") && (kind == "show" || kind == "episode" || strings.Contains(desc, "[mupibox:episode-only]") || track.Album.AlbumType == "audiobook") {
					dest = cfg.AudiobookRowID
				}
				add(source, dest, kind, id, title, images)
			}
		} else {
			add(source, row, "playlist", p.ID, p.Name, p.Images)
		}
		if len(items) > 5000 {
			return fail(errors.New("too many discovered items"))
		}
	}
	for _, id := range strings.Fields(cfg.ExplicitIDs) {
		if !foundExplicit[id] {
			sources.Missing = append(sources.Missing, "playlist:"+id)
		}
	}
	return items, reports, sources, nil
}
func (a *API) startSpotifySmartSync() error {
	if !a.spotifyUseAllowed() {
		return spotify.ErrUseDisabled
	}
	if a.Store == nil || a.SpotifyWebAPI == nil || a.SpotifyAuth == nil || !a.SpotifyAuth.Connected() {
		return errors.New("connected Spotify account required")
	}
	cfg, e := a.Store.LoadSpotifySmartSync()
	if e != nil {
		return e
	}
	if !cfg.Enabled {
		return errors.New("Smart Sync disabled")
	}
	if e = cfg.Validate(); e != nil {
		return e
	}
	j := &a.smartSync
	j.mu.Lock()
	if j.running {
		j.mu.Unlock()
		return errors.New("Smart Sync already running")
	}
	st, e := a.Store.LoadSpotifySmartSyncState()
	if e != nil {
		j.mu.Unlock()
		return e
	}
	now := time.Now()
	last, _ := time.Parse(time.RFC3339, st.LastRun)
	retry, _ := time.Parse(time.RFC3339, st.RetryAt)
	if now.Sub(last) < time.Minute || now.Before(retry) {
		j.mu.Unlock()
		return errors.New("Smart Sync cooldown active")
	}
	j.running = true
	j.mu.Unlock()
	plan, e := a.Store.SpotifySubscriptions()
	if e != nil {
		j.mu.Lock()
		j.running = false
		j.mu.Unlock()
		return e
	}
	revision := syncSettingsRevision(cfg, plan)
	for key, sub := range plan {
		// A target row that no longer exists falls back to the common one.
		if sub.RowID != "" && !a.Store.SpotifyRowEnabled(sub.RowID) {
			sub.RowID = ""
			plan[key] = sub
		}
	}
	session := a.spotifyJobContext()
	a.runBackground(func(_ context.Context) {
		ctx := session
		defer func() { j.mu.Lock(); j.running = false; j.mu.Unlock() }()
		ctx, cancel := context.WithTimeout(spotify.WithBackground(ctx), 10*time.Minute)
		defer cancel()
		account, e := a.SpotifyWebAPI.SyncAccountID(ctx)
		var items []store.SpotifyContentItem
		var reports []store.SpotifySyncPlaylist
		var sources syncSources
		if e == nil {
			items, reports, sources, e = collectSmartSyncSources(ctx, a.SpotifyWebAPI, cfg, plan)
		}
		if e == nil {
			var after string
			after, e = a.SpotifyWebAPI.SyncAccountID(ctx)
			if e == nil && after != account {
				e = errors.New("Spotify account changed")
			}
		}
		result := store.SpotifySmartSyncState{LastRun: time.Now().UTC().Format(time.RFC3339), Status: "failed"}
		if e == nil && a.SpotifyAuth.Connected() && ctx.Err() == nil {
			result, e = a.applySmartSync(account, cfg, revision, items, reports, sources)
		}
		if rl, ok := spotify.IsRateLimited(e); ok {
			result.Status = "rate_limited"
			result.RetryAt = rl.Until.UTC().Format(time.RFC3339)
		}
		_ = a.Store.SaveSpotifySmartSyncState(result)
	})
	return nil
}

// applySmartSync writes a complete snapshot, unless a parent changed a setting
// while it was collected.
func (a *API) applySmartSync(account string, cfg store.SpotifySmartSyncConfig, revision string, items []store.SpotifyContentItem, reports []store.SpotifySyncPlaylist, sources syncSources) (store.SpotifySmartSyncState, error) {
	result := store.SpotifySmartSyncState{LastRun: time.Now().UTC().Format(time.RFC3339), Status: "failed"}
	// Held so that no setting changes between the check and the write.
	a.smartSync.mu.Lock()
	defer a.smartSync.mu.Unlock()
	current, e := a.Store.LoadSpotifySmartSync()
	if e != nil {
		return result, e
	}
	plan, e := a.Store.SpotifySubscriptions()
	if e != nil {
		return result, e
	}
	if syncSettingsRevision(current, plan) != revision {
		return store.SpotifySmartSyncState{Status: "changed", RetryAt: time.Now().Add(time.Minute).UTC().Format(time.RFC3339)}, nil
	}
	scope := syncAccountScope(account)
	// Take over what 1.1.3 imported, also if a setting was changed since.
	older := []store.SpotifySmartSyncConfig{cfg}
	if legacy, ok, e := a.Store.LegacySpotifySmartSync(); e != nil {
		return result, e
	} else if ok {
		older = append(older, legacy)
	}
	for _, v := range older {
		if e = a.Store.AdoptSpotifySyncScope(syncManifestScope(account, v), scope); e != nil {
			return result, e
		}
	}
	// Only subscriptions that still exist hold entries back. A paused one that
	// never ran is not known yet, so nothing is asked about in that case.
	keep := map[string]bool{}
	for _, key := range subscriptionIDs(cfg) {
		sub := plan[key]
		if !sub.Paused {
			continue
		}
		if sub.Updated == "" {
			keep["*"] = true
		}
		for _, id := range sub.Items {
			keep[id] = true
		}
	}
	owned, e := a.Store.SpotifySyncOwned()
	if e != nil {
		return result, e
	}
	// Nothing is removed by itself, also with the older prune_managed switch:
	// parents are asked.
	counts, e := a.Store.ReconcileSpotifySyncItemsKeeping(scope, false, items, keep, cfg.RowID, cfg.AudiobookRowID)
	if e != nil {
		return result, e
	}
	result.Added, result.Existing, result.Updated = counts.Added, counts.Existing, counts.Updated
	result.Removed, result.Conflicts, result.Orphans = counts.Removed, counts.Conflicts, counts.Orphans
	result.Missing, result.Playlists = sources.Missing, reports
	pins, _ := store.ParseSmartSyncAlbumIDs(cfg.PinnedAlbums)
	artists, _ := store.ParseSmartSyncArtists(cfg.ArtistSubscriptions)
	result.Subscriptions = len(pins) + len(artists)
	before := maps.Clone(plan) // the entries are replaced, never changed in place
	remembered := rememberSubscriptions(plan, sources, result.LastRun)
	for key := range remembered {
		if !slices.Contains(subscriptionIDs(cfg), key) {
			delete(remembered, key)
		}
	}
	if e = a.keepDropped(before, remembered, owned); e != nil {
		return result, e
	}
	if e = a.Store.SaveSpotifySubscriptions(remembered); e != nil {
		return result, e
	}
	result.Status = "completed"
	return result, nil
}

func (a *API) StartSpotifySmartSync() {
	if a.Store == nil {
		return
	}
	ctx := a.spotifyJobContext()
	a.runBackground(func(_ context.Context) {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !a.spotifyUseAllowed() {
					continue
				}
				cfg, e := a.Store.LoadSpotifySmartSync()
				if e != nil || !cfg.Enabled {
					continue
				}
				st, e := a.Store.LoadSpotifySmartSyncState()
				if e != nil {
					continue
				}
				last, _ := time.Parse(time.RFC3339, st.LastRun)
				if time.Since(last) >= time.Duration(cfg.IntervalMinutes)*time.Minute {
					_ = a.startSpotifySmartSync()
				}
			}
		}
	})
}
func (a *API) smartSyncStatus() map[string]any {
	cfg, _ := a.Store.LoadSpotifySmartSync()
	state, _ := a.Store.LoadSpotifySmartSyncState()
	a.smartSync.mu.Lock()
	running := a.smartSync.running
	a.smartSync.mu.Unlock()
	return map[string]any{"config": cfg, "revision": syncConfigRevision(cfg), "state": state, "running": running}
}
func (a *API) registerSpotifySmartSyncRoutes(mux *http.ServeMux) {
	a.registerSpotifySubscriptionRoutes(mux)
	mux.HandleFunc("GET /api/admin/spotify/smart-sync", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Store unavailable")
			return
		}
		jsonResponse(w, 200, a.smartSyncStatus())
	})
	mux.HandleFunc("PUT /api/admin/spotify/smart-sync", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Store unavailable")
			return
		}
		var cfg store.SpotifySmartSyncConfig
		if !haV1ParseLimit(w, r, &cfg, 64*1024) {
			return
		}
		a.smartSync.mu.Lock()
		defer a.smartSync.mu.Unlock()
		// A running sync notices the change and discards its result.
		if match := r.Header.Get("If-Match"); match != "" {
			current, e := a.Store.LoadSpotifySmartSync()
			if e != nil || match != syncConfigRevision(current) {
				haV1Error(w, 409, "stale", "Settings changed; reload")
				return
			}
		}
		if e := a.Store.KeepLegacySpotifySmartSync(); e != nil {
			haV1Error(w, 503, "unavailable", "Cannot save")
			return
		}
		if e := a.Store.SaveSpotifySmartSync(cfg); e != nil {
			haV1Error(w, 400, "invalid", "Invalid settings")
			return
		}
		jsonResponse(w, 200, cfg)
	})
	mux.HandleFunc("POST /api/admin/spotify/smart-sync/run", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		if e := a.startSpotifySmartSync(); e != nil {
			haV1Error(w, 409, "unavailable", e.Error())
			return
		}
		jsonResponse(w, 202, map[string]bool{"accepted": true})
	})
	mux.HandleFunc("GET /api/admin/spotify/smart-sync/conflicts", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Store unavailable")
			return
		}
		rows, e := a.Store.SpotifySyncConflicts()
		if e != nil {
			haV1Error(w, 503, "unavailable", "Conflict report unavailable")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		orphans, e := a.Store.SpotifySyncOrphans()
		if e != nil {
			haV1Error(w, 503, "unavailable", "Conflict report unavailable")
			return
		}
		jsonResponse(w, 200, map[string]any{"conflicts": rows, "orphans": orphans})
	})
	mux.HandleFunc("POST /api/admin/spotify/smart-sync/conflicts", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		if a.Store == nil || a.SpotifyWebAPI == nil || a.SpotifyAuth == nil || !a.SpotifyAuth.Connected() {
			haV1Error(w, 409, "unavailable", "Connected account required")
			return
		}
		var in struct {
			ID       string `json:"id"`
			Revision string `json:"revision"`
			Action   string `json:"action"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		a.smartSync.mu.Lock()
		defer a.smartSync.mu.Unlock()
		if a.smartSync.running {
			haV1Error(w, 409, "running", "Sync in progress")
			return
		}
		cfg, e := a.Store.LoadSpotifySmartSync()
		if e != nil || !cfg.Enabled {
			haV1Error(w, 409, "unavailable", "Smart Sync disabled")
			return
		}
		state, e := a.Store.LoadSpotifySmartSyncState()
		if e != nil || state.Status != "completed" {
			haV1Error(w, 409, "stale", "Complete a successful synchronization first")
			return
		}
		call, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		account, e := a.SpotifyWebAPI.SyncAccountID(call)
		if e != nil {
			haV1Error(w, 409, "unavailable", "Account identity unavailable")
			return
		}
		if in.Action == "keep" || in.Action == "remove" {
			e = a.Store.ResolveSpotifySyncOrphan(syncAccountScope(account), in.ID, in.Action)
		} else {
			e = a.Store.ResolveSpotifySyncConflict(syncAccountScope(account), in.ID, in.Revision, in.Action)
		}
		if e != nil {
			haV1Error(w, 409, "conflict", e.Error())
			return
		}
		jsonResponse(w, 200, map[string]bool{"saved": true})
	})

}

func syncDestination(p spotify.CatalogPlaylist, cfg store.SpotifySmartSyncConfig) string {
	if cfg.AudiobookRowID == "" {
		return cfg.RowID
	}
	desc := strings.ToLower(p.Description)
	if strings.Contains(desc, "[mupibox:category=music]") {
		return cfg.RowID
	}
	if strings.Contains(desc, "[mupibox:category=audiobook]") {
		return cfg.AudiobookRowID
	}
	suffix := strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(p.Name, cfg.Prefix), "- ")))
	switch suffix {
	case "hörspiele", "hörbücher", "hoerspiele", "hoerbuecher", "hörbuch", "hoerbuch", "audio", "audiobooks", "audio drama", "hoerspiel":
		return cfg.AudiobookRowID
	}
	return cfg.RowID
}

// syncAccountScope keeps imported entries managed whatever the subscriptions
// are. A different account starts its own history.
func syncAccountScope(account string) string {
	sum := sha256.Sum256([]byte("account\x00" + account))
	return hex.EncodeToString(sum[:])
}

// syncManifestScope is the scope up to 1.1.3, needed to take over its history.
func syncManifestScope(account string, cfg store.SpotifySmartSyncConfig) string {
	cfg.Enabled = false
	cfg.PruneManaged = false
	cfg.IntervalMinutes = 0
	raw, _ := json.Marshal(cfg)
	sum := sha256.Sum256(append([]byte(account+"\x00"), raw...))
	return hex.EncodeToString(sum[:])
}

// Episode-only imports individual tracks/episodes, while the default
// promotes podcast episodes to a show and songs to their album.
// Compilations stay whole albums (NG has one library identity per album).
func syncPlaylistSelection(t spotify.SyncPlaylistItem, p spotify.CatalogPlaylist) (kind, id, name string, images []spotify.CatalogImage, err error) {
	switch {
	case strings.Contains(strings.ToLower(p.Description), "[mupibox:episode-only]"):
		kind = t.Type
		id = t.ID
		name = t.Name
		images = t.Images
		if len(images) == 0 {
			if kind == "episode" {
				images = t.Show.Images
			} else {
				images = t.Album.Images
			}
		}
	case t.Type == "episode":
		kind = "show"
		id = t.Show.ID
		name = t.Show.Name
		images = t.Show.Images
	default:
		kind = "album"
		id = t.Album.ID
		name = t.Album.Name
		images = t.Album.Images
	}
	if (kind != "track" && kind != "episode" && kind != "album" && kind != "show") || id == "" || strings.TrimSpace(name) == "" {
		err = errors.New("incomplete Spotify playlist media identity")
	}
	return
}
