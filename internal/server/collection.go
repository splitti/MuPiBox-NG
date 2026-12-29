package server

import (
	"fmt"
	"net/http"
	"strings"
)

// collectionBrowseItem deliberately embeds the normal HomeItem payload. A
// collection child therefore keeps exactly the same play/browse/resume target
// it has when collections are disabled. Name/provider_type are compatibility
// aliases for the shared intermediate browse UI.
type collectionBrowseItem struct {
	HomeItem
	Name           string `json:"name"`
	ProviderType   string `json:"provider_type"`
	CollectionItem bool   `json:"collection_item"`
}

type collectionBrowseResponse struct {
	ParentType string                 `json:"parent_type"`
	ParentID   string                 `json:"parent_id"`
	Items      []collectionBrowseItem `json:"items"`
	Complete   bool                   `json:"complete"`
	Total      int                    `json:"total"`
}

func (a *API) homeItemsForRow(row HomeRowConfig) []HomeItem {
	var items []HomeItem
	switch row.Provider {
	case "mixed-collection":
		items = a.mixedCollectionItems(row)
	case "local-library":
		items = a.localLibraryItems(row)
	case "nas-library":
		items = a.nasLibraryItems(row)
	case "resume-list":
		items = a.resumeItems(row)
	case "audible":
		items = a.audibleLibraryItems(row)
	case "spotify":
		items = a.spotifyContentItemsForRow(row)
	case "radio":
		items = a.radioItemsForRow(row)
	case "music-assistant", "jellyfin":
		items = a.externalContentItemsForRow(row)
	case absProvider:
		items = a.audiobookshelfItemsForRow(row)
	case "tidal":
		items = a.tidalHomeItemsForRow(row)
	case "podcast":
		items = a.podcastItemsForRow(row)
	case "ard-sounds":
		items = a.ardSoundsItemsForRow(row)
	case "tonstudio":
		items = a.tonstudioItemsForRow(row)
	case "gallery":
		items = a.galleryItemsForRow(row)
	case "random-playback":
		items = a.randomPlaybackItemsForRow(row)
	default:
		return []HomeItem{}
	}
	albumTap := a.localAlbumTapSettings()
	for i := range items {
		normalizeHomeItemTargets(&items[i])
		if b, ok := tileChoice(items[i]); ok {
			items[i].TileQuotaID = tileQuotaKey(b.Kind, b.Ref)
		}
		applyLocalAlbumHome(albumTap, &items[i])
		setHomeItemRequirement(&items[i])
	}
	return items
}

// rowIsCollection reports whether a row is rendered as one collection card.
// The built-in apps (piano, games, coloring book) are single launchers and are
// never grouped, whatever the stored flag says; Home() and the collection
// endpoint must agree on this.
func rowIsCollection(row HomeRowConfig) bool {
	switch row.Provider {
	case "piano", "tonstudio", "games", "coloring-book", "gallery", "random-playback":
		return false
	case "mixed-collection":
		return true
	}
	return row.Collection
}

func prepareCollectionChildren(row HomeRowConfig, items []HomeItem) []HomeItem {
	sortHomeItems(items, row.SortMode)
	if row.Provider == "local-library" || row.Provider == "nas-library" {
		for i := range items {
			if items[i].BrowseTarget != nil {
				items[i].BrowseTarget.SortMode = row.SortMode
			}
		}
	}
	if row.DisplayMode != "" && row.DisplayMode != "inherit" {
		for i := range items {
			items[i].DisplayMode = row.DisplayMode
		}
	}
	return items
}

