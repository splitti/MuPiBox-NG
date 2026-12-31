package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"mupibox/internal/store"
)

// A tile of this type stands for a whole part of the Music Assistant library,
// for example all albums. New titles appear without another assignment. The
// provider ID is "albums:all" or "albums:favorites"; inside a long list
// "albums:all:A" names the titles that start with A.
const maLibraryType = "library"

const (
	maLibraryPage     = 250
	maLibraryMax      = 10000 // titles kept of one list
	maLibraryMaxAge   = 10 * time.Minute
	maLibraryLoadTime = 5 * time.Minute
	// Longer lists are divided by first letter: the display builds every entry
	// it gets, and a child cannot find anything in a list of a thousand.
	maLibraryGroupOver = 200
)

// maLibraryKinds are the parts of the library and the media type in them.
var maLibraryKinds = map[string]string{
	"albums": "album", "artists": "artist", "playlists": "playlist", "audiobooks": "audiobook",
}

type maLibraryRef struct{ kind, scope, group string }

func parseMALibraryRef(id string) (maLibraryRef, error) {
	parts := strings.SplitN(id, ":", 3)
	if len(parts) < 2 || maLibraryKinds[parts[0]] == "" || (parts[1] != "all" && parts[1] != "favorites") {
		return maLibraryRef{}, errors.New("unknown part of the Music Assistant library")
	}
	ref := maLibraryRef{kind: parts[0], scope: parts[1]}
	if len(parts) == 3 {
		if ref.group = parts[2]; ref.group == "" {
			return maLibraryRef{}, errors.New("unknown part of the Music Assistant library")
		}
	}
	return ref, nil
}

func (r maLibraryRef) list() string { return r.kind + ":" + r.scope }

// checkMALibraryItem completes a library tile before it is stored. Everything
// else passes unchanged.
func checkMALibraryItem(item *store.ExternalContentItem) error {
	if item.Provider != "music-assistant" || strings.TrimSpace(item.MediaType) != maLibraryType {
		return nil
	}
	ref, err := parseMALibraryRef(strings.TrimSpace(item.ProviderID))
	if err != nil {
		return err
	}
	if ref.group != "" {
		return errors.New("a single letter cannot be assigned")
	}
	item.ProviderID, item.ProviderURI, item.Source = ref.list(), "library://"+ref.kind+"/"+ref.scope, "library"
	return nil
}

type maLibraryList struct {
	items   []spotifyChild
	at      time.Time // zero until the first complete load
	err     error     // of the last load
	loading chan struct{}
}

type maLibraryCache struct {
	mu     sync.Mutex
	server string // lists of another server or account are worthless
	lists  map[string]*maLibraryList
	turn   sync.Mutex // one list at a time
}

func maLibraryServer(cfg store.RemoteMediaProviderSettings, token string) string {
	sum := sha256.Sum256([]byte(cfg.ServerURL + "\n" + token))
	return hex.EncodeToString(sum[:8])
}

// maLibraryItems returns one part of the library. A list that is already here
// is shown at once and renewed in the background when it is old. The first
// load goes on when the caller gives up, so the next attempt finds the list.
func (a *API) maLibraryItems(ctx context.Context, ref maLibraryRef) ([]spotifyChild, error) {
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return nil, err
	}
	server, c := maLibraryServer(cfg, token), &a.maLibrary
	c.mu.Lock()
	if c.server != server || c.lists == nil {
		c.server, c.lists = server, map[string]*maLibraryList{}
	}
	list := c.lists[ref.list()]
	if list == nil {
		list = &maLibraryList{}
		c.lists[ref.list()] = list
	}
	if age := time.Since(list.at); list.loading == nil && (age < 0 || age >= maLibraryMaxAge) {
		done := make(chan struct{})
		list.loading = done
		a.runBackground(func(background context.Context) {
			c.turn.Lock()
			load, cancel := context.WithTimeout(background, maLibraryLoadTime)
			items, err := loadMALibrary(load, cfg.ServerURL, token, ref)
			cancel()
			c.turn.Unlock()
			c.mu.Lock()
			if list.err = err; err == nil {
				list.items, list.at = items, time.Now()
			}
			list.loading = nil
			c.mu.Unlock()
			close(done)
			if err != nil {
				log.Printf("Music Assistant library %s: %v", ref.list(), err)
				return
			}
			a.coverMALibraryTiles(ref, items)
		})
	}
	items, known, loading := list.items, !list.at.IsZero(), list.loading
	c.mu.Unlock()
	if known {
		return items, nil
	}
	select {
	case <-loading:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if list.at.IsZero() {
		return nil, list.err
	}
	return list.items, nil
}

