package server

// Search the user's actual media collection, not external provider catalogs.
// This never requests Spotify/other providers while the user types.
import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mupibox/internal/library"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

type mediaIndexedFolder struct {
	folder    *library.Folder
	trackText string
}

type mediaSearchIndex struct {
	mu      sync.Mutex
	library *library.Library
	nas     []mediaIndexedFolder
}

// Album indices are immutable while the library snapshot is live. Rebuild
// only after a rescan swaps the snapshot; no NAS filesystem traversal needed.
func (a *API) indexedNASFolders(lib *library.Library) []mediaIndexedFolder {
	index := &a.mediaSearchIndex
	index.mu.Lock()
	defer index.mu.Unlock()
	if index.library == lib {
		return index.nas
	}
	nas := make([]mediaIndexedFolder, 0)
	if lib != nil {
		for i := range lib.Folders {
			folder := &lib.Folders[i]
			if folder.Source == "" || folder.Kind != "" {
				continue
			}
			var titles strings.Builder
			for _, track := range folder.Tracks {
				titles.WriteString(normalizeMediaSearch(track.Title))
				titles.WriteByte(0)
				if track.Metadata.Title != "" && track.Metadata.Title != track.Title {
					titles.WriteString(normalizeMediaSearch(track.Metadata.Title))
					titles.WriteByte(0)
				}
			}
			nas = append(nas, mediaIndexedFolder{folder: folder, trackText: titles.String()})
		}
	}
	index.library = lib
	index.nas = nas
	return nas
}

type mediaSearchHit struct {
	item  ProviderContentItem
	score int
	key   string
}

var mediaSearchFold = strings.NewReplacer(
	"ä", "a", "ö", "o", "ü", "u", "ß", "ss",
	"é", "e", "è", "e", "ê", "e", "á", "a", "à", "a", "ó", "o", "í", "i",
)

func libraryAudioProvider(provider string) bool {
	switch provider {
	case "local-library", "nas-library", usbProvider, "spotify", "audible", "radio", "podcast", "podcasts", "ard-sounds", "ardsounds", "music-assistant", "jellyfin", "tidal", "collection", "web-radio", "webradio", "audiobookshelf":
		return true
	default:
		return false
	}
}

func normalizeMediaSearch(s string) string {
	return mediaSearchFold.Replace(strings.ToLower(strings.Join(strings.Fields(s), " ")))
}

func mediaMatchScore(title, subtitle, path, query string) int {
	t := normalizeMediaSearch(title)
	s := normalizeMediaSearch(subtitle)
	p := normalizeMediaSearch(path)
	if t == query {
		return 100
	}
	if strings.HasPrefix(t, query) {
		return 90
	}
	if strings.Contains(t, query) {
		return 70
	}
	if strings.Contains(s, query) {
		return 45
	}
	if strings.Contains(p, query) {
		return 30
	}
	return 0
}

func mediaSearchKey(item ProviderContentItem) string {
	// Home rows keep their own item ID for Spotify; the URI is the medium.
	if t := item.PlaybackTarget; t != nil && t.Provider == "spotify" && t.URI != "" {
		return "spotify:play:" + t.URI
	}
	if item.PlaybackTarget != nil && item.PlaybackTarget.ID != "" {
		return item.PlaybackTarget.Provider + ":play:" + item.PlaybackTarget.Type + ":" + item.PlaybackTarget.ID
	}
	if item.BrowseTarget != nil && item.BrowseTarget.ID != "" {
		return item.BrowseTarget.Provider + ":browse:" + item.BrowseTarget.Type + ":" + item.BrowseTarget.ID
	}
	return item.Provider + ":" + item.Type + ":" + item.ID
}

