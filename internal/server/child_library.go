package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

// Every child can have a library of its own. All media stay in one shared
// stock (rows, Spotify items, subscriptions); a child's library is a choice
// from it. So nothing is stored or synchronised twice.

type childLibraryState struct {
	mu     sync.Mutex
	loaded bool
	value  store.ChildLibraries
}

func (s *childLibraryState) forget() {
	s.mu.Lock()
	s.loaded = false
	s.mu.Unlock()
}

// childLibraries is shared by all readers: clone it before changing it.
func (a *API) childLibraries() (store.ChildLibraries, error) {
	if a.Store == nil {
		return store.ChildLibraries{}, nil
	}
	s := &a.childLibs
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		v, err := a.Store.LoadChildLibraries()
		if err != nil {
			return store.ChildLibraries{}, err
		}
		s.value, s.loaded = v, true
	}
	return s.value, nil
}

func (a *API) saveChildren(state store.ParentalRuntimeState, libs store.ChildLibraries, purged ...string) error {
	if err := a.Store.SaveProfilesAndLibraries(state, libs, purged...); err != nil {
		return err
	}
	a.childLibs.mu.Lock()
	a.childLibs.value, a.childLibs.loaded = libs.Clone(), true
	a.childLibs.mu.Unlock()
	return nil
}

func ownLibrary(p store.ParentalProfile, l store.ChildLibrary) bool {
	// The lists decide: an older release may have opened them meanwhile.
	return l.Own && p.LibraryRestricted && p.SpotifyRestricted
}

// childView is what one child may see. A nil view shows everything.
type childView struct {
	own         bool
	rows        map[string]bool // nil: all but hiddenRows
	items       map[string]bool // nil: all but hiddenItems
	hiddenRows  map[string]bool
	hiddenItems map[string]bool
	artists     []string // artists and series that stand for all their albums
	// subscriptions of the child, "artist:ID"
	subscriptions []string
}

func (v *childView) row(id string) bool {
	return v == nil || (v.rows == nil || v.rows[id]) && !v.hiddenRows[id]
}

func (v *childView) item(id string) bool {
	return v == nil || (v.items == nil || v.items[id]) && !v.hiddenItems[id]
}

func spotifyItemID(key string) string { // "album:ID"
	return "spotify-" + strings.Replace(key, ":", "-", 1)
}

func (a *API) currentChildView() *childView {
	r := a.parentalRuntimeSnapshot()
	return a.childView(r, r.ActiveProfile)
}

func (a *API) childView(r store.ParentalRuntimeState, id string) *childView {
	p, ok := r.Profiles[id]
	if !ok || id == "" {
		return nil
	}
	libs, err := a.childLibraries()
	if err != nil {
		log.Printf("libraries of the children: %v", err) // the profile's lists still count
	}
	return a.viewOf(p, libs.Children[id], libs.Private)
}

