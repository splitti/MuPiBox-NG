package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mupibox/internal/core"
	"mupibox/internal/store"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"
)

var errTileLimit = errors.New("parental control: media tile limit reached")

const maxTileBudgets = 64

func tileQuotaKey(kind, ref string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + ref))
	return hex.EncodeToString(sum[:12])
}
func tileChoice(item HomeItem) (store.TileBudget, bool) {
	normalizeHomeItemTargets(&item)
	rule := store.TileBudget{Title: item.Title}
	if t := item.BrowseTarget; t != nil {
		switch t.Provider {
		case "local-library":
			if t.Type == "folder" {
				rule.Kind, rule.Ref = "local-path", t.Path
				return rule, true
			}
		case "nas-library":
			if t.Type == "folder" {
				rule.Kind, rule.Ref = "nas-path", t.ID
				return rule, rule.Ref != ""
			}
		case "podcast":
			if t.Type == "feed" {
				rule.Kind, rule.Ref = "podcast-context", t.ID
				return rule, rule.Ref != ""
			}
		case "ard-sounds":
			if t.Type == "show" {
				rule.Kind, rule.Ref = "ard-context", t.ID
				return rule, rule.Ref != ""
			}
		case "spotify":
			if t.Type == "show" || t.Type == "artist" {
				rule.Kind, rule.Ref = "spotify", firstText(t.URI, "spotify:"+t.Type+":"+t.ID)
				return rule, rule.Ref != ""
			}
		case "music-assistant":
			if maContextQuotaType(t.Type) {
				rule.Kind, rule.Ref = "ma-context", t.URI
				return rule, rule.Ref != ""
			}
		case "tidal":
			if t.Type == "playlist" || t.Type == "album" {
				rule.Kind, rule.Ref = "tidal-context", t.ID
				return rule, rule.Ref != ""
			}
		}
	}
	if t := item.PlaybackTarget; t != nil {
		switch t.Type {
		case "local-folder", "local-playlist":
			rule.Kind, rule.Ref = "folder", t.ID
		case "radio-station":
			rule.Kind, rule.Ref = "radio", t.ID
		case "audible-book":
			rule.Kind, rule.Ref = "audible", t.ID
		case "ard-sounds-episode":
			rule.Kind, rule.Ref = "ard-track", t.ID
		case "podcast-feed":
			rule.Kind, rule.Ref = "podcast-context", t.ID
		case "spotify-album", "spotify-playlist", "spotify-show", "spotify-track", "spotify-episode", "spotify-artist":
			if uri, ok := spotifyURIForTarget(*t); ok {
				rule.Kind, rule.Ref = "spotify", uri
			}
		default:
			if t.Provider == "music-assistant" && maContextQuotaType(t.Type) {
				rule.Kind, rule.Ref = "ma-context", t.URI
			} else if t.Provider == "music-assistant" && t.Type == "track" {
				rule.Kind, rule.Ref = "ma-track", t.URI
			} else if t.Provider == "tidal" && t.Type == "track" {
				rule.Kind, rule.Ref = "tidal-track", t.ID
			}
		}
	}
	return rule, rule.Kind != "" && rule.Ref != ""
}
func addTileKey(keys map[string]bool, kind, ref string) {
	if ref != "" || kind == "local-path" {
		keys[tileQuotaKey(kind, ref)] = true
	}
}
func (a *API) folderTileKeys(keys map[string]bool, id string) {
	if id == "" {
		return
	}
	addTileKey(keys, "folder", id)
	lib := a.librarySnapshot()
	if lib == nil {
		return
	}
	f, ok := lib.Folder(id)
	if !ok {
		return
	}
	rel := strings.Trim(strings.TrimPrefix(f.Relative, "./"), "/")
	if mount, root, e := store.ParseNASSourceRef(f.Source); e == nil {
		rel = strings.Trim(path.Join(root, rel), "/")
		if rel == "." {
			rel = ""
		}
		for {
			ref, e := store.NASSourceRef(mount, rel)
			if e == nil {
				addTileKey(keys, "nas-path", ref)
			}
			if rel == "" {
				break
			}
			rel = path.Dir(rel)
			if rel == "." {
				rel = ""
			}
		}
	} else if f.Source == "" || f.Source == "local" || f.Source == "local-library" {
		if rel == "." {
			rel = ""
		}
		for {
			addTileKey(keys, "local-path", rel)
			if rel == "" {
				break
			}
			rel = path.Dir(rel)
			if rel == "." {
				rel = ""
			}
		}
	}
}
func (a *API) mediaTileKeys(provider, contextID, trackID string) map[string]bool {
	keys := map[string]bool{}
	switch provider {
	case "", "local", "nas", "usb", "local-library", "nas-library", usbProvider:
		a.folderTileKeys(keys, contextID)
	case "radio":
		addTileKey(keys, "radio", trackID)
	case "podcast":
		addTileKey(keys, "podcast-context", contextID)
	case "ard-sounds":
		addTileKey(keys, "ard-context", contextID)
		addTileKey(keys, "ard-track", trackID)
	case "audible":
		addTileKey(keys, "audible", trackID)
		addTileKey(keys, "audible", contextID)
	case "tidal":
		addTileKey(keys, "tidal-track", trackID)
		addTileKey(keys, "tidal-context", contextID)
	case "spotify":
		addTileKey(keys, "spotify", contextID)
		addTileKey(keys, "spotify", trackID)
		a.addSpotifyArtistTileKeys(keys, contextID, trackID)
	case "music-assistant":
		addTileKey(keys, "ma-context", contextID)
		addTileKey(keys, "ma-context", trackID)
		addTileKey(keys, "ma-track", trackID)
	}
	return keys
}
func (a *API) targetTileKeys(t PlaybackTarget) map[string]bool {
	if t.Resume != nil {
		return a.mediaTileKeys(t.Resume.Provider, t.Resume.ContextID, t.Resume.MediaID)
	}
	if uri, ok := spotifyURIForTarget(t); ok {
		return a.mediaTileKeys("spotify", firstText(t.ContextURI, uri), uri)
	}
	switch t.Type {
	case "local-folder", "local-track", "local-playlist":
		return a.mediaTileKeys("local", t.ID, "")
	case "radio-station":
		return a.mediaTileKeys("radio", "", t.ID)
	case "podcast-feed":
		return a.mediaTileKeys("podcast", t.ID, "")
	case "podcast-episode":
		return a.mediaTileKeys("podcast", t.ContextURI, t.ID)
	case "ard-sounds-show":
		return a.mediaTileKeys("ard-sounds", t.ID, "")
	case "ard-sounds-episode":
		return a.mediaTileKeys("ard-sounds", t.ContextURI, t.ID)
	case "audible-book":
		return a.mediaTileKeys("audible", t.ID, t.ID)
	}
	if t.Provider == "music-assistant" {
		return a.mediaTileKeys("music-assistant", t.ContextURI, t.URI)
	}
	if t.Provider == "tidal" {
		if t.Type == "track" {
			kind, contextID, _ := strings.Cut(t.ContextURI, ":")
			if kind != "playlist" && kind != "album" {
				contextID = ""
			}
			return a.mediaTileKeys("tidal", contextID, t.ID)
		}
		if t.Type == "playlist" || t.Type == "album" {
			return a.mediaTileKeys("tidal", t.ID, "")
		}
	}
	return nil
}
func (a *API) localTileKeys() (map[string]bool, string, uint64) {
	if a.Player == nil {
		return nil, "", 0
	}
	state, folder, provider, track, session := a.Player.MediaIdentity()
	if state != "playing" && state != "paused" {
		return nil, state, session
	}
	return a.mediaTileKeys(provider, folder, track), state, session
}
func (a *API) spotifyTileKeys() (map[string]bool, bool) {
	if a.Spotify == nil {
		return nil, false
	}
	st := a.Spotify.Status()
	if !st.Connected || st.Stopped || st.Track == nil || st.ExternallyOriginated() || st.PlayOrigin == "" {
		return nil, false
	}
	keys := map[string]bool{}
	addTileKey(keys, "spotify", st.ContextURI)
	addTileKey(keys, "spotify", st.Track.URI)
	addTileKey(keys, "spotify", st.Track.AlbumURI)
	a.addSpotifyArtistTileKeys(keys, firstText(st.Track.AlbumURI, st.ContextURI), st.Track.URI)
	return keys, st.Playing()
}

