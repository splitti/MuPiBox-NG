package classicmigration

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"mupibox/internal/store"
)

// content is an NG library built from one or more Classic libraries.
type content struct {
	Navigation store.Navigation
	spotify    []store.SpotifyContentItem
	radios     []store.RadioStation
	external   []store.ExternalContentItem

	categories  map[string]int    // Classic category -> index in Navigation
	groups      map[string]string // category, provider and owner -> collecting row
	spotifyRows map[string]string // "album:<id>" -> row
	itemRows    map[string]string // single item -> its row
}

// allowlist names what one user's own Classic library contained.
type allowlist struct {
	rows, spotify []string
	podcasts      map[string]string // offline episodes per row
	seen          map[string]bool
}

func (a *allowlist) row(id string) {
	if !a.seen["row "+id] {
		a.seen["row "+id] = true
		a.rows = append(a.rows, id)
	}
}
func (a *allowlist) item(id string) {
	if !a.seen["item "+id] {
		a.seen["item "+id] = true
		a.spotify = append(a.spotify, id)
	}
}

// podcastOffline is the next step NG offers for keeping that many episodes.
func podcastOffline(v any) string {
	n, _ := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(v)), 64)
	switch {
	case !(n >= 1):
		return "off"
	case n <= 1:
		return "1"
	case n <= 3:
		return "3"
	case n <= 5:
		return "5"
	}
	return "10"
}

func localRow(top string) string { return "classic-local-" + top }

// localRoots lists the Classic media folders that contain audio.
func localRoots(media []MediaFile) []string {
	var roots []string
	for _, top := range []string{"audiobook", "music", "other"} {
		for _, f := range media {
			if strings.HasPrefix(f.Relative, top+"/") && isAudio(f.Relative) {
				roots = append(roots, top)
				break
			}
		}
	}
	return roots
}

func (c *content) init() {
	if c.categories == nil {
		c.categories, c.groups = map[string]int{}, map[string]string{}
		c.spotifyRows, c.itemRows = map[string]string{}, map[string]string{}
	}
}

func (c *content) category(name string) *store.Category {
	c.init()
	index, ok := c.categories[name]
	if !ok {
		index = len(c.Navigation.Categories)
		c.categories[name] = index
		c.Navigation.Categories = append(c.Navigation.Categories, store.Category{ID: fmt.Sprintf("classic-category-%d", index+1), Labels: label(name), SortMode: "manual"})
	}
	return &c.Navigation.Categories[index]
}

// Classic builds its local library dynamically from the media folders.
// addLocalRow adds a local browser for one of them, even if data.json
// contains no explicit local entries.
func (c *content) addLocalRow(top string) {
	category := c.category(top)
	category.Rows = append(category.Rows, store.Row{ID: localRow(top), Provider: "local-library", SourceType: "path", SourceRef: top, Labels: label("Local"), SortMode: "manual"})
}

