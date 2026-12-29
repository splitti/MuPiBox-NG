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
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

const maxSubscriptionNews = 100

func syncConfigRevision(cfg store.SpotifySmartSyncConfig) string {
	raw, _ := json.Marshal(cfg)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// syncSettingsRevision covers everything a parent can change, not what a run
// records about a subscription.
func syncSettingsRevision(cfg store.SpotifySmartSyncConfig, plan map[string]store.SpotifySubscription) string {
	choices := map[string]store.SpotifySubscription{}
	for key, sub := range plan {
		if sub.Paused || sub.RowID != "" || len(sub.Hidden) > 0 {
			choices[key] = store.SpotifySubscription{Paused: sub.Paused, RowID: sub.RowID, Hidden: sub.Hidden}
		}
	}
	raw, _ := json.Marshal(choices)
	return syncConfigRevision(cfg) + string(raw)
}

// rememberSubscriptions records a successful run. The first one is the
// starting inventory: nothing in it is new.
func rememberSubscriptions(plan map[string]store.SpotifySubscription, sources syncSources, at string) map[string]store.SpotifySubscription {
	for key, items := range sources.Items {
		sub := plan[key]
		if sub.Updated != "" {
			for _, id := range items {
				if !slices.Contains(sub.Items, id) && len(sub.New) < maxSubscriptionNews {
					if sub.New == nil {
						sub.New = map[string]string{}
					}
					sub.New[id] = at
				}
			}
		}
		for id := range sub.New {
			if !slices.Contains(items, id) {
				delete(sub.New, id)
			}
		}
		sub.Items, sub.Updated = items, at
		if name := sources.Name[key]; name != "" {
			sub.Name = name
		}
		if cover := sources.Cover[key]; cover != "" {
			sub.Cover = cover
		}
		plan[key] = sub
	}
	return plan
}

// The mark on the box ends by itself; nobody has to clear it.
const subscriptionNewFor = 14 * 24 * time.Hour

func (a *API) newSubscriptionItems(now time.Time) map[string]bool {
	plan, e := a.Store.SpotifySubscriptions()
	if e != nil {
		return nil
	}
	out := map[string]bool{}
	for _, sub := range plan {
		for item, at := range sub.New {
			if since, e := time.Parse(time.RFC3339, at); e == nil && now.Sub(since) < subscriptionNewFor {
				out[item] = true
			}
		}
	}
	return out
}

type subscriptionCard struct {
	ID      string              `json:"id"`
	Kind    string              `json:"kind"`
	Name    string              `json:"name"`
	Cover   string              `json:"cover,omitempty"`
	Paused  bool                `json:"paused"`
	RowID   string              `json:"row_id"`
	Updated string              `json:"updated,omitempty"`
	Entries []subscriptionEntry `json:"entries"`
}

type subscriptionEntry struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	New    bool   `json:"new,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

// subscriptionIDs lists the sources the settings name. The settings stay the
// only record of what is subscribed, so an older release reads them unchanged.
func subscriptionIDs(cfg store.SpotifySmartSyncConfig) []string {
	ids := []string{"prefix"}
	for _, id := range strings.Fields(cfg.ExplicitIDs) {
		ids = append(ids, "playlist:"+id)
	}
	artists, _ := store.ParseSmartSyncArtists(cfg.ArtistSubscriptions)
	for _, artist := range artists {
		ids = append(ids, "artist:"+artist.ID)
	}
	pins, _ := store.ParseSmartSyncAlbumIDs(cfg.PinnedAlbums)
	for _, id := range pins {
		ids = append(ids, "album:"+id)
	}
	return ids
}

func addSubscription(cfg *store.SpotifySmartSyncConfig, id string) error {
	if slices.Contains(subscriptionIDs(*cfg), id) {
		return errors.New("already subscribed")
	}
	kind, ref, _ := strings.Cut(id, ":")
	if ref == "" || strings.ContainsAny(ref, " \t\r\n") {
		return errors.New("invalid subscription")
	}
	switch kind {
	case "playlist":
		cfg.ExplicitIDs = strings.TrimSpace(cfg.ExplicitIDs + "\n" + ref)
	case "artist":
		cfg.ArtistSubscriptions = strings.TrimSpace(cfg.ArtistSubscriptions + "\n" + ref)
	case "album":
		cfg.PinnedAlbums = strings.TrimSpace(cfg.PinnedAlbums + "\n" + ref)
	default:
		return errors.New("invalid subscription")
	}
	return nil
}

func removeSubscription(cfg *store.SpotifySmartSyncConfig, id string) error {
	if id == "prefix" || !slices.Contains(subscriptionIDs(*cfg), id) {
		return errors.New("unknown subscription")
	}
	kind, ref, _ := strings.Cut(id, ":")
	without := func(list string) string {
		return strings.Join(slices.DeleteFunc(strings.Fields(list), func(v string) bool { return v == ref }), "\n")
	}
	switch kind {
	case "playlist":
		cfg.ExplicitIDs = without(cfg.ExplicitIDs)
	case "album":
		cfg.PinnedAlbums = without(cfg.PinnedAlbums)
	case "artist":
		lines := slices.DeleteFunc(strings.Split(cfg.ArtistSubscriptions, "\n"), func(line string) bool {
			f := strings.Fields(line)
			return len(f) == 0 || f[0] == ref
		})
		cfg.ArtistSubscriptions = strings.Join(lines, "\n")
	}
	return nil
}

// hiddenItems of an artist live in the settings line, so that an older release
// leaves them out too.
func hiddenItems(cfg store.SpotifySmartSyncConfig, id string, sub store.SpotifySubscription) []string {
	ref, ok := strings.CutPrefix(id, "artist:")
	if !ok {
		return sub.Hidden
	}
	out := []string{}
	artists, _ := store.ParseSmartSyncArtists(cfg.ArtistSubscriptions)
	for _, artist := range artists {
		if artist.ID == ref {
			for album := range artist.Excluded {
				out = append(out, "album:"+album)
			}
		}
	}
	slices.Sort(out)
	return out
}

func setArtistExclusion(cfg *store.SpotifySmartSyncConfig, ref, album string, hide bool) {
	lines := strings.Split(cfg.ArtistSubscriptions, "\n")
	for i, line := range lines {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != ref {
			continue
		}
		for _, preset := range []string{"album", "all", "-"}[len(f)-1:] {
			f = append(f, preset)
		}
		list := slices.DeleteFunc(strings.Split(f[3], ","), func(v string) bool { return v == album || v == "-" || v == "" })
		if hide {
			list = append(list, album)
		}
		f[3] = strings.Join(list, ",")
		if f[3] == "" {
			f[3] = "-"
		}
		lines[i] = strings.Join(f, " ")
	}
	cfg.ArtistSubscriptions = strings.Join(lines, "\n")
}

// changeHidden hides or shows one entry of one subscription. A hidden entry
// leaves the media list at once, unless another subscription delivers it.
func (a *API) changeHidden(cfg store.SpotifySmartSyncConfig, plan map[string]store.SpotifySubscription, id, item string, hide bool) (store.SpotifySubscription, error) {
	sub := plan[id]
	kind, ref, _ := strings.Cut(item, ":")
	if ref == "" || len(item) > 100 {
		return sub, errors.New("invalid entry")
	}
	if artist, ok := strings.CutPrefix(id, "artist:"); ok {
		if kind != "album" {
			return sub, errors.New("invalid entry")
		}
		setArtistExclusion(&cfg, artist, ref, hide)
		if e := a.Store.SaveSpotifySmartSync(cfg); e != nil {
			return sub, e
		}
	} else {
		sub.Hidden = slices.DeleteFunc(sub.Hidden, func(v string) bool { return v == item })
		if hide {
			if len(sub.Hidden) >= 200 {
				return sub, errors.New("too many hidden items")
			}
			sub.Hidden = append(sub.Hidden, item)
		}
	}
	if !hide {
		// It was known before: showing it again does not make it new.
		if !slices.Contains(sub.Items, item) {
			sub.Items = append(sub.Items, item)
		}
		delete(sub.Titles, item)
		return sub, nil
	}
	delete(sub.New, item)
	if v, found, e := a.Store.GetSpotifyContentItemByID("spotify-" + kind + "-" + ref); e != nil {
		return sub, e
	} else if found {
		if sub.Titles == nil {
			sub.Titles = map[string]string{}
		}
		sub.Titles[item] = v.DisplayName
	}
	for _, other := range subscriptionIDs(cfg) {
		if other != id && slices.Contains(plan[other].Items, item) && !slices.Contains(hiddenItems(cfg, other, plan[other]), item) {
			return sub, nil
		}
	}
	return sub, a.Store.RemoveHiddenSpotifySyncItem(item)
}

func (a *API) subscriptionCards() (map[string]any, error) {
	cfg, e := a.Store.LoadSpotifySmartSync()
	if e != nil {
		return nil, e
	}
	plan, e := a.Store.SpotifySubscriptions()
	if e != nil {
		return nil, e
	}
	media, e := a.Store.ListAllSpotifyContentItems()
	if e != nil {
		return nil, e
	}
	titles := map[string]string{}
	for _, it := range media {
		titles[it.ProviderType+":"+it.ProviderID] = it.DisplayName
	}
	cards := []subscriptionCard{}
	for _, id := range subscriptionIDs(cfg) {
		sub := plan[id]
		kind, _, _ := strings.Cut(id, ":")
		card := subscriptionCard{ID: id, Kind: kind, Name: sub.Name, Cover: sub.Cover, Paused: sub.Paused, RowID: sub.RowID, Updated: sub.Updated, Entries: []subscriptionEntry{}}
		if id == "prefix" {
			card.Name = cfg.Prefix
		}
		hidden := hiddenItems(cfg, id, sub)
		title := func(item string) string {
			if v := titles[item]; v != "" {
				return v
			}
			return sub.Titles[item]
		}
		for _, item := range sub.Items {
			_, fresh := sub.New[item]
			card.Entries = append(card.Entries, subscriptionEntry{ID: item, Title: title(item), New: fresh, Hidden: slices.Contains(hidden, item)})
		}
		for _, item := range hidden {
			if !slices.Contains(sub.Items, item) {
				card.Entries = append(card.Entries, subscriptionEntry{ID: item, Title: title(item), Hidden: true})
			}
		}
		cards = append(cards, card)
	}
	return map[string]any{"cards": cards, "enabled": cfg.Enabled, "revision": syncConfigRevision(cfg)}, nil
}

func (a *API) registerSpotifySubscriptionRoutes(mux *http.ServeMux) {
	ready := func(w http.ResponseWriter, r *http.Request) bool {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return false
		}
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Store unavailable")
			return false
		}
		return true
	}
	answer := func(w http.ResponseWriter) {
		v, e := a.subscriptionCards()
		if e != nil {
			haV1Error(w, 503, "unavailable", "Subscriptions unavailable")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, v)
	}
	mux.HandleFunc("GET /api/admin/spotify/smart-sync/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		if ready(w, r) {
			answer(w)
		}
	})
	// The account's own playlists, asked for only when a parent wants to add one.
	mux.HandleFunc("GET /api/admin/spotify/smart-sync/playlists", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w, r) {
			return
		}
		if !a.spotifyUseAllowed() || a.SpotifyWebAPI == nil || a.SpotifyAuth == nil || !a.SpotifyAuth.Connected() {
			haV1Error(w, 409, "unavailable", "Connected account required")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		playlists, e := a.SpotifyWebAPI.ListSyncPlaylists(ctx)
		if e != nil {
			spotifyProblem(w, e)
			return
		}
		items := []spotifySearchItem{}
		for _, p := range playlists {
			items = append(items, spotifySearchItem{ProviderType: "playlist", ProviderID: p.ID, ProviderName: p.Name, Cover: spotify.PreferredImage(p.Images, 300)})
		}
		jsonResponse(w, 200, map[string]any{"items": items})
	})
	// One request changes one subscription and leaves all others alone.
	mux.HandleFunc("POST /api/admin/spotify/smart-sync/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w, r) {
			return
		}
		var in struct {
			ID     string  `json:"id"`
			Action string  `json:"action"`
			Paused *bool   `json:"paused"`
			RowID  *string `json:"row_id"`
			Name   string  `json:"name"`
			Cover  string  `json:"cover"`
			Item   string  `json:"item"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		a.smartSync.mu.Lock()
		defer a.smartSync.mu.Unlock()
		cfg, e := a.Store.LoadSpotifySmartSync()
		if e != nil {
			haV1Error(w, 503, "unavailable", "Settings unavailable")
			return
		}
		plan, e := a.Store.SpotifySubscriptions()
		if e != nil {
			haV1Error(w, 503, "unavailable", "Subscriptions unavailable")
			return
		}
		if e = a.Store.KeepLegacySpotifySmartSync(); e != nil {
			haV1Error(w, 503, "unavailable", "Cannot save")
			return
		}
		sub := plan[in.ID]
		known := slices.Contains(subscriptionIDs(cfg), in.ID)
		switch {
		case in.Action == "add":
			// A fresh box has no destination yet; the form's choice is used.
			if cfg.RowID == "" && in.RowID != nil && a.Store.SpotifyRowEnabled(*in.RowID) {
				cfg.RowID = *in.RowID
			}
			if e = addSubscription(&cfg, in.ID); e == nil {
				e = a.Store.SaveSpotifySmartSync(cfg)
			}
			sub = store.SpotifySubscription{Name: clipRunes(in.Name, 200)}
			if strings.HasPrefix(in.Cover, "https://") && len(in.Cover) <= 500 {
				sub.Cover = in.Cover
			}
		case in.Action == "remove":
			if e = removeSubscription(&cfg, in.ID); e == nil {
				e = a.Store.SaveSpotifySmartSync(cfg)
			}
			sub = store.SpotifySubscription{}
		case !known:
			e = errors.New("unknown subscription")
		case in.Action == "update":
			if in.Paused != nil {
				sub.Paused = *in.Paused
			}
			if in.RowID != nil {
				if *in.RowID != "" && !a.Store.SpotifyRowEnabled(*in.RowID) {
					e = errors.New("not an enabled Spotify row")
				}
				sub.RowID = *in.RowID
			}
		case in.Action == "seen":
			sub.New = nil
		case in.Action == "hide" || in.Action == "show":
			sub, e = a.changeHidden(cfg, plan, in.ID, in.Item, in.Action == "hide")
		default:
			e = errors.New("invalid action")
		}
		if e != nil {
			haV1Error(w, 400, "invalid", e.Error())
			return
		}
		before := maps.Clone(plan)
		plan[in.ID] = sub
		if in.Action == "remove" {
			delete(plan, in.ID)
			owned, e := a.Store.SpotifySyncOwned()
			if e == nil {
				e = a.keepDropped(before, plan, owned)
			}
			if e != nil {
				haV1Error(w, 503, "unavailable", "Cannot save")
				return
			}
		}
		if e = a.Store.SaveSpotifySubscriptions(plan); e != nil {
			haV1Error(w, 503, "unavailable", "Cannot save")
			return
		}
		answer(w)
	})
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