// Exact provider URI only. Titles and artist names are not identities.
func (a *API) maTileKeys() (map[string]bool, bool) {
	state, player, active := a.sendspinPlaybackSnapshot()
	if !active {
		return nil, false
	}
	media, _ := player["current_media"].(map[string]any)
	uri := maText(media["uri"])
	if uri == "" {
		return nil, false
	}
	keys := a.mediaTileKeys("music-assistant", "", uri)
	a.maContextTileKeys(keys, player, state)
	return keys, state == "playing"
}
func tileToday(b store.TileBudget, day string) store.TileBudget {
	if b.Day != day {
		b.Day = day
		b.Used = 0
		b.Extension = 0
		b.Free = false
		b.WarnedFor = 0
	}
	return b
}
func tileBlocked(b store.TileBudget, day string) bool {
	b = tileToday(b, day)
	return b.Minutes > 0 && !b.Free && b.Used >= int64(b.Minutes+b.Extension)*60
}

// Effective remaining seconds per tile: use the strictest applicable
// non-free quota. A temporary general release hides the countdown.
func effectiveTileRemaining(r store.ParentalRuntimeState, now time.Time) map[string]int64 {
	out := map[string]int64{}
	if _, override := parentalTimeAfter(r.AllowUntil, now); override {
		return out
	}
	day := parentalDayKey(now)
	add := func(budgets map[string]store.TileBudget) {
		for id, b := range budgets {
			b = tileToday(b, day)
			if b.Minutes <= 0 || b.Free {
				continue
			}
			left := max(0, int64(b.Minutes+b.Extension)*60-b.Used)
			if previous, ok := out[id]; !ok || left < previous {
				out[id] = left
			}
		}
	}
	add(r.Tiles)
	if p, ok := r.CurrentProfile(); ok {
		add(p.Tiles)
	}
	return out
}
func collectTileWarnings(budgets map[string]store.TileBudget, keys map[string]bool, day string) bool {
	warn := false
	for id := range keys {
		b, ok := budgets[id]
		if !ok {
			continue
		}
		b = tileToday(b, day)
		limit := b.Minutes + b.Extension
		left := int64(limit)*60 - b.Used
		if b.Minutes > 0 && !b.Free && left > 0 && left <= 60 && b.WarnedFor != limit {
			b.WarnedFor = limit
			budgets[id] = b
			warn = true
		}
	}
	return warn
}
func tileKeysBlocked(r store.ParentalRuntimeState, keys map[string]bool, now time.Time) bool {
	if _, override := parentalTimeAfter(r.AllowUntil, now); override {
		return false
	}
	day := parentalDayKey(now)
	for id := range keys {
		if tileBlocked(r.Tiles[id], day) {
			return true
		}
	}
	if p, ok := r.CurrentProfile(); ok {
		for id := range keys {
			if tileBlocked(p.Tiles[id], day) {
				return true
			}
		}
	}
	return false
}
func hasTileBudgets(r store.ParentalRuntimeState) bool {
	if len(r.Tiles) > 0 {
		return true
	}
	p, ok := r.CurrentProfile()
	return ok && len(p.Tiles) > 0
}
func (a *API) checkTileKeys(keys map[string]bool, now time.Time) error {
	if len(keys) == 0 || !a.parentalSettings().Enabled {
		return nil
	}
	if tileKeysBlocked(a.parentalRuntimeSnapshot(), keys, now) {
		return errTileLimit
	}
	return nil
}
func (a *API) checkTargetTiles(t PlaybackTarget) error {
	if !a.parentalSettings().Enabled {
		return nil
	}
	r := a.parentalRuntimeSnapshot()
	if !hasTileBudgets(r) {
		return nil
	}
	if tileKeysBlocked(r, a.targetTileKeys(t), time.Now()) {
		return errTileLimit
	}
	return nil
}
func (a *API) checkCurrentTiles() error {
	if !a.parentalSettings().Enabled {
		return nil
	}
	r := a.parentalRuntimeSnapshot()
	if !hasTileBudgets(r) {
		return nil
	}
	local, _, _ := a.localTileKeys()
	spotify, _ := a.spotifyTileKeys()
	now := time.Now()
	switch a.nowPlaying().Source {
	case "spotify":
		if tileKeysBlocked(r, spotify, now) {
			return errTileLimit
		}
	case "music-assistant":
		ma, _ := a.maTileKeys()
		if tileKeysBlocked(r, ma, now) {
			return errTileLimit
		}
	case "local":
		if tileKeysBlocked(r, local, now) {
			return errTileLimit
		}
	}
	return nil
}
func addTileSeconds(budgets map[string]store.TileBudget, keys map[string]bool, day string, seconds int64) {
	for id := range keys {
		if b, ok := budgets[id]; ok {
			b = tileToday(b, day)
			b.Used += seconds
			budgets[id] = b
		}
	}
}
func (a *API) accountAndEnforceTiles(ctx context.Context, now time.Time, seconds int64) {
	r := a.parentalRuntimeSnapshot()
	if !hasTileBudgets(r) {
		return
	}
	local, state, session := a.localTileKeys()
	sp, spPlaying := a.spotifyTileKeys()
	ma, maPlaying := a.maTileKeys()
	active := map[string]bool{}
	if state == "playing" {
		for id := range local {
			active[id] = true
		}
	}
	if spPlaying {
		for id := range sp {
			active[id] = true
		}
	}
	if maPlaying {
		for id := range ma {
			active[id] = true
		}
	}
	if len(active) == 0 {
		a.stopFinishing(&a.tileEnd)
		return
	}
	profileID := r.ActiveProfile
	warning := false
	// Charge each matching tile once; listening time is accounted separately.
	r = a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) {
		day := parentalDayKey(now)
		addTileSeconds(r.Tiles, active, day, seconds)
		_, override := parentalTimeAfter(r.AllowUntil, now)
		if !override {
			warning = collectTileWarnings(r.Tiles, active, day)
		}
		if p, ok := r.CurrentProfile(); ok && r.ActiveProfile == profileID {
			addTileSeconds(p.Tiles, active, day, seconds)
			if !override && collectTileWarnings(p.Tiles, active, day) {
				warning = true
			}
			r.Profiles[r.ActiveProfile] = p
		}
	})
	blocked := false
	if tileKeysBlocked(r, active, now) {
		mode, maximum := limitEndRule(a.parentalSettings(), "daily_limit")
		if a.mayFinish(ctx, &a.tileEnd, mode, maximum, now) {
			return
		}
	} else {
		a.stopFinishing(&a.tileEnd)
		id, _ := a.playbackIdentity()
		a.tileEnd.sawPlaying(id, now)
	}
	if state == "playing" && tileKeysBlocked(r, local, now) {
		// Atomic session guard prevents pausing a different, newly selected album.
		current, currentState, currentSession := a.localTileKeys()
		if currentState == "playing" && currentSession == session && tileKeysBlocked(r, current, now) && a.Player.Execute(core.Command{Action: "pause", ExpectedSession: &session}) == nil {
			blocked = true
		}
	}
	if spPlaying && tileKeysBlocked(r, sp, now) {
		current, playing := a.spotifyTileKeys()
		if playing && tileKeysBlocked(r, current, now) {
			call, cancel := context.WithTimeout(ctx, 3*time.Second)
			if a.Spotify.Client().Pause(call) == nil {
				blocked = true
			}
			cancel()
		}
	}
	if maPlaying && tileKeysBlocked(r, ma, now) {
		current, playing := a.maTileKeys()
		if playing && tileKeysBlocked(r, current, now) {
			call, cancel := context.WithTimeout(ctx, 4*time.Second)
			if a.controlLocalMusicAssistant(call, "pause") == nil {
				blocked = true
			}
			cancel()
		}
	}
	if blocked {
		a.setUIMessage("MuPiBox", smartLocalized(a.boxLanguage() == "de", "Media time is over for today.", "Diese Kachel ist für heute vorbei."), 6000)
		a.flushParentalRuntime()
	} else if warning {
		a.setUIMessage("MuPiBox", smartLocalized(a.boxLanguage() == "de", "Less than one minute of media time left.", "Noch höchstens eine Minute Kachelzeit."), 5000)
	}
}