func loadMALibrary(ctx context.Context, serverURL, token string, ref maLibraryRef) ([]spotifyChild, error) {
	items, seen := []spotifyChild{}, map[string]bool{}
	for offset := 0; ; {
		args := map[string]any{"limit": maLibraryPage, "offset": offset, "order_by": "sort_name"}
		if ref.scope == "favorites" {
			// Never false: that asks for the titles somebody dislikes.
			args["favorite"] = true
		}
		if ref.kind == "artists" {
			args["album_artists_only"] = true // no guests without an album
		}
		var rows []maMediaItem
		if err := maCall(ctx, serverURL, token, "music/"+ref.kind+"/library_items", args, &rows); err != nil {
			return nil, err
		}
		fresh := false
		for _, row := range rows {
			child, ok := maChild(row, maLibraryKinds[ref.kind])
			if !ok || seen[child.ProviderURI] {
				continue
			}
			seen[child.ProviderURI], fresh = true, true
			items = append(items, child)
		}
		offset += len(rows)
		if len(rows) < maLibraryPage || !fresh {
			break
		}
		if len(items) >= maLibraryMax {
			log.Printf("Music Assistant library %s: only the first %d titles are shown", ref.list(), len(items))
			break
		}
	}
	slices.SortStableFunc(items, func(x, y spotifyChild) int { return compareNaturalTitle(x.Name, y.Name) })
	return items, nil
}

// maChild is one title of a Music Assistant list. The capabilities depend on
// the settings of the box and are filled in when the list is shown.
func maChild(item maMediaItem, fallbackType string) (spotifyChild, bool) {
	normalized := normalizeMAItem(item, fallbackType)
	if normalized.Name == "" || normalized.ProviderURI == "" {
		return spotifyChild{}, false
	}
	return spotifyChild{
		ProviderType: normalized.MediaType, ProviderID: normalized.ProviderID, ProviderURI: normalized.ProviderURI,
		Name: normalized.Name, Subtitle: normalized.Subtitle, Cover: normalized.Cover,
		DurationMS:       int64(item.Duration * 1000),
		ExternalProvider: "music-assistant", ExternalSource: normalized.Source,
		SpeechSourceType: "music-assistant-" + normalized.MediaType, SpeechSourceRef: normalized.ProviderURI,
	}, true
}

var maLibraryPlainLetters = strings.NewReplacer(
	"Ä", "A", "À", "A", "Á", "A", "Â", "A", "Ã", "A", "Å", "A", "Æ", "A", "Ç", "C",
	"È", "E", "É", "E", "Ê", "E", "Ë", "E", "Ì", "I", "Í", "I", "Î", "I", "Ï", "I", "Ñ", "N",
	"Ö", "O", "Ò", "O", "Ó", "O", "Ô", "O", "Õ", "O", "Ø", "O", "Œ", "O", "ß", "S", "ẞ", "S", "Š", "S",
	"Ü", "U", "Ù", "U", "Ú", "U", "Û", "U", "Ý", "Y", "Ž", "Z")

// maLibraryGroup is the letter a title is filed under.
func maLibraryGroup(name string) string {
	for _, r := range name {
		if unicode.IsDigit(r) {
			return "0-9"
		}
		if unicode.IsLetter(r) {
			return maLibraryPlainLetters.Replace(string(unicode.ToUpper(r)))
		}
	}
	return "#"
}

func (a *API) maLibraryChildren(ctx context.Context, providerID, sortMode string) (spotifyChildrenResponse, error) {
	resp := spotifyChildrenResponse{ParentType: maLibraryType, ParentID: providerID, Items: []spotifyChild{}, Complete: true}
	ref, err := parseMALibraryRef(providerID)
	if err != nil {
		return resp, err
	}
	all, err := a.maLibraryItems(ctx, ref)
	if err != nil {
		return resp, err
	}
	if ref.group == "" && len(all) > maLibraryGroupOver {
		resp.Items = maLibraryGroups(ref, all, strings.HasSuffix(sortMode, "_desc"))
		resp.Total = len(resp.Items)
		return resp, nil
	}
	cfg, _, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return resp, err
	}
	for _, child := range all { // the cached list itself is never changed
		if ref.group != "" && maLibraryGroup(child.Name) != ref.group {
			continue
		}
		child.Capabilities = musicAssistantAlbumCapabilities(cfg, child.ProviderType, child.ProviderURI)
		resp.Items = append(resp.Items, child)
	}
	if sortMode != "" && sortMode != "manual" {
		sortMusicAssistantAlbums(resp.Items, sortMode)
	}
	resp.Total = len(resp.Items)
	return resp, nil
}