// add converts the entries of one Classic library. The active user (owner "")
// comes first and decides the order. Entries another user shares with an
// earlier one are not added twice. Radio stations cannot be filtered per
// profile, so every further user gets rows of their own for them. Local
// entries below the folders in covered need no row of their own.
func (c *content) add(data []map[string]any, owner, ownerName string, covered []string, skipped map[string]int) (allowlist, int) {
	allow := allowlist{seen: map[string]bool{}, podcasts: map[string]string{}}
	converted := 0
	c.init()
	for i, m := range data {
		category := first(val(m, "category_override"), val(m, "category"), "other")
		name := first(val(m, "title"), val(m, "artist_override"), val(m, "artist"))
		row := store.Row{ID: fmt.Sprintf("classic-row-%d", i+1), SortMode: "manual"}
		if owner != "" {
			row.ID = fmt.Sprintf("classic-row-%s-%d", owner, i+1)
		}
		var sp store.SpotifyContentItem
		var radio store.RadioStation
		var external store.ExternalContentItem
		switch val(m, "type") {
		case "spotify":
			types := []struct{ k, t string }{{"id", "album"}, {"playlistid", "playlist"}, {"artistid", "artist"}, {"showid", "show"}}
			hits := 0
			for _, t := range types {
				if v := val(m, t.k); v != "" {
					hits++
					sp.ProviderType = t.t
					sp.ProviderID = v
				}
			}
			if hits != 1 || val(m, "audiobookid") != "" || val(m, "query") != "" || !spotifyID.MatchString(sp.ProviderID) {
				skipped["spotify_unsupported"]++
				continue
			}
			key := sp.ProviderType + ":" + sp.ProviderID
			if shared, ok := c.spotifyRows[key]; ok {
				if owner == "" {
					skipped["spotify_duplicate_binding"]++
				} else {
					allow.row(shared)
					allow.item(spotifyItemID(sp))
					converted++
				}
				continue
			}
			row.Provider = "spotify"
			name = first(name, sp.ProviderID)
			sp.ProviderName = name
			sp.DisplayName = name
			sp.ProviderURI = "spotify:" + key
		case "radio":
			radio.StreamURL = val(m, "id")
			if !httpURL(radio.StreamURL) || name == "" {
				skipped["radio_invalid"]++
				continue
			}
			row.Provider = "radio"
			radio.Name = name
			radio.DisplayName = name
		case "rss":
			row.SourceRef = val(m, "id")
			if !httpURL(row.SourceRef) {
				skipped["rss_unsupported"]++
				continue
			}
			row.Provider = "podcast"
			row.SourceType = "feed"
			row.OfflineCacheMode = podcastOffline(m["offline"])
			name = first(name, "Podcast")
		case "audible":
			id := val(m, "id")
			if val(m, "audibleKind") != "book" || !audibleID.MatchString(id) {
				skipped["audible_unsupported"]++
				continue
			}
			row.Provider, row.SourceType, row.SourceRef = "audible", "book", id
			name = first(name, id)
		case "tidal":
			id, kind := val(m, "id"), val(m, "tidalKind")
			if !(kind == "playlist" && tidalPlaylist.MatchString(id)) && !((kind == "album" || kind == "artist" || kind == "track") && tidalNumeric.MatchString(id)) {
				skipped["tidal_unsupported"]++
				continue
			}
			row.Provider, row.SourceType, row.SourceRef = "tidal", kind, id
			name = first(name, id)
		case "jellyfin":
			id, kind := val(m, "id"), val(m, "jellyfinKind")
			if !jellyfinID.MatchString(id) || (kind != "album" && kind != "artist" && kind != "playlist" && kind != "track") {
				skipped["jellyfin_unsupported"]++
				continue
			}
			row.Provider = "jellyfin"
			name = first(name, id)
			external = store.ExternalContentItem{RowID: row.ID, Provider: "jellyfin", MediaType: kind, ProviderID: id, ProviderURI: "jellyfin://" + kind + "/" + id, Name: name, Subtitle: val(m, "artist"), Source: "Jellyfin"}
		case "library":
			row.SourceRef = val(m, "libraryPath")
			if !safePath(row.SourceRef) || len(row.SourceRef) > 2048 {
				skipped["local_path_invalid"]++
				continue
			}
			if top, _, _ := strings.Cut(row.SourceRef, "/"); slices.Contains(covered, top) {
				converted++
				continue
			}
			row.Provider = "local-library"
			row.SourceType = "path"
			name = first(name, path.Base(row.SourceRef))
		default:
			skipped["unsupported_type"]++
			continue
		}
		converted++
		row.Labels = label(name)
		if row.Provider == "spotify" || row.Provider == "radio" {
			// Group by original category and provider, preserving original item order.
			target := c.category(category)
			key := category + "\x00" + row.Provider
			if row.Provider == "radio" {
				key += "\x00" + owner
			}
			id, exists := c.groups[key]
			if !exists {
				id = row.ID
				c.groups[key] = id
				row.Labels = label(row.Provider)
				if row.Provider == "radio" && ownerName != "" {
					row.Labels = label(row.Provider + " · " + ownerName)
				}
				target.Rows = append(target.Rows, row)
			}
			allow.row(id)
			if row.Provider == "spotify" {
				sp.RowID = id
				c.spotify = append(c.spotify, sp)
				c.spotifyRows[sp.ProviderType+":"+sp.ProviderID] = id
				allow.item(spotifyItemID(sp))
			} else {
				radio.RowID = id
				c.radios = append(c.radios, radio)
			}
			continue
		}
		key := row.Provider + "\x00" + row.SourceType + "\x00" + row.SourceRef + "\x00" + external.ProviderURI
		if shared, ok := c.itemRows[key]; ok && owner != "" {
			allow.row(shared)
			if row.Provider == "podcast" {
				allow.podcasts[shared] = row.OfflineCacheMode
			}
			continue
		}
		c.itemRows[key] = row.ID
		allow.row(row.ID)
		if row.Provider == "podcast" {
			allow.podcasts[row.ID] = row.OfflineCacheMode
		}
		target := c.category(category)
		target.Rows = append(target.Rows, row)
		if external.Provider != "" {
			c.external = append(c.external, external)
		}
	}
	return allow, converted
}

// spotifyItemID is the ID the store gives an item (InsertSpotifyContentItem).
func spotifyItemID(sp store.SpotifyContentItem) string {
	return "spotify-" + sp.ProviderType + "-" + sp.ProviderID
}
