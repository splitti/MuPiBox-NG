package server

// Media search in provider catalogues, beyond the user's own collection.
// Every provider is one mediaCatalog. The display asks for each approved
// catalogue separately, so results arrive one after the other and a slow or
// failing provider never delays the others.
import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"mupibox/internal/providers/spotify"
)

const (
	mediaCatalogMinQuery    = 3
	mediaCatalogMaxQuery    = 120
	mediaCatalogMaxItems    = 60
	mediaCatalogParallel    = 2
	mediaCatalogTimeout     = 10 * time.Second
	mediaCatalogCacheTTL    = 10 * time.Minute
	mediaCatalogCacheMax    = 32
	mediaCatalogRetryPause  = 10 * time.Second
	mediaCatalogMaxCooldown = time.Hour
)

var (
	errMediaCatalogUnknown   = errors.New("unknown catalogue")
	errMediaCatalogLocked    = errors.New("catalogue not approved for this profile")
	errMediaCatalogSetup     = errors.New("catalogue is not set up")
	errMediaCatalogCooldown  = errors.New("catalogue is paused after an error")
	errMediaCatalogAbandoned = errors.New("nobody waits for this search any more")
)

// mediaCatalog describes one searchable provider. Search must respect ctx and
// use only the provider's official search interface.
type mediaCatalog struct {
	ID string
	// Provider is the name parental controls know the provider by.
	Provider string
	// Ready reports whether the provider is switched on and set up. It must
	// not use the network.
	Ready  func() bool
	Search func(ctx context.Context, query string) ([]ProviderContentItem, error)
}

type mediaCatalogEntry struct {
	items []ProviderContentItem
	until time.Time
}

// mediaCatalogState keeps results in memory only: what a child typed is never
// written to the database or the log.
type mediaCatalogState struct {
	mu       sync.Mutex
	slots    chan struct{}
	cache    map[string]mediaCatalogEntry
	cooldown map[string]time.Time
	stations map[string]radioSearchItem
}

func (a *API) mediaCatalogs() []mediaCatalog {
	catalogs := []mediaCatalog{
		{ID: "spotify", Provider: "spotify", Ready: func() bool { return a.spotifyReady() == nil }, Search: a.searchSpotifyCatalogue},
		{ID: "radio", Provider: "radio", Ready: func() bool { return a.Player != nil }, Search: a.searchRadioCatalogue},
		{ID: "podcast", Provider: "podcast", Ready: func() bool { return true }, Search: a.searchPodcastCatalogue},
		{ID: "ard-sounds", Provider: "ard-sounds", Ready: func() bool { return true }, Search: a.searchARDCatalogue},
	}
	catalogs = append(catalogs,
		mediaCatalog{ID: "jellyfin", Provider: "jellyfin", Ready: func() bool { return a.externalCatalogReady("jellyfin") }, Search: a.searchJellyfinCatalogue},
		mediaCatalog{ID: "music-assistant", Provider: "music-assistant", Ready: func() bool { return a.externalCatalogReady("music-assistant") }, Search: a.searchMusicAssistantCatalogue})
	catalogs = append(catalogs, mediaCatalog{ID: absProvider, Provider: absProvider, Ready: a.audiobookshelfCatalogReady, Search: a.searchAudiobookshelfCatalogue})
	// Only builds with an approved TIDAL player can use its results.
	if a.tidalPlayerReady() {
		catalogs = append(catalogs, mediaCatalog{ID: "tidal", Provider: "tidal", Ready: a.tidalPlayerReady, Search: a.searchTIDALCatalogue})
	}
	return catalogs
}

// approvedMediaCatalogs lists the catalogues parents approved for the active
// profile. A profile limited to selected Spotify items never searches Spotify.
func (a *API) approvedMediaCatalogs() ([]mediaCatalog, error) {
	out := []mediaCatalog{}
	if a.Store == nil {
		return out, nil
	}
	settings, err := a.currentSettings()
	if err != nil {
		return nil, err
	}
	if !settings.ContentDisplay.SearchEnabled {
		return out, nil
	}
	runtime := a.parentalRuntimeSnapshot()
	profileID := ""
	profile, active := runtime.CurrentProfile()
	if active {
		profileID = runtime.ActiveProfile
	}
	approved, err := a.Store.LoadMediaSearchCatalogs(profileID)
	if err != nil {
		return nil, err
	}
	parental := a.parentalSettings()
	for _, catalog := range a.mediaCatalogs() {
		if !slices.Contains(approved, catalog.ID) || parentalProviderBlocked(parental, catalog.Provider) {
			continue
		}
		if active && profile.SpotifyRestricted && catalog.Provider == "spotify" {
			continue
		}
		out = append(out, catalog)
	}
	return out, nil
}

