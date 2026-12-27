package server

// Podcast and ARD Sounds catalogues. Both hits are shows that open like a
// configured one; episodes are picked there.
import (
	"context"
	"strconv"
	"strings"
)

func (a *API) searchPodcastCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	found, err := a.applePodcastsClient().Search(ctx, query, "", 15)
	if err != nil {
		return nil, err
	}
	items := make([]ProviderContentItem, 0, len(found))
	for _, show := range found {
		creator := strings.TrimSpace(show.Author)
		item := providerContentBase("podcast", "podcast-feed", strconv.FormatInt(show.ID, 10), "", show.Title,
			creator, show.Cover, "", 0, CapabilitiesForKind("podcast-feed"), "", "")
		item.Creator = creator
		item.BrowseTarget = &ContentBrowseTarget{Provider: "podcast", Type: "feed", ID: show.FeedURL}
		items = append(items, item)
	}
	return items, nil
}

func (a *API) searchARDCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	found, err := a.ardSoundsClient().SearchShows(ctx, query, 15)
	if err != nil {
		return nil, err
	}
	items := make([]ProviderContentItem, 0, len(found))
	for _, show := range found {
		creator := strings.TrimSpace(show.Publisher)
		item := providerContentBase("ard-sounds", "ard-sounds-show", show.ID, "", show.Title,
			creator, show.Cover, "", 0, CapabilitiesForKind("ard-sounds-show"), "", "")
		item.Creator = creator
		item.BrowseTarget = &ContentBrowseTarget{Provider: "ard-sounds", Type: "show", ID: show.ID}
		items = append(items, item)
	}
	return items, nil
}
