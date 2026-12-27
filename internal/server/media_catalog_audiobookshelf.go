package server

// Audiobookshelf catalogue: the server's own search, in the libraries the
// parents already approved for this box.
import (
	"context"
	"errors"
	"slices"
)

const audiobookshelfTargetType = "audiobookshelf-book"

func (a *API) audiobookshelfCatalogReady() bool {
	return a.Player != nil && a.audiobookshelfConfigured() && a.integrationActive(absProvider)
}

func (a *API) audiobookshelfConfigured() bool {
	if a.Store == nil {
		return false
	}
	cfg, err := a.Store.LoadAudiobookshelf()
	if err != nil || cfg.ServerURL == "" || len(cfg.Libraries) == 0 {
		return false
	}
	token, err := a.Store.LoadAudiobookshelfToken()
	return err == nil && token != ""
}

func (a *API) searchAudiobookshelfCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	client, err := a.absClient(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := a.Store.LoadAudiobookshelf()
	if err != nil {
		return nil, err
	}
	libraries := slices.Clone(cfg.Libraries)
	if len(libraries) == 0 {
		return nil, errors.New("Audiobookshelf has no approved library")
	}
	if len(libraries) > 4 {
		libraries = libraries[:4]
	}
	items := []ProviderContentItem{}
	for _, library := range libraries {
		books, err := client.Search(ctx, library, query, 10)
		if err != nil {
			a.absDropAfter(err)
			return nil, err
		}
		for _, book := range books {
			cover := "/api/audiobookshelf/cover/" + book.ID
			item := providerContentBase(absProvider, audiobookshelfTargetType, book.ID, "", book.Title, book.Author, cover, "", 0,
				CapabilitiesForKind(audiobookshelfTargetType), "", "")
			item.Creator = book.Author
			item.PlaybackTarget = &PlaybackTarget{Provider: absProvider, Type: audiobookshelfTargetType, ID: book.ID, Name: book.Title, Cover: cover}
			items = append(items, item)
		}
	}
	return items, nil
}