// cachedSpotifyArtistAlbumHits searches album titles already fetched for
// explicitly bound Spotify artists. Never calls spotifyChildren, Web API,
// Soloist or the crawler; a library search cannot exhaust provider quota.
func (a *API) cachedSpotifyArtistAlbumHits(query string, scope *mediaSearchScope) []ProviderContentItem {
	if a.Store == nil {
		return nil
	}
	bound, err := a.Store.ListAllSpotifyContentItems()
	if err != nil {
		return nil
	}
	q := normalizeMediaSearch(query)
	artists := make(map[string]string)
	for _, it := range bound {
		if it.ProviderType != "artist" || it.ProviderID == "" || !scope.allowsSpotifyArtist(it.ProviderID) {
			continue
		}
		if _, ok := artists[it.ProviderID]; !ok {
			artists[it.ProviderID] = firstText(it.DisplayName, it.ProviderName)
		}
	}
	hits := make([]ProviderContentItem, 0)
	artistIDs := make([]string, 0, len(artists))
	for id := range artists {
		artistIDs = append(artistIDs, id)
	}
	sort.Strings(artistIDs)
	for _, artistID := range artistIDs {
		hidden := a.artistExcludedKeys(artistID)
		artist := artists[artistID]
		parent := ContentBrowseTarget{Provider: "spotify", Type: "artist", ID: artistID}
		seen := make(map[string]bool)
		// Complete and partial Web API crawls are valuable even if there is
		// also a go-librespot context snapshot with more entries.
		if crawl, ok := a.loadCrawl(artistID); ok {
			for _, album := range crawl.Albums {
				if hidden[album.ID] {
					continue
				}
				if album.Name == "" || mediaMatchScore(album.Name, "", "", q) == 0 {
					continue
				}
				key := normalizeMediaSearch(album.Name) + "|" + album.ReleaseDate
				uri := album.URI
				if uri == "" && album.ID != "" {
					uri = "spotify:album:" + album.ID
				}
				if album.ID == "" || uri == "" {
					continue
				}
				seen[key] = true
				child := spotifyChild{
					ProviderType: "album", ProviderID: album.ID, ProviderURI: uri,
					Name: album.Name, Cover: a.albumCoverURL(album.ID, spotify.PreferredImage(album.Images, 300)),
					ReleaseDate: album.ReleaseDate, Capabilities: CapabilitiesForKind("spotify-album"),
				}
				item := contentFromSpotifyChild(parent, child)
				item.Creator = artist
				item.Subtitle = "Album von " + artist
				hits = append(hits, item)
			}
		}
		if ctx, ok := a.loadCtxAlbums(artistID); ok {
			// Use the same targets and resolve-fallback as regular artist
			// browsing for albums which have no stable album ID yet.
			for _, album := range ctx.Albums {
				if hidden[album.AlbumID] || hidden["ctx-"+album.Key] {
					continue
				}
				if album.Name == "" || mediaMatchScore(album.Name, "", "", q) == 0 {
					continue
				}
				key := normalizeMediaSearch(album.Name) + "|" + album.ReleaseDate
				if seen[key] {
					continue
				}
				seen[key] = true
				coverID := album.AlbumID
				if coverID == "" {
					coverID = "ctx-" + album.Key
				}
				child := spotifyChild{
					ProviderType: "album", Name: album.Name,
					Cover:       a.albumCoverURL(coverID, album.Cover),
					ReleaseDate: album.ReleaseDate, Capabilities: CapabilitiesForKind("spotify-album"),
				}
				if album.AlbumID != "" {
					child.ProviderID, child.ProviderURI = album.AlbumID, "spotify:album:"+album.AlbumID
				} else if album.Key != "" {
					child.ProviderID, child.ResolveKey = "ctx-"+album.Key, album.Key
				} else {
					continue
				}
				item := contentFromSpotifyChild(parent, child)
				item.Creator = artist
				item.Subtitle = "Album von " + artist
				hits = append(hits, item)
			}
		}
	}
	return hits
}

