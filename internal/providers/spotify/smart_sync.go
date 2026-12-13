package spotify

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// SyncAccountID binds a reconciliation to the account that supplied its
// playlist listing. No user identity is included in app/Telegram status.
func (c *WebAPIClient) SyncAccountID(ctx context.Context) (string, error) {
	var p struct {
		ID string `json:"id"`
	}
	if err := c.get(ctx, "/me", &p); err != nil {
		return "", err
	}
	if p.ID == "" {
		return "", errors.New("Spotify account identity unavailable")
	}
	return p.ID, nil
}

// ListSyncPlaylists returns a complete bounded listing of the authorized
// account's playlists. A partial page sequence is never treated as complete.
func (c *WebAPIClient) ListSyncPlaylists(ctx context.Context) ([]CatalogPlaylist, error) {
	path := "/me/playlists?limit=50"
	out := []CatalogPlaylist{}
	for pages := 0; path != "" && pages < 100; pages++ {
		var page struct {
			Items []CatalogPlaylist `json:"items"`
			Next  *string           `json:"next"`
		}
		if err := c.get(ctx, path, &page); err != nil {
			return nil, err
		}
		if page.Items == nil {
			return nil, errors.New("Spotify returned an incomplete playlist listing")
		}
		out = append(out, page.Items...)
		next := nextPath(page.Next)
		if page.Next != nil && *page.Next != "" && !strings.HasPrefix(next, "/me/playlists?") {
			return nil, errors.New("invalid Spotify playlist pagination")
		}
		path = next
	}
	if path != "" {
		return nil, errors.New("Spotify playlist listing exceeds page limit")
	}
	return out, nil
}

// A playlist item can be a song or podcast episode. Keep provider IDs
// explicit rather than constructing an episode from a track ID.
type SyncPlaylistItem struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	Local  bool           `json:"is_local"`
	Images []CatalogImage `json:"images"`
	Album  CatalogAlbum   `json:"album"`
	Show   CatalogShow    `json:"show"`
}

func (c *WebAPIClient) SyncPlaylistItems(ctx context.Context, id string) ([]SyncPlaylistItem, int, error) {
	prefix := "/playlists/" + url.PathEscape(id) + "/items?"
	// Ask only for catalog metadata; playback URLs are not needed.
	fields := "next,items(item(id,name,type,is_local,images,album(id,name,uri,images,album_type,artists),show(id,name,images)),track(id,name,type,is_local,images,album(id,name,uri,images,album_type,artists),show(id,name,images)))"
	path := prefix + "limit=50&additional_types=track,episode&fields=" + url.QueryEscape(fields)
	out := []SyncPlaylistItem{}
	count := 0
	visited := map[string]bool{}
	for pages := 0; path != "" && pages < 100; pages++ {
		if visited[path] {
			return nil, 0, errors.New("repeated Spotify playlist page")
		}
		visited[path] = true
		var page struct {
			Items []struct {
				Item  *SyncPlaylistItem `json:"item"`
				Track *SyncPlaylistItem `json:"track"`
			} `json:"items"`
			Next *string `json:"next"`
		}
		if e := c.get(ctx, path, &page); e != nil {
			return nil, 0, e
		}
		if page.Items == nil {
			return nil, 0, errors.New("Spotify returned an incomplete item listing")
		}
		count += len(page.Items)
		for _, row := range page.Items {
			t := row.Item
			if t == nil {
				t = row.Track
			}
			if t == nil {
				return nil, 0, errors.New("Spotify returned an unavailable playlist item")
			}
			if t.Local {
				continue
			}
			if t.Type == "" {
				t.Type = "track"
			}
			if t.Type != "track" && t.Type != "episode" {
				return nil, 0, errors.New("unsupported Spotify playlist item type")
			}
			out = append(out, *t)
		}
		next := nextPath(page.Next)
		if page.Next != nil && *page.Next != "" && !strings.HasPrefix(next, prefix) {
			return nil, 0, errors.New("invalid Spotify item pagination")
		}
		path = next
	}
	if path != "" {
		return nil, 0, errors.New("Spotify playlist exceeds page limit")
	}
	return out, count, nil
}
func (c *WebAPIClient) SyncPlaylistAlbums(ctx context.Context, id string) ([]CatalogAlbum, int, error) {
	rows, count, e := c.SyncPlaylistItems(ctx, id)
	if e != nil {
		return nil, 0, e
	}
	out := []CatalogAlbum{}
	seen := map[string]bool{}
	for _, t := range rows {
		if t.Type != "track" {
			continue
		}
		if t.Album.ID == "" || strings.TrimSpace(t.Album.Name) == "" {
			return nil, 0, errors.New("Spotify returned incomplete album metadata")
		}
		if !seen[t.Album.ID] {
			seen[t.Album.ID] = true
			out = append(out, t.Album)
		}
	}
	return out, count, nil
}

// SyncArtistAlbums refuses truncated or incomplete results; the caller
// can only reconcile a complete listing. This does not use a partial
// interactive artist cache as an authoritative subscription snapshot.
func (c *WebAPIClient) SyncArtistAlbums(ctx context.Context, id, groups string) ([]CatalogAlbum, error) {
	switch groups {
	case "album", "single", "compilation", "album,single,compilation":
	default:
		return nil, errors.New("invalid album groups")
	}
	prefix := "/artists/" + url.PathEscape(id) + "/albums?"
	path := prefix + "include_groups=" + url.QueryEscape(groups) + "&limit=10"
	out := []CatalogAlbum{}
	seen := map[string]bool{}
	visited := map[string]bool{}
	for pages := 0; path != "" && pages < 500; pages++ {
		if visited[path] {
			return nil, errors.New("repeated Spotify artist page")
		}
		visited[path] = true
		var page paginatedAlbums
		if e := c.get(ctx, path, &page); e != nil {
			return nil, e
		}
		if page.Items == nil {
			return nil, errors.New("incomplete Spotify artist listing")
		}
		for _, album := range page.Items {
			if album.ID == "" || strings.TrimSpace(album.Name) == "" {
				return nil, errors.New("incomplete Spotify album identity")
			}
			if !seen[album.ID] {
				seen[album.ID] = true
				out = append(out, album)
			}
		}
		next := nextPath(page.Next)
		if page.Next != nil && *page.Next != "" && !strings.HasPrefix(next, prefix) {
			return nil, errors.New("invalid artist pagination")
		}
		path = next
	}
	if path != "" {
		return nil, errors.New("Spotify artist listing exceeds page limit")
	}
	return out, nil
}