type tileView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	Limit     int    `json:"limit_minutes"`
	Used      int64  `json:"used_seconds_today"`
	Extension int    `json:"extension_minutes"`
	Free      bool   `json:"free_today"`
	Locked    bool   `json:"locked"`
}

func tileViews(budgets map[string]store.TileBudget, now time.Time) []tileView {
	out := []tileView{}
	day := parentalDayKey(now)
	for id, b := range budgets {
		b = tileToday(b, day)
		out = append(out, tileView{id, b.Title, b.Kind, b.Minutes, b.Used, b.Extension, b.Free, tileBlocked(b, day)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Title == out[j].Title {
			return out[i].ID < out[j].ID
		}
		return out[i].Title < out[j].Title
	})
	return out
}
func (a *API) availableTileBudgets() map[string]store.TileBudget {
	out := map[string]store.TileBudget{}
	for _, cat := range a.currentHomeConfig().Categories {
		for _, row := range cat.Rows {
			switch row.Provider {
			case "local-library", "nas-library", "radio", "spotify", "podcast", "ard-sounds", "audible", "tidal", "music-assistant":
				for _, item := range a.homeItemsForRow(row) {
					if b, ok := tileChoice(item); ok && len(b.Ref) <= 2048 && len(b.Title) <= 300 {
						out[tileQuotaKey(b.Kind, b.Ref)] = b
					}
				}
			}
		}
	}
	return out
}

type tileInput struct {
	ID      string `json:"id"`
	Profile string `json:"profile,omitempty"`
	Action  string `json:"action"`
	Minutes *int   `json:"minutes,omitempty"`
}

func (a *API) changeTileBudget(in tileInput, now time.Time) ([]tileView, error) {
	if a.Store == nil {
		return nil, errors.New("store unavailable")
	}
	var choice store.TileBudget
	var found bool
	if in.Action == "limit" && in.Minutes != nil && *in.Minutes > 0 {
		choice, found = a.availableTileBudgets()[in.ID]
	}
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	r := parentalRuntimeClone(a.loadParentalRuntimeLocked())
	id, err := resolveProfileID(r, in.Profile, true)
	if err != nil {
		return nil, err
	}
	budgets := r.Tiles
	profile := r.Profiles[id]
	if id != "" {
		budgets = profile.Tiles
	}
	b, exists := budgets[in.ID]
	b = tileToday(b, parentalDayKey(now))
	switch in.Action {
	case "limit":
		if in.Minutes == nil || *in.Minutes < 0 || *in.Minutes > 1440 {
			return nil, errors.New("invalid tile limit")
		}
		if *in.Minutes == 0 {
			delete(budgets, in.ID)
		} else {
			if !exists {
				if !found || len(budgets) >= maxTileBudgets {
					return nil, errors.New("unsupported tile or quota count exceeded")
				}
				b = choice
				b.Day = parentalDayKey(now)
			}
			if b.Minutes != *in.Minutes {
				b.WarnedFor = 0
			}
			b.Minutes = *in.Minutes
			budgets[in.ID] = b
		}
	case "extend":
		if !exists || in.Minutes == nil || *in.Minutes < 1 || *in.Minutes > 240 {
			return nil, errors.New("invalid tile extension")
		}
		b.Extension = min(1440, b.Extension+*in.Minutes)
		budgets[in.ID] = b
	case "free":
		if !exists {
			return nil, errors.New("unknown tile")
		}
		b.Free = true
		budgets[in.ID] = b
	default:
		return nil, errors.New("unknown tile action")
	}
	if id != "" {
		profile.Tiles = budgets
		r.Profiles[id] = profile
	} else {
		r.Tiles = budgets
	}
	if err = a.Store.SaveParentalRuntime(r); err != nil {
		return nil, errors.New("could not save tile budget")
	}
	a.parentalRuntime = r
	return tileViews(budgets, now), nil
}
func (a *API) smartTiles(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Tile limits unavailable")
		return
	}
	var in struct {
		Profile string `json:"profile"`
	}
	if !haV1Parse(w, r, &in) {
		return
	}
	snapshot := a.parentalRuntimeSnapshot()
	id, err := resolveProfileID(snapshot, in.Profile, true)
	if err != nil {
		haV1Error(w, 404, "unknown_profile", err.Error())
		return
	}
	budgets := snapshot.Tiles
	if id != "" {
		budgets = snapshot.Profiles[id].Tiles
	}
	jsonResponse(w, 200, tileViews(budgets, time.Now()))
}
func (a *API) tileChange(w http.ResponseWriter, r *http.Request, settings bool) {
	var in tileInput
	if !haV1Parse(w, r, &in) {
		return
	}
	if settings != (in.Action == "limit") {
		haV1Error(w, 400, "invalid_tile_action", "Invalid tile action")
		return
	}
	views, err := a.changeTileBudget(in, time.Now())
	if err != nil {
		haV1Error(w, 400, "invalid_tile_action", err.Error())
		return
	}
	jsonResponse(w, 200, views)
}
func (a *API) smartTileChange(w http.ResponseWriter, r *http.Request)   { a.tileChange(w, r, false) }
func (a *API) smartTileSettings(w http.ResponseWriter, r *http.Request) { a.tileChange(w, r, true) }
func (a *API) registerTileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/parental/tiles", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		snapshot := a.parentalRuntimeSnapshot()
		id, err := resolveProfileID(snapshot, r.URL.Query().Get("profile"), true)
		if err != nil {
			haV1Error(w, 404, "unknown_profile", err.Error())
			return
		}
		budgets := snapshot.Tiles
		if id != "" {
			budgets = snapshot.Profiles[id].Tiles
		}
		now := time.Now()
		jsonResponse(w, 200, map[string]any{"choices": tileViews(a.availableTileBudgets(), now), "rules": tileViews(budgets, now)})
	})
	mux.HandleFunc("POST /api/admin/parental/tiles", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		var in tileInput
		if !haV1Parse(w, r, &in) {
			return
		}
		views, err := a.changeTileBudget(in, time.Now())
		if err != nil {
			haV1Error(w, 400, "invalid_tile_action", err.Error())
			return
		}
		jsonResponse(w, 200, views)
	})
}
func formatTileViews(v []tileView, de bool) string {
	if len(v) == 0 {
		return smartLocalized(de, "No tile limits configured.", "Keine Kachellimits eingerichtet.")
	}
	lines := []string{smartLocalized(de, "Tile limits:", "Kachellimits:")}
	for _, b := range v {
		line := fmt.Sprintf("%s: %d / %d min (%s)", b.Title, b.Used/60, b.Limit+b.Extension, b.ID)
		if b.Free {
			line += " – " + smartLocalized(de, "free today", "heute frei")
		} else if b.Locked {
			line += " – " + smartLocalized(de, "locked", "gesperrt")
		}
		if len(strings.Join(lines, "\n"))+len(line) > 3500 {
			lines = append(lines, "…")
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
