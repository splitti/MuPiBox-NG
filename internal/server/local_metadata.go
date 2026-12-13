package server

import (
	"fmt"
	"strings"

	"mupibox/internal/library"
)

func (a *API) localMetadataLabel(kind string) string {
	lang := "de"
	if a.Store != nil || a.Player != nil {
		lang = strings.ToLower(strings.TrimSpace(a.boxLanguage()))
	}
	if base, _, ok := strings.Cut(lang, "-"); ok {
		lang = base
	}
	labels := map[string]map[string]string{
		"de": {"root": "Nach Metadaten", "artists": "Künstler", "albums": "Alben", "series": "Serien", "tracks": "Titel", "episodes": "Episoden", "episode": "Folge"},
		"en": {"root": "By metadata", "artists": "Artists", "albums": "Albums", "series": "Series", "tracks": "tracks", "episodes": "episodes", "episode": "Episode"},
		"fr": {"root": "Par métadonnées", "artists": "Artistes", "albums": "Albums", "series": "Séries", "tracks": "titres", "episodes": "épisodes", "episode": "Épisode"},
		"es": {"root": "Por metadatos", "artists": "Artistas", "albums": "Álbumes", "series": "Series", "tracks": "pistas", "episodes": "episodios", "episode": "Episodio"},
		"it": {"root": "Per metadati", "artists": "Artisti", "albums": "Album", "series": "Serie", "tracks": "brani", "episodes": "episodi", "episode": "Episodio"},
		"nl": {"root": "Op metadata", "artists": "Artiesten", "albums": "Albums", "series": "Series", "tracks": "nummers", "episodes": "afleveringen", "episode": "Aflevering"},
		"sv": {"root": "Efter metadata", "artists": "Artister", "albums": "Album", "series": "Serier", "tracks": "spår", "episodes": "avsnitt", "episode": "Avsnitt"},
	}
	if labels[lang] == nil {
		lang = "en"
	}
	if value := labels[lang][kind]; value != "" {
		return value
	}
	return kind
}

func (a *API) localMetadataSummary(lib *library.Library) string {
	if lib == nil {
		return ""
	}
	parts := []string{}
	if len(lib.Metadata.Artists) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", len(lib.Metadata.Artists), a.localMetadataLabel("artists")))
	}
	if len(lib.Metadata.Albums) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", len(lib.Metadata.Albums), a.localMetadataLabel("albums")))
	}
	if len(lib.Metadata.Series) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", len(lib.Metadata.Series), a.localMetadataLabel("series")))
	}
	return strings.Join(parts, " · ")
}

