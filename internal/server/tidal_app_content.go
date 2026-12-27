package server

// Tiles, lists and playback of the unofficial TIDAL service. Parents choose
// the tiles; children open what is below them. There is no search for children
// unless parents approve the catalogue for a profile.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
)

const tidalIcon = "/admin/icons/providers/tidal.png"

var (
	tidalNumericID = regexp.MustCompile(`^[0-9]{1,15}$`)
	tidalListID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,120}$`)
	// Covers are fetched by at most three at a time and not on every poll.
	tidalCoverWorkers = make(chan struct{}, 3)
)

func validTIDALContent(kind, id string) bool {
	switch kind {
	case "library":
		return id == "mine"
	case "favorites":
		return id == "albums" || id == "artists" || id == "playlists" || id == "tracks"
	case "artist", "album", "track":
		return tidalNumericID.MatchString(id)
	case "playlist":
		return tidalListID.MatchString(id)
	}
	return false
}

type tidalItem struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Artist     string `json:"artist"`
	Cover      string `json:"cover"`
	DurationMS int64  `json:"duration_ms"`
}

type tidalItems struct {
	Items    []tidalItem `json:"items"`
	Complete bool        `json:"complete"`
}

func validTIDALCover(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 4096 && u.Scheme == "https" && u.Hostname() == "resources.tidal.com" && u.User == nil &&
		(u.Port() == "" || u.Port() == "443")
}

func tidalCoverKey(kind, id string) string { return "tidal:" + kind + ":" + id }

func (a *API) tidalMeta(ctx context.Context, kind, id string) (tidalItem, error) {
	var item tidalItem
	path := "/" + kind + "/" + id
	if kind == "album" || kind == "playlist" {
		path = "/item?kind=" + kind + "&id=" + url.QueryEscape(id)
	}
	err := a.tidalCall(ctx, http.MethodGet, path, &item)
	if err == nil && strings.TrimSpace(item.Name) == "" {
		err = errors.New("TIDAL named no title")
	}
	return item, err
}

// tidalCover returns the cached cover, or the sign of TIDAL while the cover is
// fetched in the background.
func (a *API) tidalCover(kind, id string) string {
	if a.ArtworkCache == nil || kind == "library" || kind == "favorites" {
		return tidalIcon
	}
	key := tidalCoverKey(kind, id)
	if path := a.ArtworkCache.CachedPath(key); path != "" {
		return "/api/artwork/" + filepath.Base(path)
	}
	now := time.Now()
	if last, found := a.tidalCoverNext.Load(key); found && now.Sub(last.(time.Time)) < 10*time.Minute || !a.tidalPlayerReady() {
		return tidalIcon
	}
	a.tidalCoverNext.Store(key, now)
	a.runBackground(func(ctx context.Context) {
		select {
		case tidalCoverWorkers <- struct{}{}:
			defer func() { <-tidalCoverWorkers }()
		case <-ctx.Done():
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if item, err := a.tidalMeta(ctx, kind, id); err == nil && validTIDALCover(item.Cover) {
			_, _ = a.ArtworkCache.Fetch(ctx, key, item.Cover)
		}
	})
	return tidalIcon
}

func (a *API) tidalHomeItemsForRow(row HomeRowConfig) []HomeItem {
	kind, id := row.SourceType, row.SourceRef
	if !a.tidalWanted() || !validTIDALContent(kind, id) {
		return []HomeItem{}
	}
	title := strings.TrimSpace(resolveLabel(row.Labels, a.boxLanguage()))
	if title == "" {
		title = "TIDAL"
	}
	item := HomeItem{ID: "tidal-" + row.ID, Kind: "tidal-" + kind, Title: title, Cover: a.tidalCover(kind, id),
		Provider: tidalProvider, Requires: requiresTIDAL, Capabilities: CapabilitiesForKind("tidal-" + kind)}
	if kind == "track" {
		item.PlaybackTarget = &PlaybackTarget{Provider: tidalProvider, Type: kind, ID: id, Name: title}
	} else {
		item.BrowseTarget = &ContentBrowseTarget{Provider: tidalProvider, Type: kind, ID: id}
	}
	return []HomeItem{item}
}

func tidalContentItem(parent ContentBrowseTarget, kind string, v tidalItem) ProviderContentItem {
	cover := ""
	if validTIDALCover(v.Cover) {
		cover = v.Cover
	}
	item := providerContentBase(tidalProvider, kind, v.ID, parent.ID, v.Name, v.Artist, cover, "", v.DurationMS, CapabilitiesForKind("tidal-"+kind), "", "")
	item.Requires = requiresTIDAL
	if kind != "track" {
		item.BrowseTarget = &ContentBrowseTarget{Provider: tidalProvider, Type: kind, ID: v.ID}
		return item
	}
	item.PlaybackTarget = &PlaybackTarget{Provider: tidalProvider, Type: "track", ID: v.ID, Name: v.Name, Cover: cover}
	if parent.Type == "album" || parent.Type == "playlist" {
		item.PlaybackTarget.ContextURI = parent.Type + ":" + parent.ID
	}
	return item
}

func (a *API) browseTIDALContent(ctx context.Context, target ContentBrowseTarget) (ProviderContentResponse, error) {
	out := ProviderContentResponse{ParentProvider: tidalProvider, ParentType: target.Type, ParentID: target.ID, Items: []ProviderContentItem{}, Complete: true}
	if !validTIDALContent(target.Type, target.ID) || target.Type == "track" {
		return out, errors.New("invalid TIDAL content")
	}
	if target.Type == "library" {
		german := strings.HasPrefix(strings.ToLower(a.boxLanguage()), "de")
		for _, group := range [][3]string{{"albums", "My albums", "Meine Alben"}, {"artists", "My artists", "Meine Künstler"},
			{"playlists", "My playlists", "Meine Playlists"}, {"tracks", "My tracks", "Meine Titel"}} {
			title := group[1]
			if german {
				title = group[2]
			}
			item := providerContentBase(tidalProvider, "favorites", group[0], target.ID, title, "TIDAL", tidalIcon, "", 0, CapabilitiesForKind("tidal-favorites"), "", "")
			item.BrowseTarget = &ContentBrowseTarget{Provider: tidalProvider, Type: "favorites", ID: group[0]}
			item.Requires = requiresTIDAL
			out.Items = append(out.Items, item)
		}
		out.Total = len(out.Items)
		return out, nil
	}
	path, kind := "/tracks?kind="+target.Type+"&id="+url.QueryEscape(target.ID), "track"
	switch target.Type {
	case "favorites":
		path, kind = "/favorites?kind="+target.ID, strings.TrimSuffix(target.ID, "s")
	case "artist":
		path, kind = "/artist/"+target.ID+"/albums", "album"
	}
	var found tidalItems
	if err := a.tidalCall(ctx, http.MethodGet, path, &found); err != nil {
		return out, err
	}
	if !found.Complete {
		return out, errors.New("TIDAL returned an incomplete list")
	}
	for _, v := range found.Items {
		if validTIDALContent(kind, v.ID) && strings.TrimSpace(v.Name) != "" {
			out.Items = append(out.Items, tidalContentItem(target, kind, v))
		}
	}
	out.Total = len(out.Items)
	return out, nil
}

func (a *API) tidalFind(ctx context.Context, query string) ([]tidalItem, error) {
	query = strings.TrimSpace(query)
	if n := len([]rune(query)); n < 2 || n > 120 {
		return nil, errors.New("the search needs 2 to 120 characters")
	}
	var found struct {
		Albums    []tidalItem `json:"albums"`
		Artists   []tidalItem `json:"artists"`
		Playlists []tidalItem `json:"playlists"`
	}
	if err := a.tidalCall(ctx, http.MethodGet, "/search?q="+url.QueryEscape(query), &found); err != nil {
		return nil, err
	}
	out := []tidalItem{}
	for _, v := range append(append(found.Albums, found.Artists...), found.Playlists...) {
		if v.Type != "track" && validTIDALContent(v.Type, v.ID) && strings.TrimSpace(v.Name) != "" {
			if !validTIDALCover(v.Cover) {
				v.Cover = ""
			}
			out = append(out, v)
		}
	}
	return out, nil
}

func (a *API) searchTIDALCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	found, err := a.tidalFind(ctx, query)
	items := make([]ProviderContentItem, 0, len(found))
	for _, v := range found {
		items = append(items, tidalContentItem(ContentBrowseTarget{}, v.Type, v))
	}
	return items, err
}

func (a *API) executeTIDALPlaybackTarget(ctx context.Context, target PlaybackTarget) error {
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	if !a.tidalWanted() {
		return errIntegrationInactive
	}
	kind, id := target.Type, target.ID
	if !validTIDALContent(kind, id) || kind != "track" && kind != "album" && kind != "playlist" {
		return errors.New("invalid TIDAL playback target")
	}
	if kind == "track" && target.ContextURI != "" {
		var ok bool
		kind, id, ok = strings.Cut(target.ContextURI, ":")
		if !ok || kind != "album" && kind != "playlist" || !validTIDALContent(kind, id) {
			return errors.New("invalid TIDAL playback target")
		}
	}
	key := a.tidalStreamKey()
	if key == "" {
		return errors.New("no random numbers available")
	}
	parent, err := a.tidalMeta(ctx, kind, id)
	if err != nil {
		return err
	}
	tracks := tidalItems{Items: []tidalItem{parent}, Complete: true}
	if kind != "track" {
		tracks = tidalItems{}
		if err := a.tidalCall(ctx, http.MethodGet, "/tracks?kind="+kind+"&id="+url.QueryEscape(id), &tracks); err != nil {
			return err
		}
	}
	if !tracks.Complete || len(tracks.Items) == 0 || len(tracks.Items) > 500 {
		return errors.New("TIDAL returned an incomplete list")
	}
	index := 0
	if target.Type == "track" {
		index = -1
	}
	queue := make([]library.Track, len(tracks.Items))
	for i, v := range tracks.Items {
		if !validTIDALContent("track", v.ID) {
			return errors.New("TIDAL returned an invalid list")
		}
		if index < 0 && v.ID == target.ID {
			index = i
		}
		queue[i] = library.Track{ID: v.ID, Title: v.Name, Provider: tidalProvider, ResumePolicy: "none",
			Metadata: library.MediaMetadata{Artist: v.Artist}, Path: tidalStreamBase + key + "/" + v.ID}
		if kind == "album" {
			queue[i].Metadata.Album = parent.Name
		}
	}
	if index < 0 {
		return errors.New("the title is no longer part of the list")
	}
	// Ask first: what plays now goes on when TIDAL refuses the title.
	if _, err := a.tidalStreamAddress(ctx, queue[index].ID); err != nil {
		return err
	}
	if err := a.pauseSpotifyIfPlaying(tidalProvider); err != nil {
		return err
	}
	// Time limits of a tile are counted by this id. A single title has none:
	// its number could be the number of an album.
	contextID := id
	if kind == "track" {
		contextID = ""
	}
	cover := ""
	if validTIDALCover(parent.Cover) {
		cover = parent.Cover
	}
	if err := a.Player.Execute(core.Command{Action: tidalProvider, Queue: queue, ItemIndex: index, Restart: true,
		ContextID: contextID, ContextTitle: parent.Name, Cover: cover}); err != nil {
		return err
	}
	// The app may have been removed while TIDAL was asked.
	if !a.tidalWanted() {
		a.tidalStopPlaying()
		return errIntegrationInactive
	}
	return nil
}

// tidalOverMusicAssistantBlocked keeps a blocked TIDAL from coming back
// through Music Assistant.
func (a *API) tidalOverMusicAssistantBlocked(addresses ...string) bool {
	if !parentalProviderBlocked(a.parentalSettings(), tidalProvider) {
		return false
	}
	for _, address := range addresses {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(address)), tidalProvider) {
			return true
		}
	}
	return false
}

type tidalAppItem struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Info  string `json:"info,omitempty"`
}

// tidalTiles lists what parents chose for the active profile. When the profile
// or a tile changed, the app may no longer open what it was shown before.
func (a *API) tidalTiles() []tidalAppItem {
	items, seen := []tidalAppItem{}, map[string]bool{}
	holdsFor := a.parentalRuntimeSnapshot().ActiveProfile
	for _, category := range a.Home().Categories {
		for _, row := range category.Rows {
			for _, tile := range row.Items {
				item := tidalAppItem{Title: tile.Title}
				switch {
				case tile.Provider != tidalProvider:
					continue
				case tile.BrowseTarget != nil:
					item.Type, item.ID = tile.BrowseTarget.Type, tile.BrowseTarget.ID
				case tile.PlaybackTarget != nil:
					item.Type, item.ID = tile.PlaybackTarget.Type, tile.PlaybackTarget.ID
				}
				if ref := item.Type + ":" + item.ID; validTIDALContent(item.Type, item.ID) && !seen[ref] {
					seen[ref] = true
					holdsFor += "\n" + ref
					items = append(items, item)
				}
			}
		}
	}
	a.tidalApp.appMu.Lock()
	if a.tidalApp.shownFor != holdsFor || len(a.tidalApp.shown) > 5000 {
		a.tidalApp.shown, a.tidalApp.shownFor = map[string]bool{}, holdsFor
	}
	a.tidalApp.appMu.Unlock()
	a.showTIDALItems(items, holdsFor)
	return items
}

func (a *API) tidalShownFor() string {
	a.tidalApp.appMu.Lock()
	defer a.tidalApp.appMu.Unlock()
	return a.tidalApp.shownFor
}

// showTIDALItems remembers what the app may open and play, unless the tiles
// changed while TIDAL was asked.
func (a *API) showTIDALItems(items []tidalAppItem, holdsFor string) {
	a.tidalApp.appMu.Lock()
	defer a.tidalApp.appMu.Unlock()
	if a.tidalApp.shown == nil || a.tidalApp.shownFor != holdsFor {
		return
	}
	for _, item := range items {
		a.tidalApp.shown[item.Type+":"+item.ID] = true
	}
}

func (a *API) tidalAppBridge(w http.ResponseWriter, r *http.Request, method string, params json.RawMessage) {
	fail := func(err error) {
		code, status := "unavailable", http.StatusBadGateway
		switch {
		case errors.Is(err, errTIDALSignIn), errors.Is(err, errIntegrationInactive):
			code, status = "setup", http.StatusConflict
		case errors.Is(err, errTileLimit), errors.Is(err, errParentalPlaybackLocked):
			code, status = "locked", http.StatusForbidden
		}
		jsonResponse(w, status, map[string]any{"error": "tidal:" + code})
	}
	if err := a.parentalPlaybackAllowed(tidalProvider); err != nil {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "tidal:locked"})
		return
	}
	var in struct {
		Type   string `json:"type"`
		ID     string `json:"id"`
		Parent string `json:"parent"` // album or playlist a title is played from
	}
	if len(params) > 0 && json.Unmarshal(params, &in) != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid request"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	if method == "tidal.tiles" {
		if !a.tidalWanted() || !a.tidalPlayerReady() && !a.checkTIDALReady(ctx) {
			fail(errTIDALSignIn)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": a.tidalTiles()})
		return
	}
	if method != "tidal.cover" { // asked for every picture of a list
		a.tidalTiles()
	}
	holdsFor := a.tidalShownFor()
	a.tidalApp.appMu.Lock()
	shown := a.tidalApp.shown[in.Type+":"+in.ID] && (in.Parent == "" || a.tidalApp.shown[in.Parent])
	a.tidalApp.appMu.Unlock()
	if !shown || !validTIDALContent(in.Type, in.ID) {
		problem(w, http.StatusForbidden, errors.New("not approved"))
		return
	}
	switch method {
	case "tidal.browse":
		found, err := a.browseTIDALContent(ctx, ContentBrowseTarget{Provider: tidalProvider, Type: in.Type, ID: in.ID})
		if err != nil {
			fail(err)
			return
		}
		items := make([]tidalAppItem, 0, len(found.Items))
		for _, v := range found.Items {
			items = append(items, tidalAppItem{Type: v.Type, ID: v.ID, Title: v.DisplayName, Info: v.Subtitle})
		}
		a.showTIDALItems(items, holdsFor)
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	case "tidal.cover":
		image, err := a.tidalCoverImage(ctx, in.Type, in.ID)
		if err != nil {
			problem(w, http.StatusNotFound, errors.New("no cover"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"image": image})
	case "tidal.play":
		target := PlaybackTarget{Provider: tidalProvider, Type: in.Type, ID: in.ID, ContextURI: in.Parent}
		if err := a.ExecutePlaybackTarget(ctx, target); err != nil {
			fail(err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"started": true})
	default:
		problem(w, http.StatusNotFound, errors.New("unknown method"))
	}
}

// tidalCoverImage hands a cover to the app, which has no network of its own.
func (a *API) tidalCoverImage(ctx context.Context, kind, id string) (string, error) {
	if a.ArtworkCache == nil || kind == "library" || kind == "favorites" {
		return "", errors.New("no cover")
	}
	key := tidalCoverKey(kind, id)
	path := a.ArtworkCache.CachedPath(key)
	if path == "" {
		item, err := a.tidalMeta(ctx, kind, id)
		if err != nil {
			return "", err
		}
		if !validTIDALCover(item.Cover) {
			return "", errors.New("no cover")
		}
		if path, err = a.ArtworkCache.Fetch(ctx, key, item.Cover); err != nil {
			return "", err
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 512<<10 {
		return "", errors.New("no cover")
	}
	return "data:" + http.DetectContentType(raw) + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}
