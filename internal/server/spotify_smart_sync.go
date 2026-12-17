package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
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

func collectSmartSync(ctx context.Context, c syncCatalog, cfg store.SpotifySmartSyncConfig) ([]store.SpotifyContentItem, []store.SpotifySyncPlaylist, error) {
	playlists, e := c.ListSyncPlaylists(ctx)
	if e != nil {
		return nil, nil, e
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
	add := func(row, kind, id, name string, images []spotify.CatalogImage) {
		if id == "" || strings.TrimSpace(name) == "" || seen[kind+":"+id] {
			return
		}
		seen[kind+":"+id] = true
		items = append(items, store.SpotifyContentItem{RowID: row, ProviderType: kind, ProviderID: id, ProviderURI: "spotify:" + kind + ":" + id, ProviderName: name, ArtworkURL: spotify.PreferredImage(images, 300)})
	}
	pins, e := store.ParseSmartSyncAlbumIDs(cfg.PinnedAlbums)
	if e != nil {
		return nil, nil, e
	}
	artists, e := store.ParseSmartSyncArtists(cfg.ArtistSubscriptions)
	if e != nil {
		return nil, nil, e
	}
	for _, id := range pins {
		album, e := c.GetAlbum(ctx, id)
		if e != nil {
			return nil, nil, e
		}
		if album.ID != id || strings.TrimSpace(album.Name) == "" {
			return nil, nil, errors.New("pinned album unavailable")
		}
		add(cfg.RowID, "album", album.ID, album.Name, album.Images)
	}
	for _, artist := range artists {
		albums, e := c.SyncArtistAlbums(ctx, artist.ID, artist.Groups)
		if e != nil {
			return nil, nil, e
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
		// Apply range to the release-ordered album list before exclusions.
		for i, album := range albums {
			if (artist.From > 0 && (i+1 < artist.From || i+1 > artist.To)) || artist.Excluded[album.ID] {
				continue
			}
			add(cfg.RowID, "album", album.ID, album.Name, album.Images)
			if len(items) > 5000 {
				return nil, nil, errors.New("too many discovered items")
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
			return nil, nil, errors.New("too many matching playlists")
		}
		tracks, n, e := c.SyncPlaylistItems(ctx, p.ID)
		if e != nil {
			return nil, nil, e
		}
		name := p.Name
		if runes := []rune(name); len(runes) > 80 {
			name = string(runes[:80])
		}
		reports = append(reports, store.SpotifySyncPlaylist{Name: name, Items: n})
		row := syncDestination(p, cfg)
		if cfg.ImportAlbums {
			for _, track := range tracks {
				kind, id, title, images, err := syncPlaylistSelection(track, p)
				if err != nil {
					return nil, nil, err
				}
				dest := row
				desc := strings.ToLower(p.Description)
				if cfg.AudiobookRowID != "" && !strings.Contains(desc, "[mupibox:category=music]") && (kind == "show" || kind == "episode" || strings.Contains(desc, "[mupibox:episode-only]") || track.Album.AlbumType == "audiobook") {
					dest = cfg.AudiobookRowID
				}
				add(dest, kind, id, title, images)
			}
		} else {
			add(row, "playlist", p.ID, p.Name, p.Images)
		}
		if len(items) > 5000 {
			return nil, nil, errors.New("too many discovered items")
		}
	}
	if len(foundExplicit) != len(explicit) {
		return nil, nil, errors.New("explicit playlist not accessible")
	}
	return items, reports, nil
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
	session := a.spotifyJobContext()
	a.runBackground(func(_ context.Context) {
		ctx := session
		defer func() { j.mu.Lock(); j.running = false; j.mu.Unlock() }()
		ctx, cancel := context.WithTimeout(spotify.WithBackground(ctx), 10*time.Minute)
		defer cancel()
		account, e := a.SpotifyWebAPI.SyncAccountID(ctx)
		var items []store.SpotifyContentItem
		var reports []store.SpotifySyncPlaylist
		if e == nil {
			items, reports, e = collectSmartSync(ctx, a.SpotifyWebAPI, cfg)
		}
		if e == nil {
			var after string
			after, e = a.SpotifyWebAPI.SyncAccountID(ctx)
			if e == nil && after != account {
				e = errors.New("Spotify account changed")
			}
		}
		result := store.SpotifySmartSyncState{LastRun: time.Now().UTC().Format(time.RFC3339), Status: "failed"}
		if e == nil {
			current, loadErr := a.Store.LoadSpotifySmartSync()
			if loadErr == nil && current == cfg && a.SpotifyAuth.Connected() && ctx.Err() == nil {
				counts, applyErr := a.Store.ReconcileSpotifySyncItems(syncManifestScope(account, cfg), cfg.PruneManaged && (len(reports) > 0 || len(items) > 0), items, cfg.RowID, cfg.AudiobookRowID)
				e = applyErr
				if e == nil {
					result.Added = counts.Added
					result.Existing = counts.Existing
					result.Updated = counts.Updated
					result.Removed = counts.Removed
					result.Conflicts = counts.Conflicts
				}
				if e == nil {
					result.Status = "completed"
					result.Playlists = reports
					pins, _ := store.ParseSmartSyncAlbumIDs(cfg.PinnedAlbums)
					artists, _ := store.ParseSmartSyncArtists(cfg.ArtistSubscriptions)
					result.Subscriptions = len(pins) + len(artists)
				}
			}
		}
		if rl, ok := spotify.IsRateLimited(e); ok {
			result.Status = "rate_limited"
			result.RetryAt = rl.Until.UTC().Format(time.RFC3339)
		}
		_ = a.Store.SaveSpotifySmartSyncState(result)
	})
	return nil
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
	return map[string]any{"config": cfg, "state": state, "running": running}
}
func (a *API) registerSpotifySmartSyncRoutes(mux *http.ServeMux) {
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
		if a.smartSync.running {
			haV1Error(w, 409, "running", "Sync in progress")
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
		jsonResponse(w, 200, map[string]any{"conflicts": rows})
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
		if e = a.Store.ResolveSpotifySyncConflict(syncManifestScope(account, cfg), in.ID, in.Revision, in.Action); e != nil {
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