func (a *API) viewOf(p store.ParentalProfile, lib store.ChildLibrary, private []string) *childView {
	if !p.LibraryRestricted && !p.SpotifyRestricted && len(private) == 0 {
		return nil
	}
	v := &childView{own: ownLibrary(p, lib), hiddenRows: map[string]bool{}, hiddenItems: map[string]bool{}}
	var plan map[string]store.SpotifySubscription
	subscriptions := func() map[string]store.SpotifySubscription {
		if plan == nil {
			var err error
			if plan, err = a.Store.SpotifySubscriptions(); err != nil {
				log.Printf("libraries of the children: %v", err)
				plan = map[string]store.SpotifySubscription{}
			}
		}
		return plan
	}
	if p.SpotifyRestricted {
		v.items = map[string]bool{}
		for _, id := range p.SpotifyItems {
			v.items[id] = true
		}
	}
	if v.own {
		v.subscriptions = lib.Subscriptions
		for _, key := range lib.Subscriptions {
			sub, known := subscriptions()[key]
			if id, artist := strings.CutPrefix(key, "artist:"); artist && known {
				v.artists = append(v.artists, id)
			}
			for _, item := range sub.Items {
				v.items[spotifyItemID(item)] = true
			}
		}
		for _, item := range lib.Hidden {
			delete(v.items, spotifyItemID(item))
		}
	}
	if len(private) > 0 && (v.rows == nil || v.items == nil) {
		subs := map[string]bool{}
		for _, key := range private {
			kind, ref, _ := strings.Cut(key, ":")
			switch kind {
			case "row":
				if !p.LibraryRestricted {
					v.hiddenRows[ref] = true
				}
			case "item":
				if v.items == nil {
					v.hiddenItems[ref] = true
				}
			case "sub":
				subs[ref] = v.items == nil
			}
		}
		if v.items == nil && len(subs) > 0 {
			a.hidePrivateSubscriptions(v, subscriptions(), subs)
		}
	}
	if p.LibraryRestricted {
		v.rows = map[string]bool{}
		for _, id := range p.LibraryRows {
			v.rows[id] = true
		}
	}
	if v.own && len(v.items) > 0 {
		// A chosen album also shows the row it is in.
		items, err := a.Store.ListAllSpotifyContentItems()
		if err != nil {
			log.Printf("libraries of the children: %v", err)
		}
		for _, item := range items {
			if v.items[item.ID] {
				v.rows[item.RowID] = true
				if item.ProviderType == "artist" {
					v.artists = append(v.artists, item.ProviderID)
				}
			}
		}
	}
	return v
}

// hidePrivateSubscriptions hides what only private subscriptions deliver.
// An entry a parent added by hand stays visible.
func (a *API) hidePrivateSubscriptions(v *childView, plan map[string]store.SpotifySubscription, private map[string]bool) {
	owned, err := a.Store.SpotifySyncOwned()
	if err != nil {
		log.Printf("libraries of the children: %v", err)
		return
	}
	shared := map[string]bool{}
	for key, sub := range plan {
		if !private[key] {
			for _, item := range sub.Items {
				shared[spotifyItemID(item)] = true
			}
		}
	}
	for key := range private {
		for _, item := range plan[key].Items {
			if id := spotifyItemID(item); owned[id] && !shared[id] {
				v.hiddenItems[id] = true
			}
		}
	}
}

// outsideLibrary tells whether a card or button starts something that is not
// in the library of the child listening now. Only when that is certain: a
// card refused by mistake is worse than one that plays. The box's own files
// and the NAS belong to everybody.
func (a *API) outsideLibrary(targetType, targetID string) bool {
	view := a.currentChildView()
	if view == nil || !view.own {
		return false
	}
	inRow := func(provider string, match func(HomeRowConfig) bool) bool {
		for _, c := range profileHomeConfig(a.currentHomeConfig(), view).Categories {
			for _, row := range c.Rows {
				if row.Provider == provider && match(row) {
					return true
				}
			}
		}
		return false
	}
	kind, spotify := strings.CutPrefix(targetType, "spotify-")
	switch {
	case targetType == "navigation-row":
		for _, c := range a.currentHomeConfig().Categories {
			for _, row := range c.Rows {
				if row.ID == targetID {
					return row.Provider != "local-library" && row.Provider != "nas-library" && !view.row(row.ID)
				}
			}
		}
		return false
	case spotify:
		if view.item("spotify-"+kind+"-"+targetID) || slices.Contains(view.subscriptions, kind+":"+targetID) {
			return false
		}
		return kind != "album" || !slices.ContainsFunc(view.artists, func(artist string) bool {
			return a.spotifyArtistMayHaveAlbum(artist, targetID)
		})
	case targetType == jellyfinTargetType:
		mediaType, id, err := jellyfinCardTarget(targetID)
		return err == nil && !inRow("jellyfin", func(row HomeRowConfig) bool {
			items, err := a.Store.ListExternalContentItems(row.ID, "jellyfin")
			return err != nil || slices.ContainsFunc(items, func(i store.ExternalContentItem) bool { return i.ProviderID == id && i.MediaType == mediaType })
		})
	case targetType == "radio-station":
		return !inRow("radio", func(row HomeRowConfig) bool {
			stations, err := a.Store.ListRadioStations(row.ID)
			return err != nil || slices.ContainsFunc(stations, func(s store.RadioStation) bool { return s.ID == targetID })
		})
	case targetType == "ard-sounds-episode":
		return !inRow("ard-sounds", func(HomeRowConfig) bool { return true })
	case targetType == "audible-book":
		return !inRow("audible", func(row HomeRowConfig) bool { return row.SourceType != "book" || row.SourceRef == targetID })
	case targetType == audiobookshelfTargetType:
		return !inRow(absProvider, func(row HomeRowConfig) bool {
			books, err := a.Store.ListAudiobookshelfContent(row.ID)
			return err != nil || slices.ContainsFunc(books, func(b store.AudiobookshelfContentItem) bool { return b.BookID == targetID })
		})
	}
	return false
}

