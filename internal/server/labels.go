package server

import (
	"fmt"
	"sort"
	"strings"
)

// resolveLabel is the one authoritative resolution for a category/media
// row's multilingual Labels map (see store.Category/store.Row) against the
// box's configured content language. Every consumer that decides which
// stored label to display or speak -- native QML/webui, TTS registration,
// admin RFID-binding display -- must go through this function instead of
// its own ad hoc rule, so they can never silently disagree (see
// CLAUDE.md/ROADMAP.md: one global box/content/TTS language; the labels
// map itself stays multilingual only for storage compatibility, never as
// a per-category/per-media language choice).
//
// Lookup order: the exact configured box language -> its base subtag
// (e.g. "en" for "en-US") -> "de" -> "en" (the original, pre-box-language
// compatibility fallback, kept so labels stored before this box ever had
// a language configured still resolve the same way they always did) ->
// any remaining stored label, picked deterministically (sorted by
// language key) rather than via Go's randomized map iteration order --
// important both for reproducible behavior and for
// TestResolveLabelPrefersExplicitLegacyFallbackDeterministically-style
// tests to be meaningful at all.
func resolveLabel(labels map[string]string, boxLanguage string) string {
	if len(labels) == 0 {
		return ""
	}
	lang := strings.ToLower(strings.TrimSpace(boxLanguage))
	if lang != "" {
		if v, ok := labels[lang]; ok && v != "" {
			return v
		}
		if base, _, found := strings.Cut(lang, "-"); found {
			if v, ok := labels[base]; ok && v != "" {
				return v
			}
		}
	}
	if v, ok := labels["de"]; ok && v != "" {
		return v
	}
	if v, ok := labels["en"]; ok && v != "" {
		return v
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if labels[k] != "" {
			return labels[k]
		}
	}
	return ""
}

// boxLanguage returns the box's currently configured content language
// (store.BoxSettings.Language), defaulting to "de" exactly like
// currentSettings() itself does when nothing is persisted yet -- never
// empty, so resolveLabel's first lookup is always meaningful.
func (a *API) boxLanguage() string {
	settings, err := a.currentSettings()
	if err != nil || strings.TrimSpace(settings.Language) == "" {
		return "de"
	}
	return settings.Language
}

// mediaCountWords holds the singular/plural noun of "N media items" per box
// language; unknown languages fall back to English.
var mediaCountWords = map[string][2]string{
	"de": {"Medium", "Medien"},
	"en": {"item", "items"},
	"nl": {"item", "items"},
	"fr": {"média", "médias"},
	"es": {"elemento", "elementos"},
	"it": {"elemento", "elementi"},
	"sv": {"objekt", "objekt"},
}

// mediaCountLabel renders the "3 Medien"/"3 items" subtitle of folders and
// collections in the box language instead of hard-coded German.
func mediaCountLabel(language string, n int) string {
	return localizedCount(language, n, mediaCountWords)
}

var trackCountWords = map[string][2]string{
	"de": {"Titel", "Titel"}, "en": {"track", "tracks"}, "fr": {"titre", "titres"},
	"es": {"pista", "pistas"}, "it": {"brano", "brani"}, "nl": {"nummer", "nummers"}, "sv": {"spår", "spår"},
}
var albumCountWords = map[string][2]string{
	"de": {"Album", "Alben"}, "en": {"album", "albums"}, "fr": {"album", "albums"},
	"es": {"álbum", "álbumes"}, "it": {"album", "album"}, "nl": {"album", "albums"}, "sv": {"album", "album"},
}
var episodeCountWords = map[string][2]string{
	"de": {"Folge", "Folgen"}, "en": {"episode", "episodes"}, "fr": {"épisode", "épisodes"},
	"es": {"episodio", "episodios"}, "it": {"episodio", "episodi"}, "nl": {"aflevering", "afleveringen"}, "sv": {"avsnitt", "avsnitt"},
}

func trackCountLabel(language string, n int) string {
	return localizedCount(language, n, trackCountWords)
}
func albumCountLabel(language string, n int) string {
	return localizedCount(language, n, albumCountWords)
}
func episodeCountLabel(language string, n int) string {
	return localizedCount(language, n, episodeCountWords)
}

var mediaKindLabels = map[string]map[string]string{
	"de": {"folder": "Ordner", "artist": "Künstler", "series": "Serie", "playlist": "Playlist", "track_match": "Treffer im Titel: ", "local_media": "Lokale Medien"},
	"en": {"folder": "Folder", "artist": "Artist", "series": "Series", "playlist": "Playlist", "track_match": "Track match: ", "local_media": "Local media"},
	"fr": {"folder": "Dossier", "artist": "Artiste", "series": "Série", "playlist": "Liste de lecture", "track_match": "Titre correspondant : ", "local_media": "Médias locaux"},
	"es": {"folder": "Carpeta", "artist": "Artista", "series": "Serie", "playlist": "Lista de reproducción", "track_match": "Pista coincidente: ", "local_media": "Medios locales"},
	"it": {"folder": "Cartella", "artist": "Artista", "series": "Serie", "playlist": "Playlist", "track_match": "Brano corrispondente: ", "local_media": "Media locali"},
	"nl": {"folder": "Map", "artist": "Artiest", "series": "Serie", "playlist": "Afspeellijst", "track_match": "Overeenkomst in nummer: ", "local_media": "Lokale media"},
	"sv": {"folder": "Mapp", "artist": "Artist", "series": "Serie", "playlist": "Spellista", "track_match": "Matchande spår: ", "local_media": "Lokala medier"},
}

func mediaKindLabel(language, kind string) string {
	lang := strings.SplitN(strings.ToLower(strings.TrimSpace(language)), "-", 2)[0]
	if v := mediaKindLabels[lang][kind]; v != "" {
		return v
	}
	return mediaKindLabels["en"][kind]
}
func localizedCount(language string, n int, vocabulary map[string][2]string) string {
	lang := strings.ToLower(strings.TrimSpace(language))
	if base, _, found := strings.Cut(lang, "-"); found {
		lang = base
	}
	words, ok := vocabulary[lang]
	if !ok {
		words = vocabulary["en"]
	}
	if n == 1 {
		return fmt.Sprintf("%d %s", n, words[0])
	}
	return fmt.Sprintf("%d %s", n, words[1])
}