func (a *API) searchMediaCatalog(ctx context.Context, id, query string) ([]ProviderContentItem, error) {
	approved, err := a.approvedMediaCatalogs()
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(approved, func(c mediaCatalog) bool { return c.ID == id })
	if index < 0 {
		if !slices.ContainsFunc(a.mediaCatalogs(), func(c mediaCatalog) bool { return c.ID == id }) {
			return nil, errMediaCatalogUnknown
		}
		return nil, errMediaCatalogLocked
	}
	catalog := approved[index]
	if err := a.parentalPlaybackAllowed(catalog.Provider); err != nil {
		return nil, err
	}
	if !catalog.Ready() {
		return nil, errMediaCatalogSetup
	}
	state := &a.mediaCatalogState
	key := id + "\x00" + normalizeMediaSearch(query)
	now := time.Now()
	state.mu.Lock()
	if entry, ok := state.cache[key]; ok && now.Before(entry.until) {
		state.mu.Unlock()
		return slices.Clone(entry.items), nil
	}
	if now.Before(state.cooldown[id]) {
		state.mu.Unlock()
		return nil, errMediaCatalogCooldown
	}
	if state.slots == nil {
		state.slots = make(chan struct{}, mediaCatalogParallel)
	}
	slots := state.slots
	state.mu.Unlock()

	caller := ctx
	ctx, cancel := context.WithTimeout(ctx, mediaCatalogTimeout)
	defer cancel()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		if caller.Err() != nil {
			return nil, errMediaCatalogAbandoned
		}
		return nil, ctx.Err()
	}
	items, err := catalog.Search(ctx, query)
	if err != nil {
		// A newer query replaced this one: that says nothing about the provider.
		if caller.Err() != nil {
			return nil, errMediaCatalogAbandoned
		}
		pause := mediaCatalogRetryPause
		if limited, ok := spotify.IsRateLimited(err); ok {
			pause = min(max(pause, limited.RetryAfter()), mediaCatalogMaxCooldown)
		}
		state.mu.Lock()
		if state.cooldown == nil {
			state.cooldown = map[string]time.Time{}
		}
		state.cooldown[id] = time.Now().Add(pause)
		state.mu.Unlock()
		return nil, err
	}
	if len(items) > mediaCatalogMaxItems {
		items = items[:mediaCatalogMaxItems]
	}
	for i := range items {
		finishSearchItem(&items[i])
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	delete(state.cooldown, id)
	if state.cache == nil {
		state.cache = map[string]mediaCatalogEntry{}
	}
	for len(state.cache) >= mediaCatalogCacheMax {
		oldest := ""
		for k, entry := range state.cache {
			if oldest == "" || entry.until.Before(state.cache[oldest].until) {
				oldest = k
			}
		}
		delete(state.cache, oldest)
	}
	state.cache[key] = mediaCatalogEntry{items: items, until: time.Now().Add(mediaCatalogCacheTTL)}
	return slices.Clone(items), nil
}

// finishSearchItem adds the two keys the display merges hits by: SearchKey is
// the same medium at the same provider, GroupKey the same work at several
// providers.
func finishSearchItem(item *ProviderContentItem) {
	item.SearchKey = mediaSearchKey(*item)
	item.GroupKey = mediaGroupKey(*item)
}

// mediaGroupKey is empty unless two hits with the same key are certainly the
// same work: an artist by name, an album, track, audiobook or show only
// together with its author. Playlists, folders and stations never qualify.
func mediaGroupKey(item ProviderContentItem) string {
	kind := item.ProviderType
	for _, prefix := range []string{"spotify-", "local-metadata-", "podcast-", "ard-sounds-"} {
		kind = strings.TrimPrefix(kind, prefix)
	}
	switch kind {
	case "show", "feed", "podcast":
		kind = "show"
	case "audiobook", "book":
		kind = "audiobook"
	case "artist", "album", "track":
	default:
		return ""
	}
	title, creator := searchGroupText(item.DisplayName), searchGroupText(item.Creator)
	if title == "" || (creator == "" && kind != "artist") {
		return ""
	}
	if kind == "artist" {
		creator = ""
	}
	return kind + "|" + title + "|" + creator
}

// searchGroupText ignores case, accents, punctuation and spacing, nothing
// else: "Folge 1" and "Folge 10" or a live edition stay different works.
func searchGroupText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '?' || r == '!' || r == '+' {
			return r
		}
		return -1
	}, normalizeMediaSearch(s))
}

func (a *API) searchSpotifyCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	result, err := a.SpotifyWebAPI.SearchCatalog(ctx, query, 10)
	if err != nil {
		return nil, err
	}
	items := []ProviderContentItem{}
	add := func(kind, id, uri, name, creator, cover, date string) {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(name) == "" {
			return
		}
		if uri == "" {
			uri = "spotify:" + kind + ":" + id
		}
		item := contentFromSpotifyChild(ContentBrowseTarget{Provider: "spotify"}, spotifyChild{
			ProviderType: kind, ProviderID: id, ProviderURI: uri, Name: name, Subtitle: creator,
			Cover: cover, ReleaseDate: date, Capabilities: CapabilitiesForKind("spotify-" + kind),
		})
		item.Creator = creator
		items = append(items, item)
	}
	for _, v := range result.Artists {
		add("artist", v.ID, v.URI, v.Name, "", spotify.PreferredImage(v.Images, 300), "")
	}
	for _, v := range result.Albums {
		names := []string{}
		for _, artist := range v.Artists {
			if name := strings.TrimSpace(artist.Name); name != "" {
				names = append(names, name)
			}
		}
		add("album", v.ID, v.URI, v.Name, strings.Join(names, ", "), spotify.PreferredImage(v.Images, 300), v.ReleaseDate)
	}
	for _, v := range result.Playlists {
		add("playlist", v.ID, v.URI, v.Name, "", spotify.PreferredImage(v.Images, 300), "")
	}
	for _, v := range result.Shows {
		add("show", v.ID, v.URI, v.Name, strings.TrimSpace(v.Publisher), spotify.PreferredImage(v.Images, 300), "")
	}
	return items, nil
}