func (a *API) collectionHomeItem(row HomeRowConfig, children []HomeItem) HomeItem {
	title := strings.TrimSpace(resolveLabel(row.Labels, a.boxLanguage()))
	if title == "" {
		title = "Sammlung"
	}
	cover := a.userMediaArtworkURL("collection", row.ID)
	offline, fresh := false, false
	requires := ""
	for _, child := range children {
		if cover == "" && strings.TrimSpace(child.Cover) != "" {
			cover = child.Cover
		}
		if child.OfflineAvailable {
			offline = true
		}
		// The dot for new episodes also shows on the card that holds them.
		fresh = fresh || child.Fresh
		setHomeItemRequirement(&child)
		requires = weakerRequirement(requires, child.Requires)
	}
	count := len(children)
	// A single artist is a library container, not just one album. Once its
	// cached catalog is available, display the selected album count instead.
	if len(children) == 1 && children[0].SpotifyBrowse != nil && children[0].SpotifyBrowse.ProviderType == "artist" {
		releases, _, _ := a.artistReleases(children[0].SpotifyBrowse.ProviderID)
		if len(releases) > 0 {
			count = 0
			for _, release := range releases {
				if !release.Hidden {
					count++
				}
			}
		}
	}
	item := HomeItem{
		ID:               "collection-" + row.ID,
		Kind:             "media-collection",
		Title:            title,
		Subtitle:         mediaCountLabel(a.boxLanguage(), count),
		Cover:            cover,
		Provider:         row.Provider,
		OfflineAvailable: offline,
		Fresh:            fresh,
		Requires:         requires,
		Capabilities:     CapabilitiesForKind("media-collection"),
		SpeechSourceType: "media",
		SpeechSourceRef:  row.ID,
		DisplayMode:      row.DisplayMode,
		CollectionBrowse: &CollectionBrowseTarget{RowID: row.ID},
	}
	normalizeHomeItemTargets(&item)
	// A collection with exactly one browsable child needs no additional
	// selection screen. Keep the collection card (label, artwork, RFID identity)
	// but open the child's browser directly. Playable leaves are not auto-played.
	if len(children) == 1 && children[0].Capabilities.CanBrowse && children[0].BrowseTarget != nil {
		childTarget := *children[0].BrowseTarget
		if childTarget.Provider != "" && childTarget.Type != "" && childTarget.Provider != "collection" {
			if childTarget.Provider == "spotify" && childTarget.Type == "artist" {
				childTarget.Source = row.ID
			}
			item.BrowseTarget = &childTarget
		}
	}
	return item
}

func (a *API) collectionRow(rowID string) (HomeRowConfig, bool) {
	rowID = strings.TrimSpace(rowID)
	if rowID == "" {
		return HomeRowConfig{}, false
	}
	cfg := a.profileHomeConfig()
	for _, category := range cfg.Categories {
		for _, row := range category.Rows {
			if row.ID == rowID && rowIsCollection(row) {
				return row, true
			}
		}
	}
	return HomeRowConfig{}, false
}

func (a *API) collectionChildren(rowID string) collectionBrowseResponse {
	response := collectionBrowseResponse{
		ParentType: "media-collection",
		ParentID:   rowID,
		Items:      []collectionBrowseItem{},
		Complete:   true,
	}
	row, ok := a.collectionRow(rowID)
	parental := a.parentalSettings()
	if !ok || parentalProviderBlocked(parental, row.Provider) {
		return response
	}
	items := prepareCollectionChildren(row, a.homeItemsForRow(row))
	// Resume rows can contain items from several underlying providers.
	// Apply the same per-item parental filtering used by Home() before those
	// items are exposed through the collection endpoint.
	items = parentalFilterItems(parental, items)
	response.Items = make([]collectionBrowseItem, 0, len(items))
	for _, item := range items {
		item.CollectionItem = true
		response.Items = append(response.Items, collectionBrowseItem{
			HomeItem:       item,
			Name:           item.Title,
			ProviderType:   item.Kind,
			CollectionItem: true,
		})
	}
	response.Total = len(response.Items)
	return response
}

func (a *API) registerCollectionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/collection/{row}/children", func(w http.ResponseWriter, r *http.Request) {
		rowID := strings.TrimSpace(r.PathValue("row"))
		if _, ok := a.collectionRow(rowID); !ok {
			problem(w, http.StatusNotFound, fmt.Errorf("collection %q not found", rowID))
			return
		}
		jsonResponse(w, http.StatusOK, a.collectionChildren(rowID))
	})
}