func (a *API) spotifyArtistMayHaveAlbum(artist, album string) bool {
	if a.spotifyArtistContainsQuotaAlbum(artist, map[string]bool{album: true}) {
		return true
	}
	// Without a complete list of the albums nobody can tell.
	crawl, found := a.loadCrawl(artist)
	return !found || !crawl.Complete
}

var errOutsideLibrary = errors.New("not in the library of the active child")

// playableHere refuses a card's or button's medium of another child and says
// so on the display.
func (a *API) playableHere(targetType, targetID string) error {
	if !a.outsideLibrary(targetType, targetID) {
		return nil
	}
	p, _ := a.parentalRuntimeSnapshot().CurrentProfile()
	a.publishUIMessage(p.Name, fmt.Sprintf(smartLocalized(a.boxLanguage() == "de", "That is not in the library of %s.", "Das ist nicht in der Bibliothek von %s."), p.Name), 5000, "not_in_library")
	return errOutsideLibrary
}

// childColors gives every child a colour, chosen or the first free one.
func childColors(profiles map[string]store.ParentalProfile, libs store.ChildLibraries) map[string]string {
	out, used := map[string]string{}, map[string]bool{}
	ids := make([]string, 0, len(profiles))
	for id := range profiles {
		ids = append(ids, id)
		if c := libs.Children[id].Color; c != "" {
			out[id], used[c] = c, true
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if out[id] != "" {
			continue
		}
		out[id] = store.ProfileColors[0]
		for _, c := range store.ProfileColors {
			if !used[c] {
				out[id], used[c] = c, true
				break
			}
		}
	}
	return out
}

func freeColor(taken map[string]string) string {
	for _, c := range store.ProfileColors {
		free := true
		for _, used := range taken {
			free = free && used != c
		}
		if free {
			return c
		}
	}
	return store.ProfileColors[0]
}

type childInput struct {
	Action   string   `json:"action"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Color    string   `json:"color"`
	CopyFrom string   `json:"copy_from"` // "" empty, "box" or a profile
	Own      *bool    `json:"own"`
	Add      []string `json:"add"` // "row:", "item:", "sub:" or "hide:" with the ID
	Remove   []string `json:"remove"`
	Private  bool     `json:"private"` // Add is new and only for this child
	RowID    string   `json:"row_id"`
	Mode     string   `json:"mode"`
}

// touchesPodcasts tells whether other episodes may have to be kept now.
func (in childInput) touchesPodcasts() bool {
	rows := func(keys []string) bool {
		return slices.ContainsFunc(keys, func(key string) bool { return strings.HasPrefix(key, "row:") })
	}
	switch in.Action {
	case "podcast", "restore", "own":
		return true
	case "create":
		return in.CopyFrom != ""
	}
	return in.Action == "assign" && (rows(in.Add) || rows(in.Remove))
}

// libraryStock is everything a library can choose from.
type libraryStock struct {
	rows  []HomeRowConfig
	items []store.SpotifyContentItem
	subs  []string
	plan  map[string]store.SpotifySubscription
}

func (a *API) libraryStock() (libraryStock, error) {
	var s libraryStock
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return s, err
	}
	for _, c := range nav.Categories {
		for _, r := range c.Rows {
			s.rows = append(s.rows, HomeRowConfig{ID: r.ID, Provider: r.Provider})
		}
	}
	if s.items, err = a.Store.ListAllSpotifyContentItems(); err != nil {
		return s, err
	}
	cfg, err := a.Store.LoadSpotifySmartSync()
	if err != nil {
		return s, err
	}
	s.subs = subscriptionIDs(cfg)
	s.plan, err = a.Store.SpotifySubscriptions()
	return s, err
}

func (s libraryStock) has(key string) bool {
	kind, ref, _ := strings.Cut(key, ":")
	switch kind {
	case "row":
		return slices.ContainsFunc(s.rows, func(r HomeRowConfig) bool { return r.ID == ref })
	case "item":
		return slices.ContainsFunc(s.items, func(i store.SpotifyContentItem) bool { return i.ID == ref })
	case "sub":
		return slices.Contains(s.subs, ref)
	}
	return false
}

// choose writes what the view shows into the lists of a library of its own.
// What a subscription delivers stays with the subscription.
func (s libraryStock) choose(view *childView, from store.ChildLibrary, private []string, p *store.ParentalProfile, lib *store.ChildLibrary) {
	lib.Own, lib.Subscriptions, lib.Hidden = true, nil, nil
	p.LibraryRestricted, p.SpotifyRestricted, p.LibraryRows, p.SpotifyItems = true, true, nil, nil
	if view != nil && view.own {
		lib.Subscriptions, lib.Hidden = slices.Clone(from.Subscriptions), slices.Clone(from.Hidden)
	} else if view == nil || view.items == nil {
		for _, key := range s.subs {
			if !slices.Contains(private, "sub:"+key) || view == nil {
				lib.Subscriptions = append(lib.Subscriptions, key)
			}
		}
	}
	delivered := map[string]bool{}
	for _, key := range lib.Subscriptions {
		for _, item := range s.plan[key].Items {
			delivered[spotifyItemID(item)] = true
		}
	}
	for _, r := range s.rows {
		if view.row(r.ID) {
			p.LibraryRows = append(p.LibraryRows, r.ID)
		}
	}
	for _, item := range s.items {
		if view.item(item.ID) && !delivered[item.ID] {
			p.SpotifyItems = append(p.SpotifyItems, item.ID)
		}
	}
}

func (s libraryStock) prune(state *store.ParentalRuntimeState, libs *store.ChildLibraries, id string) {
	p, lib := state.Profiles[id], libs.Children[id]
	p.LibraryRows = slices.DeleteFunc(p.LibraryRows, func(row string) bool { return !s.has("row:" + row) })
	p.SpotifyItems = slices.DeleteFunc(p.SpotifyItems, func(item string) bool { return !s.has("item:" + item) })
	lib.Subscriptions = slices.DeleteFunc(lib.Subscriptions, func(key string) bool { return !s.has("sub:" + key) })
	for row := range lib.Podcasts {
		if !s.has("row:" + row) {
			delete(lib.Podcasts, row)
		}
	}
	libs.Private = slices.DeleteFunc(libs.Private, func(key string) bool { return !s.has(key) })
	state.Profiles[id], libs.Children[id] = p, lib
}

func newChildID(name string, taken func(string) bool) string {
	base := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(name))
	if base = base[:min(len(base), 24)]; base == "" || base == "box" {
		base = "kind"
	}
	id := base
	for n := 2; taken(id); n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	return id
}

func freeChildName(state store.ParentalRuntimeState, id, name string) error {
	if !store.ValidParentalProfileName(name) || strings.EqualFold(name, "box") {
		return errors.New("invalid name")
	}
	for key, p := range state.Profiles {
		if key != id && strings.EqualFold(p.Name, name) {
			return errors.New("duplicate profile name")
		}
	}
	return nil
}

func (a *API) changeChild(in childInput) (string, error) {
	if a.Store == nil {
		return "", errors.New("store unavailable")
	}
	a.profileSwitchMu.Lock()
	defer a.profileSwitchMu.Unlock()
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	current, err := a.childLibraries()
	if err != nil {
		return "", err
	}
	stock, err := a.libraryStock()
	if err != nil {
		return "", err
	}
	state, libs := parentalRuntimeClone(a.loadParentalRuntimeLocked()), current.Clone()
	id := in.ID
	p, known := state.Profiles[id]
	lib := libs.Children[id].Clone()
	binned, inBin := libs.Bin[id]
	if !known && in.Action != "create" && in.Action != "restore" && in.Action != "purge" {
		return "", errors.New("unknown profile")
	}
	var purged []string
	switch in.Action {
	case "create":
		if len(state.Profiles) >= store.MaxParentalProfiles {
			return "", errors.New("profile limit reached")
		}
		if err := freeChildName(state, "", in.Name); err != nil {
			return "", err
		}
		id = newChildID(in.Name, func(id string) bool {
			_, used := state.Profiles[id]
			_, old := libs.Bin[id]
			return used || old
		})
		// The settings come from the copied child, else from the active one.
		source := in.CopyFrom
		if source == "" {
			source = state.ActiveProfile
		}
		from, ok := state.Profiles[source]
		if in.CopyFrom != "" && in.CopyFrom != "box" && !ok {
			return "", errors.New("unknown profile")
		}
		from = store.CloneParentalProfile(from)
		p = store.NormalizeParentalProfile(store.ParentalProfile{Name: in.Name, Appearance: from.Appearance, QuietWindows: from.QuietWindows, ListeningLimits: from.ListeningLimits, GameLimits: from.GameLimits})
		p.Photos.Shared, p.Photos.Independent, p.Photos.Limits = from.Photos.Shared, from.Photos.Independent, from.Photos.Clone().Limits
		lib.Color = freeColor(childColors(state.Profiles, libs))
		if in.CopyFrom == "" {
			lib.Own, p.LibraryRestricted, p.SpotifyRestricted = true, true, true
			for _, r := range stock.rows {
				if r.Provider == "local-library" || r.Provider == "nas-library" {
					p.LibraryRows = append(p.LibraryRows, r.ID)
				}
			}
		} else {
			sourceLib := libs.Children[in.CopyFrom]
			stock.choose(a.childView(state, in.CopyFrom), sourceLib, libs.Private, &p, &lib)
			lib.Podcasts = sourceLib.Clone().Podcasts
		}
	case "color":
		for other, color := range childColors(state.Profiles, libs) {
			if other != id && color == in.Color {
				return "", errors.New("another child has this colour")
			}
		}
		lib.Color = in.Color
	case "own":
		if in.Own == nil {
			return "", errors.New("missing library mode")
		}
		if *in.Own && !ownLibrary(p, lib) {
			stock.choose(a.childView(state, id), lib, libs.Private, &p, &lib)
		} else if !*in.Own {
			lib.Own, lib.Subscriptions, lib.Hidden = false, nil, nil
			p.LibraryRestricted, p.SpotifyRestricted, p.LibraryRows, p.SpotifyItems = false, false, nil, nil
		}
	case "assign":
		if !ownLibrary(p, lib) {
			return "", errors.New("this child has no library of its own")
		}
		list := func(key string) (*[]string, string) {
			kind, ref, _ := strings.Cut(key, ":")
			switch kind {
			case "row":
				return &p.LibraryRows, ref
			case "item":
				return &p.SpotifyItems, ref
			case "sub":
				return &lib.Subscriptions, ref
			case "hide":
				return &lib.Hidden, ref
			}
			return nil, ""
		}
		for _, key := range in.Remove {
			target, ref := list(key)
			if target == nil || ref == "" {
				return "", errors.New("invalid library entry")
			}
			*target = slices.DeleteFunc(*target, func(v string) bool { return v == ref })
		}
		for _, key := range in.Add {
			target, ref := list(key)
			hide := strings.HasPrefix(key, "hide:")
			if target == nil || ref == "" || !hide && !stock.has(key) {
				return "", errors.New("unknown library entry")
			}
			if !slices.Contains(*target, ref) {
				*target = append(*target, ref)
			}
			if in.Private && !hide && !slices.Contains(libs.Private, key) {
				libs.Private = append(libs.Private, key)
			}
		}
	case "podcast":
		if !slices.ContainsFunc(stock.rows, func(r HomeRowConfig) bool { return r.ID == in.RowID && r.Provider == "podcast" }) || in.Mode != "" && !store.ValidPodcastOfflineMode(in.Mode) {
			return "", errors.New("invalid podcast setting")
		}
		if delete(lib.Podcasts, in.RowID); in.Mode != "" {
			lib.Podcasts[in.RowID] = in.Mode
		}
	case "restore":
		if !inBin || known {
			return "", errors.New("this child is not in the bin")
		}
		if len(state.Profiles) >= store.MaxParentalProfiles {
			return "", errors.New("profile limit reached")
		}
		p, lib = store.NormalizeParentalProfile(binned.Profile), binned.Library
		if in.Name != "" {
			p.Name = in.Name
		}
		if err := freeChildName(state, id, p.Name); err != nil {
			return "", err
		}
		delete(libs.Bin, id)
	case "purge":
		if !inBin || known {
			return "", errors.New("this child is not in the bin")
		}
		delete(libs.Bin, id)
		purged = []string{id}
	default:
		return "", errors.New("invalid action")
	}
	if purged == nil {
		if len(p.LibraryRows) > store.MaxProfileRows {
			return "", fmt.Errorf("maximum of %d media rows", store.MaxProfileRows)
		}
		state.Profiles[id], libs.Children[id] = p, lib
		stock.prune(&state, &libs, id)
		if err := state.Profiles[id].Validate(); err != nil {
			return "", err
		}
	}
	if err := libs.Validate(); err != nil {
		return "", err
	}
	if err := a.saveChildren(state, libs, purged...); err != nil {
		return "", errors.New("could not save the library")
	}
	a.parentalRuntime = state
	return id, nil
}

func (a *API) clockTrusted(now time.Time) bool {
	a.alarms.mu.Lock()
	defer a.alarms.mu.Unlock()
	return a.alarmClockTrustedLocked(now)
}

// removedAt is empty while the box does not know the time: the 30 days then
// begin with the first check that does.
func (a *API) removedAt(now time.Time) string {
	if !a.clockTrusted(now) {
		return ""
	}
	return now.UTC().Format(time.RFC3339)
}

// purgeChildBin removes children for good after 30 days. A box without a
// clock of its own must know the time first.
func (a *API) purgeChildBin(now time.Time) {
	libs, err := a.childLibraries()
	if err != nil || len(libs.Bin) == 0 || !a.clockTrusted(now) {
		return
	}
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	if libs, err = a.childLibraries(); err != nil {
		return
	}
	state, next := a.loadParentalRuntimeLocked(), libs.Clone()
	var purged []string
	started := false
	for id, b := range libs.Bin {
		if _, used := state.Profiles[id]; used {
			delete(next.Bin, id) // an older release used the name again
			continue
		}
		removed, err := time.Parse(time.RFC3339, b.Removed)
		if err != nil {
			b.Removed = now.UTC().Format(time.RFC3339)
			next.Bin[id], started = b, true
		} else if now.Sub(removed) >= store.ChildBinDays*24*time.Hour {
			delete(next.Bin, id)
			purged = append(purged, id)
		}
	}
	if len(next.Bin) == len(libs.Bin) && !started {
		return
	}
	if err := a.saveChildren(state, next, purged...); err != nil {
		log.Printf("bin of the children: %v", err)
	}
}

type childSummary struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Color         string            `json:"color"`
	Own           bool              `json:"own"`
	Rows          []string          `json:"rows"`
	Items         []string          `json:"items"`
	Subscriptions []string          `json:"subscriptions"`
	Hidden        []string          `json:"hidden"`
	Podcasts      map[string]string `json:"podcasts"`
}

type binnedSummary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Removed string `json:"removed"`
}

func (a *API) childrenView() (map[string]any, error) {
	r := a.parentalRuntimeSnapshot()
	libs, err := a.childLibraries()
	if err != nil {
		return nil, err
	}
	stock, err := a.libraryStock()
	if err != nil {
		return nil, err
	}
	colors := childColors(r.Profiles, libs)
	children, bin := []childSummary{}, []binnedSummary{}
	used := map[string]bool{}
	open := false // somebody sees everything that is not private
	list := func(v []string) []string { return append([]string{}, v...) }
	for id, p := range r.Profiles {
		lib := libs.Children[id].Clone()
		children = append(children, childSummary{ID: id, Name: p.Name, Color: colors[id], Own: ownLibrary(p, lib), Rows: list(p.LibraryRows), Items: list(p.SpotifyItems), Subscriptions: list(lib.Subscriptions), Hidden: list(lib.Hidden), Podcasts: lib.Podcasts})
		open = open || !p.LibraryRestricted
		for _, v := range p.LibraryRows {
			used["row:"+v] = true
		}
		for _, v := range p.SpotifyItems {
			used["item:"+v] = true
		}
		for _, v := range lib.Subscriptions {
			used["sub:"+v] = true
		}
	}
	for id, b := range libs.Bin {
		bin = append(bin, binnedSummary{ID: id, Name: b.Profile.Name, Removed: b.Removed})
	}
	sort.Slice(children, func(i, j int) bool { return children[i].ID < children[j].ID })
	sort.Slice(bin, func(i, j int) bool { return bin[i].ID < bin[j].ID })
	// Added for one child and in nobody's library any more: the parents may
	// remove these from the box.
	unused := []string{}
	for _, key := range libs.Private {
		if !used[key] && stock.has(key) {
			unused = append(unused, key)
		}
	}
	return map[string]any{"active": r.ActiveProfile, "children": children, "bin": bin, "bin_days": store.ChildBinDays, "colors": store.ProfileColors, "private": list(libs.Private), "unused": unused, "max_profiles": store.MaxParentalProfiles}, nil
}

func (a *API) registerChildLibraryRoutes(mux *http.ServeMux) {
	ready := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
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
	answer := func(w http.ResponseWriter, id string) {
		v, err := a.childrenView()
		if err != nil {
			haV1Error(w, 503, "unavailable", "Libraries unavailable")
			return
		}
		if id != "" {
			v["id"] = id
		}
		jsonResponse(w, 200, v)
	}
	mux.HandleFunc("GET /api/admin/parental/children", func(w http.ResponseWriter, r *http.Request) {
		if ready(w, r) {
			answer(w, "")
		}
	})
	mux.HandleFunc("POST /api/admin/parental/children", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w, r) {
			return
		}
		var in childInput
		if !haV1ParseLimit(w, r, &in, 384*1024) {
			return
		}
		id, err := a.changeChild(in)
		if err != nil {
			haV1Error(w, 400, "invalid", err.Error())
			return
		}
		if in.touchesPodcasts() {
			a.refreshConfiguredPodcastCaches()
		}
		answer(w, id)
	})
}

// A backup brings back the children it knows. The others go into the bin
// with all they have, instead of vanishing.
type keptChild struct {
	id    string
	child store.BinnedChild
	data  store.ProfileArchiveData
}

func (a *API) keepChildren(now time.Time) []keptChild {
	removed := a.removedAt(now)
	r := a.parentalRuntimeSnapshot()
	libs, err := a.childLibraries()
	if err != nil {
		log.Printf("restore: libraries of the children: %v", err)
	}
	var out []keptChild
	keep := func(id string, b store.BinnedChild) {
		data, err := a.Store.ExportProfileData(id)
		if err != nil {
			log.Printf("restore: progress of a child cannot be kept: %v", err)
			data = store.ProfileArchiveData{}
		}
		out = append(out, keptChild{id, b, data})
	}
	for id, p := range r.Profiles {
		keep(id, store.BinnedChild{Profile: store.CloneParentalProfile(p), Library: libs.Children[id].Clone(), Removed: removed})
	}
	for id, b := range libs.Bin {
		if _, used := r.Profiles[id]; !used {
			keep(id, b)
		}
	}
	return out
}

func (a *API) binMissingChildren(kept []keptChild) {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	r := a.loadParentalRuntimeLocked()
	for _, k := range kept {
		libs, err := a.childLibraries()
		if err != nil {
			log.Printf("restore: libraries of the children: %v", err)
			return
		}
		_, used := r.Profiles[k.id]
		if _, binned := libs.Bin[k.id]; used || binned {
			continue
		}
		next := libs.Clone()
		next.Bin[k.id] = k.child
		if err := a.Store.SaveBinnedChild(next, k.id, k.data); err != nil {
			// Better without its progress than not at all.
			log.Printf("restore: progress of a child cannot be kept: %v", err)
			if err = a.Store.SaveBinnedChild(next, k.id, store.ProfileArchiveData{}); err != nil {
				log.Printf("restore: a child cannot be kept in the bin: %v", err)
				continue
			}
		}
		a.childLibs.forget()
	}
}

// keepDropped is called before the subscriptions change. What one of them no
// longer delivers stays on the box until a parent decides; until then it
// stays with the children who have the subscription, and out of the sight of
// the others if it came for single children only. That also holds for an
// entry Smart Sync gave up because a parent edited it or the account changed;
// owned lists its entries before.
func (a *API) keepDropped(before, after map[string]store.SpotifySubscription, owned map[string]bool) error {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	saved, err := a.childLibraries()
	if err != nil {
		return err
	}
	if len(saved.Children) == 0 {
		return nil
	}
	stock, err := a.libraryStock()
	if err != nil {
		return err
	}
	ownedNow, err := a.Store.SpotifySyncOwned()
	if err != nil {
		return err
	}
	state, libs := parentalRuntimeClone(a.loadParentalRuntimeLocked()), saved.Clone()
	private := func(key string) bool { return slices.Contains(libs.Private, "sub:"+key) }
	shared := map[string]bool{} // also delivered for everybody
	for _, plan := range []map[string]store.SpotifySubscription{before, after} {
		for key, sub := range plan {
			if !private(key) {
				for _, item := range sub.Items {
					shared[item] = true
				}
			}
		}
	}
	changed := false
	for key, old := range before {
		now, exists := after[key]
		for _, item := range old.Items {
			id := spotifyItemID(item)
			delivered := slices.Contains(now.Items, item)
			if delivered && ownedNow[id] || !stock.has("item:"+id) {
				continue
			}
			if entry := "item:" + id; private(key) && owned[id] && !shared[item] && !slices.Contains(libs.Private, entry) {
				libs.Private, changed = append(libs.Private, entry), true
			}
			if delivered {
				continue
			}
			for child, lib := range libs.Children {
				p, ok := state.Profiles[child]
				if !ok || !slices.Contains(lib.Subscriptions, key) || slices.Contains(lib.Hidden, item) || slices.Contains(p.SpotifyItems, id) || len(p.SpotifyItems) >= 2000 {
					continue
				}
				p.SpotifyItems = append(p.SpotifyItems, id)
				state.Profiles[child], changed = p, true
			}
		}
		if exists {
			continue
		}
		// Subscribed again later, it is a new decision.
		same := func(v string) bool { return v == key }
		for child, lib := range libs.Children {
			if slices.Contains(lib.Subscriptions, key) {
				lib.Subscriptions = slices.DeleteFunc(lib.Subscriptions, same)
				libs.Children[child], changed = lib, true
			}
		}
		if private(key) {
			libs.Private = slices.DeleteFunc(libs.Private, func(v string) bool { return v == "sub:"+key })
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := a.saveChildren(state, libs); err != nil {
		return err
	}
	a.parentalRuntime = state
	return nil
}