func mediaCatalogProblem(w http.ResponseWriter, id string, err error) {
	code, status := "unavailable", http.StatusBadGateway
	_, limited := spotify.IsRateLimited(err)
	switch {
	case errors.Is(err, errMediaCatalogAbandoned):
		return // nobody is waiting for the answer any more
	case errors.Is(err, errMediaCatalogUnknown):
		code, status = "unknown", http.StatusNotFound
	case errors.Is(err, errMediaCatalogLocked):
		code, status = "not_approved", http.StatusForbidden
	case errors.Is(err, errParentalPlaybackLocked):
		code, status = "locked", http.StatusForbidden
	case errors.Is(err, errMediaCatalogSetup):
		code, status = "setup", http.StatusConflict
	case limited, errors.Is(err, errMediaCatalogCooldown):
		code, status = "busy", http.StatusTooManyRequests
	case errors.Is(err, context.DeadlineExceeded):
		code, status = "timeout", http.StatusGatewayTimeout
	default:
		// Provider errors can quote the request address and with it the query.
		log.Printf("media search: catalogue %s failed (%T)", id, err)
	}
	jsonResponse(w, status, map[string]any{"error": "catalog:" + code, "code": code})
}

func (a *API) serveMediaCatalogSearch(w http.ResponseWriter, r *http.Request, id, query string) {
	if n := utf8.RuneCountInString(query); n < mediaCatalogMinQuery || n > mediaCatalogMaxQuery {
		problem(w, http.StatusBadRequest, errors.New("catalogue search needs "+strconv.Itoa(mediaCatalogMinQuery)+" to "+strconv.Itoa(mediaCatalogMaxQuery)+" characters"))
		return
	}
	items, err := a.searchMediaCatalog(r.Context(), id, query)
	if err != nil {
		mediaCatalogProblem(w, id, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limited": false, "scope": "catalog", "catalog": id})
}

type mediaCatalogProfileView struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Catalogs []string `json:"catalogs"`
}

func (a *API) registerMediaCatalogRoutes(mux *http.ServeMux) {
	// For the display: only what may be asked right now, never why another
	// catalogue is missing.
	mux.HandleFunc("GET /api/library/search/catalogs", func(w http.ResponseWriter, r *http.Request) {
		approved, err := a.approvedMediaCatalogs()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		ids := []string{}
		for _, catalog := range approved {
			if catalog.Ready() {
				ids = append(ids, catalog.ID)
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, map[string]any{"catalogs": ids, "min_query": mediaCatalogMinQuery})
	})
	mux.HandleFunc("GET /api/admin/media-search/catalogs", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		type catalogView struct {
			ID    string `json:"id"`
			Ready bool   `json:"ready"`
		}
		catalogs := []catalogView{}
		for _, catalog := range a.mediaCatalogs() {
			catalogs = append(catalogs, catalogView{ID: catalog.ID, Ready: catalog.Ready()})
		}
		runtime := a.parentalRuntimeSnapshot()
		profiles := []mediaCatalogProfileView{{}}
		for id, profile := range runtime.Profiles {
			profiles = append(profiles, mediaCatalogProfileView{ID: id, Name: profile.Name})
		}
		slices.SortFunc(profiles[1:], func(x, y mediaCatalogProfileView) int {
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
		for i := range profiles {
			approved, err := a.Store.LoadMediaSearchCatalogs(profiles[i].ID)
			if err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
			profiles[i].Catalogs = approved
		}
		jsonResponse(w, http.StatusOK, map[string]any{"catalogs": catalogs, "profiles": profiles})
	})
	mux.HandleFunc("PUT /api/admin/media-search/catalogs", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var in struct {
			Profile  string   `json:"profile"`
			Catalogs []string `json:"catalogs"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		for _, id := range in.Catalogs {
			if !slices.ContainsFunc(a.mediaCatalogs(), func(c mediaCatalog) bool { return c.ID == id }) {
				problem(w, http.StatusBadRequest, fmt.Errorf("unknown catalogue %q", id))
				return
			}
		}
		// The runtime lock keeps a profile from being deleted in between.
		a.parentalRuntimeMu.Lock()
		defer a.parentalRuntimeMu.Unlock()
		if in.Profile != "" {
			if _, ok := a.loadParentalRuntimeLocked().Profiles[in.Profile]; !ok {
				problem(w, http.StatusNotFound, errors.New("unknown profile"))
				return
			}
		}
		if err := a.Store.SaveMediaSearchCatalogs(in.Profile, in.Catalogs); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true})
	})
}