func (a *API) mediaLibrarySearch(query, source string) ([]ProviderContentItem, int) {
	language := a.boxLanguage()
	q := normalizeMediaSearch(query)
	parental := a.parentalSettings()
	matches := make(map[string]mediaSearchHit)
	albums := a.localAlbumTapSettings()
	scope := a.mediaSearchScope()
	add := func(item ProviderContentItem, path string, minimumScore int) {
		applyLocalAlbumChild(albums, &item)
		provider := item.Provider
		// Older Home rows can still identify NAS as "nas". Apply the
		// canonical source for searching and parental restrictions.
		if provider == "nas" {
			provider = "nas-library"
		}
		if !libraryAudioProvider(provider) {
			return
		}
		if source != "" && source != "all" && source != provider {
			return
		}
		if parentalProviderBlocked(parental, provider) {
			return
		}
		if item.PlaybackTarget == nil && item.BrowseTarget == nil {
			return
		}
		score := mediaMatchScore(item.DisplayName, item.Subtitle, path, q)
		if score < minimumScore {
			score = minimumScore
		}
		if score == 0 {
			return
		}
		key := mediaSearchKey(item)
		// Favor configured cover and descriptive metadata over a duplicate folder hit.
		if existing, ok := matches[key]; ok && existing.score >= score {
			return
		}
		matches[key] = mediaSearchHit{item: item, score: score, key: key}
	}
	// Reuse the same 30-second cached Home snapshot the touchscreen reads;
	// never rebuild provider navigation for each keystroke.
	var home Home
	if body, _, err := a.homeResponse(time.Now()); err == nil {
		_ = json.Unmarshal(body, &home)
	}
	for _, cat := range home.Categories {
		for _, row := range cat.Rows {
			for _, home := range row.Items {
				add(contentFromHomeItem("", home), "", 0)
			}
		}
	}
	// Search known Spotify artist albums, not the global Spotify catalog.
	// No network calls or background crawls occur on this request path.
	if (source == "" || source == "all" || source == "spotify") && !parentalProviderBlocked(parental, "spotify") {
		for _, item := range a.cachedSpotifyArtistAlbumHits(query, scope) {
			// The matched album name is the search criterion. Subtitle
			// "Album von Artist" is only contextual, not a mass-match
			// when searching by artist name.
			add(item, "", 0)
		}
	}
	lib := a.librarySnapshot()
	if lib != nil {
		if source == "" || source == "all" || source == "local-library" {
			// Use the existing metadata-aware search (artist, album, series, tracks).
			for _, item := range a.withChosenCovers(localLibrarySearch(lib, query, 10000, language)) {
				if !scope.allowsLocalItem(lib, item) {
					continue
				}
				add(item, "", 20)
			}
		}
		// NAS albums are already indexed in RAM. Search names, paths and track
		// titles, without walking mounts or touching the network.
		// The same holds for the USB media that are plugged in.
		nasWanted := (source == "" || source == "all" || source == "nas-library") && !parentalProviderBlocked(parental, "nas-library")
		usbWanted := (source == "" || source == "all" || source == usbProvider) && a.usbMediaVisible()
		if nasWanted || usbWanted {
			for _, indexed := range a.indexedNASFolders(lib) {
				folder := indexed.folder
				provider, badge := "nas-library", "NAS"
				if isUSBSource(folder.Source) {
					if provider, badge = usbProvider, "USB"; !usbWanted {
						continue
					}
				} else if !nasWanted || !scope.allowsNASSource(folder.Source) {
					continue
				}
				titleScore := mediaMatchScore(folder.Name, "", folder.Relative, q)
				subtitle := trackCountLabel(language, len(folder.Tracks)) + " · " + badge
				if titleScore == 0 && strings.Contains(indexed.trackText, q) {
					for _, track := range folder.Tracks {
						if mediaMatchScore(track.Title, track.Metadata.Title, "", q) > 0 {
							titleScore = 20
							found := track.Metadata.Title
							if found == "" {
								found = track.Title
							}
							subtitle = mediaKindLabel(language, "track_match") + found
							break
						}
					}
				}
				if titleScore == 0 {
					continue
				}
				cover := a.chosenFolderCover(*folder)
				item := providerContentBase(provider, "local-folder", folder.ID, "", folder.Name, subtitle, cover, "", 0, CapabilitiesForKind("local-folder"), "", "")
				item.PlaybackTarget = &PlaybackTarget{Provider: provider, Type: "local-folder", ID: folder.ID, Name: folder.Name, Cover: cover}
				add(item, folder.Relative, titleScore)
			}
		}
	}
	hits := make([]mediaSearchHit, 0, len(matches))
	for _, hit := range matches {
		hits = append(hits, hit)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		ni, nj := normalizeMediaSearch(hits[i].item.DisplayName), normalizeMediaSearch(hits[j].item.DisplayName)
		if ni != nj {
			return ni < nj
		}
		return hits[i].key < hits[j].key
	})
	total := len(hits)
	// Bound the payload even when a NAS contains thousands of matches.
	const maxResults = 120
	if len(hits) > maxResults {
		hits = hits[:maxResults]
	}
	items := make([]ProviderContentItem, 0, len(hits))
	for _, hit := range hits {
		finishSearchItem(&hit.item)
		items = append(items, hit.item)
	}
	return items, total
}

func (a *API) registerMediaLibrarySearchRoutes(mux *http.ServeMux) {
	a.registerMediaCatalogRoutes(mux)
	mux.HandleFunc("GET /api/library/search", func(w http.ResponseWriter, r *http.Request) {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		if !settings.ContentDisplay.SearchEnabled {
			problem(w, http.StatusForbidden, errors.New("library search disabled"))
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if utf8.RuneCountInString(q) < 2 || utf8.RuneCountInString(q) > 120 {
			problem(w, http.StatusBadRequest, errors.New("Suchtext muss 2 bis 120 Zeichen enthalten"))
			return
		}
		source := strings.TrimSpace(r.URL.Query().Get("source"))
		if r.URL.Query().Get("scope") == "catalog" {
			a.serveMediaCatalogSearch(w, r, source, q)
			return
		}
		items, total := a.mediaLibrarySearch(q, source)
		jsonResponse(w, http.StatusOK, map[string]any{"items": items, "total": total, "limited": total > len(items), "scope": "library"})
	})
	mux.HandleFunc("GET /api/library/nas/sources", func(w http.ResponseWriter, r *http.Request) {
		items := []ProviderContentItem{}
		if !parentalProviderBlocked(a.parentalSettings(), "nas-library") {
			scope := a.mediaSearchScope()
			groups := map[string][]library.Folder{}
			for _, entry := range a.indexedNASFolders(a.librarySnapshot()) {
				folder := entry.folder
				if _, _, err := store.ParseNASSourceRef(folder.Source); err != nil || !scope.allowsNASSource(folder.Source) {
					continue
				}
				groups[folder.Source] = append(groups[folder.Source], *folder)
			}
			sources := make([]string, 0, len(groups))
			for source := range groups {
				sources = append(sources, source)
			}
			sort.Strings(sources)
			for _, source := range sources {
				folders := groups[source]
				title := a.nasSourceTitle(source)
				item := providerContentBase("nas-library", "nas-folder", source, "", title,
					fmt.Sprintf("%d Alben", len(folders)), nasPreferredCover(folders), "", 0, CapabilitiesForKind("nas-folder"), "", "")
				item.BrowseTarget = &ContentBrowseTarget{Provider: "nas-library", Type: "folder", ID: source}
				items = append(items, item)
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})
}
