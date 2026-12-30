package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Albums somebody else shares with the account of the box. Up to Immich 2.x
// GET /albums lists only the account's own albums, and the search finds only
// the account's own pictures (and those of partners): what the others put
// into a shared album is only part of the album itself. Newer versions list
// every album, search them completely and leave the pictures out of the album.

const (
	immichAlbumLimit   = 96 << 20 // answer with every picture, read piece by piece
	immichAlbumMost    = 20000
	immichAlbumsKept   = 3
	immichAlbumTimeout = 40 * time.Second
)

// immichAlbumList returns own and shared albums, each once.
func (a *API) immichAlbumList(ctx context.Context, cfg immichGalleryConfig) ([]immichAlbum, error) {
	var albums, shared []immichAlbum
	if err := immichCall(ctx, cfg, http.MethodGet, "/albums", nil, &albums); err != nil {
		return nil, err
	}
	// Without an answer the account's own albums are still shown.
	_ = immichCall(ctx, cfg, http.MethodGet, "/albums?shared=true", nil, &shared)
	seen, isShared := map[string]bool{}, map[string]bool{}
	for _, album := range albums {
		seen[album.ID] = true
	}
	for _, album := range shared {
		if !seen[album.ID] {
			seen[album.ID] = true
			albums = append(albums, album)
		}
	}
	for _, album := range albums {
		if album.Shared {
			isShared[album.ID] = true
		}
	}
	a.gallery.mu.Lock()
	a.gallery.immich.shared, a.gallery.immich.sharedOf = isShared, cfg.URL
	a.gallery.mu.Unlock()
	return albums, nil
}

// immichSharedAssets is immichWholeAlbum for albums that are shared.
func (a *API) immichSharedAssets(ctx context.Context, cfg immichGalleryConfig, id string) ([]immichAsset, bool) {
	if !a.immichIsShared(ctx, cfg, id) {
		return nil, false
	}
	return a.immichWholeAlbum(ctx, cfg, id, false)
}

func (a *API) immichIsShared(ctx context.Context, cfg immichGalleryConfig, id string) bool {
	if immichSpecial(id) {
		return false
	}
	a.gallery.mu.Lock()
	known, shared := a.gallery.immich.sharedOf == cfg.URL, a.gallery.immich.shared[id]
	a.gallery.mu.Unlock()
	if known {
		return shared
	}
	albums, _ := a.immichAlbumList(ctx, cfg)
	for _, album := range albums {
		if album.ID == id {
			return album.Shared
		}
	}
	return false
}

// immichWholeAlbum returns the pictures of a shared album as the album itself
// names them; ok is false when Immich leaves them to the search.
func (a *API) immichWholeAlbum(ctx context.Context, cfg immichGalleryConfig, id string, fresh bool) (assets []immichAsset, ok bool) {
	key := cfg.URL + "\x00" + id
	a.gallery.mu.Lock()
	known, found := a.gallery.immich.whole[key]
	a.gallery.mu.Unlock()
	if found && !fresh && time.Since(known.at) < immichSpecialFor {
		return known.assets, known.assets != nil
	}
	assets, err := immichAlbumAssets(ctx, cfg, id)
	if err != nil {
		return known.assets, known.assets != nil
	}
	a.gallery.mu.Lock()
	defer a.gallery.mu.Unlock()
	whole := a.gallery.immich.whole
	if whole == nil {
		whole = map[string]immichDay{}
		a.gallery.immich.whole = whole
	}
	whole[key] = immichDay{at: time.Now(), assets: assets}
	for len(whole) > immichAlbumsKept {
		oldest := ""
		for other, kept := range whole {
			if other != key && (oldest == "" || kept.at.Before(whole[oldest].at)) {
				oldest = other
			}
		}
		delete(whole, oldest)
	}
	return assets, assets != nil
}

// immichAlbumAssets reads GET /albums/{id} picture by picture: with all the
// details Immich adds, a large album is many megabytes. nil means that the
// answer names no pictures.
func immichAlbumAssets(ctx context.Context, cfg immichGalleryConfig, id string) ([]immichAsset, error) {
	if err := validateImmichURL(cfg.URL); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, immichAlbumTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(cfg.URL, "/")+"/api/albums/"+url.PathEscape(id)+"?withoutAssets=false", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("x-api-key", cfg.Key)
	client := immichClient()
	client.Timeout = immichAlbumTimeout
	response, err := client.Do(request)
	if err != nil {
		return nil, errImmichUnreachable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, immichStatusError(response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, immichAlbumLimit))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("unexpected Immich album")
	}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if name != "assets" {
			var other json.RawMessage
			if err := decoder.Decode(&other); err != nil {
				return nil, err
			}
			continue
		}
		if token, err := decoder.Token(); err != nil || token != json.Delim('[') {
			return nil, err
		}
		var assets []immichAsset
		for decoder.More() && len(assets) < immichAlbumMost {
			var asset immichAsset
			if err := decoder.Decode(&asset); err != nil {
				return nil, err
			}
			if !asset.IsTrashed && asset.Visibility != "hidden" && asset.Visibility != "locked" {
				assets = append(assets, asset)
			}
		}
		return assets, nil
	}
	return nil, nil
}

// immichAssetPage cuts one page out of a complete list.
func immichAssetPage(assets []immichAsset, page, pageSize int, videos bool) (result immichSearchResult) {
	shown := immichShown(assets, videos)
	from := min((page-1)*pageSize, len(shown))
	to := min(from+pageSize, len(shown))
	result.Assets.Items = shown[from:to]
	result.Assets.NextPage = json.RawMessage("null")
	if to < len(shown) {
		result.Assets.NextPage = json.RawMessage("true")
	}
	return result
}