func maLibraryGroups(ref maLibraryRef, items []spotifyChild, descending bool) []spotifyChild {
	index, groups, last := map[string]int{}, []spotifyChild{}, []string{}
	for _, item := range items {
		name := maLibraryGroup(item.Name)
		i, ok := index[name]
		if !ok {
			i = len(groups)
			index[name] = i
			groups = append(groups, spotifyChild{
				ProviderType: maLibraryType, ProviderID: ref.list() + ":" + name, Name: name, Subtitle: item.Name,
				ExternalProvider: "music-assistant", ExternalSource: "library",
				Capabilities: externalCapabilities("music-assistant", maLibraryType),
			})
			last = append(last, "")
		}
		if groups[i].Cover == "" {
			groups[i].Cover = item.Cover
		}
		last[i] = item.Name
	}
	for i := range groups {
		if last[i] != groups[i].Subtitle {
			groups[i].Subtitle += " – " + last[i]
		}
	}
	slices.SortStableFunc(groups, func(x, y spotifyChild) int {
		// Digits first, then letters, the rest at the end.
		if (x.Name == "#") != (y.Name == "#") {
			if x.Name == "#" {
				return 1
			}
			return -1
		}
		if descending {
			x, y = y, x
		}
		return strings.Compare(x.Name, y.Name)
	})
	return groups
}

// coverMALibraryTiles gives a library tile without a picture the first cover
// of its list.
func (a *API) coverMALibraryTiles(ref maLibraryRef, items []spotifyChild) {
	i := slices.IndexFunc(items, func(c spotifyChild) bool { return c.Cover != "" })
	if i < 0 || a.Store == nil {
		return
	}
	tiles, err := a.Store.ListAllExternalContentItems()
	if err != nil {
		return
	}
	for _, tile := range tiles {
		if tile.Provider == "music-assistant" && tile.MediaType == maLibraryType && tile.ProviderID == ref.list() &&
			tile.ArtworkURL == "" && tile.ArtworkCachePath == "" {
			_ = a.Store.UpdateExternalContentArtwork(tile.ID, items[i].Cover, "")
		}
	}
}

// maLibraryCounts tells the admin what the library contains. A part that the
// server does not know is left out.
func (a *API) maLibraryCounts(ctx context.Context) (map[string]int, error) {
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return nil, err
	}
	counts, failed := map[string]int{}, error(nil)
	for kind := range maLibraryKinds {
		for _, scope := range []string{"all", "favorites"} {
			args := map[string]any{"favorite_only": scope == "favorites"}
			if kind == "artists" {
				args["album_artists_only"] = true
			}
			var count int
			err := maCall(ctx, cfg.ServerURL, token, "music/"+kind+"/count", args, &count)
			var status *maStatusError
			var command *maCommandError
			if errors.As(err, &status) || errors.As(err, &command) {
				failed = err
				continue
			}
			if err != nil {
				return nil, err
			}
			counts[kind+":"+scope] = count
		}
	}
	if len(counts) == 0 {
		return nil, fmt.Errorf("read the Music Assistant library: %w", failed)
	}
	return counts, nil
}

func (a *API) registerMALibraryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/external/music-assistant/library", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), externalProviderTimeout)
		defer cancel()
		counts, err := a.maLibraryCounts(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"counts": counts})
	})
}

// maNames reads a list of people. Music Assistant sends plain names for some
// services and objects with a name for others.
type maNames []string

func (n *maNames) UnmarshalJSON(data []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil // an unknown form costs the subtitle, not the title
	}
	for _, entry := range raw {
		var name string
		if json.Unmarshal(entry, &name) != nil {
			var person struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(entry, &person) != nil {
				continue
			}
			name = person.Name
		}
		if name = strings.TrimSpace(name); name != "" {
			*n = append(*n, name)
		}
	}
	return nil
}