func (a *API) localMetadataBrowse(target ContentBrowseTarget) (ProviderContentResponse, error) {
	lib := a.librarySnapshot()
	resp := ProviderContentResponse{
		ParentProvider: "local-library", ParentType: target.Type, ParentID: target.ID,
		Items: []ProviderContentItem{}, Complete: true,
	}
	if lib == nil {
		return resp, fmt.Errorf("local library unavailable")
	}
	playableItem := func(itemType, id, name, subtitle, cover, folderID string) ProviderContentItem {
		caps := CapabilitiesForKind(itemType)
		item := providerContentBase("local-library", itemType, id, target.ID, name, subtitle, cover, "", 0, caps, "library-folder", folderID)
		item.OfflineAvailable = true
		item.PlaybackTarget = &PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: folderID, Name: name, Cover: cover}
		return item
	}
	browseItem := func(itemType, id, name, subtitle, cover, nextType string) ProviderContentItem {
		caps := CapabilitiesForKind(itemType)
		item := providerContentBase("local-library", itemType, id, target.ID, name, subtitle, cover, "", 0, caps, "", "")
		item.OfflineAvailable = true
		item.BrowseTarget = &ContentBrowseTarget{Provider: "local-library", Type: nextType, ID: id}
		return item
	}

	switch target.Type {
	case "metadata-root":
		resp.Title = a.localMetadataLabel("root")
		if len(lib.Metadata.Artists) > 0 {
			resp.Items = append(resp.Items, browseItem("local-metadata-category", "artists", a.localMetadataLabel("artists"), fmt.Sprintf("%d", len(lib.Metadata.Artists)), library.DefaultCover, "metadata-artists"))
		}
		if len(lib.Metadata.Albums) > 0 {
			resp.Items = append(resp.Items, browseItem("local-metadata-category", "albums", a.localMetadataLabel("albums"), fmt.Sprintf("%d", len(lib.Metadata.Albums)), library.DefaultCover, "metadata-albums"))
		}
		if len(lib.Metadata.Series) > 0 {
			resp.Items = append(resp.Items, browseItem("local-metadata-category", "series", a.localMetadataLabel("series"), fmt.Sprintf("%d", len(lib.Metadata.Series)), library.DefaultCover, "metadata-series"))
		}
	case "metadata-artists":
		resp.Title = a.localMetadataLabel("artists")
		for _, artist := range lib.Metadata.Artists {
			cover := library.DefaultCover
			if len(artist.Albums) > 0 && artist.Albums[0].Cover != "" {
				cover = artist.Albums[0].Cover
			}
			resp.Items = append(resp.Items, browseItem("local-metadata-artist", artist.ID, artist.Name, fmt.Sprintf("%d %s", len(artist.Albums), a.localMetadataLabel("albums")), cover, "metadata-artist"))
		}
	case "metadata-artist":
		artist, ok := lib.MetadataArtist(target.ID)
		if !ok {
			return resp, fmt.Errorf("metadata artist %q not found", target.ID)
		}
		resp.Title = artist.Name
		for _, album := range artist.Albums {
			resp.Items = append(resp.Items, playableItem("local-metadata-album", album.ID, album.Name, fmt.Sprintf("%d %s", album.TrackCount, a.localMetadataLabel("tracks")), album.Cover, album.FolderID))
		}
	case "metadata-albums":
		resp.Title = a.localMetadataLabel("albums")
		for _, album := range lib.Metadata.Albums {
			subtitle := album.Artist
			if subtitle != "" {
				subtitle += " · "
			}
			subtitle += fmt.Sprintf("%d %s", album.TrackCount, a.localMetadataLabel("tracks"))
			resp.Items = append(resp.Items, playableItem("local-metadata-album", album.ID, album.Name, subtitle, album.Cover, album.FolderID))
		}
	case "metadata-series":
		resp.Title = a.localMetadataLabel("series")
		for _, series := range lib.Metadata.Series {
			cover := library.DefaultCover
			if len(series.Episodes) > 0 && series.Episodes[0].Cover != "" {
				cover = series.Episodes[0].Cover
			}
			resp.Items = append(resp.Items, browseItem("local-metadata-series", series.ID, series.Name, fmt.Sprintf("%d %s", len(series.Episodes), a.localMetadataLabel("episodes")), cover, "metadata-series-item"))
		}
	case "metadata-series-item":
		series, ok := lib.MetadataSeries(target.ID)
		if !ok {
			return resp, fmt.Errorf("metadata series %q not found", target.ID)
		}
		resp.Title = series.Name
		for _, episode := range series.Episodes {
			subtitle := fmt.Sprintf("%d %s", episode.Tracks, a.localMetadataLabel("tracks"))
			if episode.Number > 0 {
				subtitle = fmt.Sprintf("%s %d · %s", a.localMetadataLabel("episode"), episode.Number, subtitle)
			}
			resp.Items = append(resp.Items, playableItem("local-metadata-episode", episode.ID, episode.Name, subtitle, episode.Cover, episode.FolderID))
		}
	default:
		return resp, fmt.Errorf("unsupported local metadata browse type %q", target.Type)
	}
	resp.Total = len(resp.Items)
	return resp, nil
}
