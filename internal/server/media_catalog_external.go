package server

// Jellyfin and Music Assistant catalogues. Both use the search the web
// administration already uses; hits open and play like configured items.
import (
	"context"
	"strings"
)

func (a *API) externalCatalogReady(provider string) bool {
	cfg, token, err := a.externalProviderConfig(provider)
	return err == nil && cfg.Enabled && cfg.ServerURL != "" && token != ""
}

func (a *API) searchJellyfinCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	found, err := a.jellyfinSearch(ctx, query)
	if err != nil {
		return nil, err
	}
	items := make([]ProviderContentItem, 0, len(found))
	for _, hit := range found {
		items = append(items, externalCatalogItem(hit, externalCapabilities("jellyfin", hit.MediaType)))
	}
	return items, nil
}

func (a *API) searchMusicAssistantCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	found, err := a.musicAssistantSearch(ctx, query)
	if err != nil {
		return nil, err
	}
	cfg, _, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return nil, err
	}
	items := make([]ProviderContentItem, 0, len(found))
	for _, hit := range found {
		if a.musicAssistantSourceDenied(hit) {
			continue
		}
		items = append(items, externalCatalogItem(hit, musicAssistantAlbumCapabilities(cfg, hit.MediaType, hit.ProviderURI)))
	}
	return items, nil
}

// musicAssistantSourceDenied keeps a blocked service from coming back
// through Music Assistant.
func (a *API) musicAssistantSourceDenied(hit externalSearchItem) bool {
	source := strings.ToLower(hit.Source + " " + hit.ProviderURI)
	parental := a.parentalSettings()
	profile, active := a.parentalRuntimeSnapshot().CurrentProfile()
	for _, service := range []string{"spotify", "tidal"} {
		if !strings.Contains(source, service) {
			continue
		}
		if parentalProviderBlocked(parental, service) || (service == "spotify" && active && profile.SpotifyRestricted) {
			return true
		}
	}
	return false
}

func externalCatalogItem(hit externalSearchItem, caps MediaCapabilities) ProviderContentItem {
	item := contentFromSpotifyChild(ContentBrowseTarget{Provider: hit.Provider}, spotifyChild{
		ProviderType: hit.MediaType, ProviderID: hit.ProviderID, ProviderURI: hit.ProviderURI,
		Name: hit.Name, Subtitle: hit.Subtitle, Cover: hit.Cover, Capabilities: caps,
		ExternalProvider: hit.Provider, ExternalSource: hit.Source,
	})
	item.Creator = hit.Creator
	return item
}
