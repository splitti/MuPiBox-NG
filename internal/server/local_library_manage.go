package server

// The library browser uses the same indexed media and playback targets as
// the touch UI. Only its physical-folder removal route is Admin-only.
import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/library"
)

func localLibrarySearch(lib *library.Library, query string, limit int, languages ...string) []ProviderContentItem {
	language := "de"
	if len(languages) > 0 {
		language = languages[0]
	}
	result := []ProviderContentItem{}
	if lib == nil || strings.TrimSpace(query) == "" {
		return result
	}
	q := normalizeMediaSearch(query)
	add := func(item ProviderContentItem) {
		if len(result) < limit {
			result = append(result, item)
		}
	}
	matches := func(s string) bool { return strings.Contains(normalizeMediaSearch(s), q) }
	for _, artist := range lib.Metadata.Artists {
		if matches(artist.Name) {
			item := providerContentBase("local-library", "local-metadata-artist", artist.ID, "", artist.Name,
				albumCountLabel(language, len(artist.Albums))+" · "+mediaKindLabel(language, "artist"), library.DefaultCover, "", 0,
				CapabilitiesForKind("local-metadata-artist"), "", "")
			item.BrowseTarget = &ContentBrowseTarget{Provider: "local-library", Type: "metadata-artist", ID: artist.ID}
			add(item)
		}
	}
	// A tag album that is exactly one folder is listed once, as that folder.
	folderOfTrack := map[string]int{}
	for i, folder := range lib.Folders {
		if folder.Source == "" && folder.Kind == "" {
			for _, track := range folder.Tracks {
				folderOfTrack[track.Path] = i
			}
		}
	}
	sameFolder := func(id string) (library.Folder, bool) {
		album, ok := lib.Folder(id)
		if !ok || len(album.Tracks) == 0 {
			return library.Folder{}, false
		}
		first, ok := folderOfTrack[album.Tracks[0].Path]
		if !ok || len(lib.Folders[first].Tracks) != len(album.Tracks) {
			return library.Folder{}, false
		}
		for _, track := range album.Tracks {
			if i, ok := folderOfTrack[track.Path]; !ok || i != first {
				return library.Folder{}, false
			}
		}
		return lib.Folders[first], true
	}
	listed := map[string]bool{}
	folderItem := func(folder library.Folder, name, creator string) {
		if listed[folder.ID] {
			return
		}
		listed[folder.ID] = true
		subtitle := trackCountLabel(language, len(folder.Tracks)) + " · " + mediaKindLabel(language, "folder")
		if creator != "" {
			subtitle = creator
		}
		item := providerContentBase("local-library", "local-folder", folder.ID, "", name,
			subtitle, folder.Cover, "", 0, CapabilitiesForKind("local-folder"), "", "")
		item.Creator = creator
		item.PlaybackTarget = &PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: folder.ID, Name: folder.Name, Cover: folder.Cover}
		add(item)
	}
	for _, album := range lib.Metadata.Albums {
		if matches(album.Name) || matches(album.Artist) {
			if folder, ok := sameFolder(album.FolderID); ok {
				// The name the screen already shows, if that is what was found.
				name := album.Name
				if matches(folder.Name) {
					name = folder.Name
				}
				folderItem(folder, name, album.Artist)
				continue
			}
			item := providerContentBase("local-library", "local-metadata-album", album.ID, "", album.Name,
				album.Artist, album.Cover, "", 0, CapabilitiesForKind("local-metadata-album"), "", "")
			item.Creator = album.Artist
			item.PlaybackTarget = &PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: album.FolderID, Name: album.Name, Cover: album.Cover}
			add(item)
		}
	}
	for _, series := range lib.Metadata.Series {
		if matches(series.Name) {
			item := providerContentBase("local-library", "local-metadata-series", series.ID, "", series.Name,
				episodeCountLabel(language, len(series.Episodes))+" · "+mediaKindLabel(language, "series"), library.DefaultCover, "", 0,
				CapabilitiesForKind("local-metadata-series"), "", "")
			item.BrowseTarget = &ContentBrowseTarget{Provider: "local-library", Type: "metadata-series-item", ID: series.ID}
			add(item)
		}
	}
	for _, folder := range lib.Folders {
		if folder.Source != "" || folder.Kind != "" {
			continue
		} // No NAS or virtual collections
		if !matches(folder.Name) && !matches(folder.Relative) {
			// A track-name hit points to its containing, playable album.
			hit := false
			for _, track := range folder.Tracks {
				if matches(track.Title) || matches(track.Metadata.Title) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		folderItem(folder, folder.Name, "")
	}
	return result
}

// localDeleteFolder resolves metadata-only playback IDs to a real local
// directory only when that directory contains exactly the same audio tracks.
// Otherwise deleting a virtual album could remove unrelated music.
func localDeleteFolder(lib *library.Library, folderID string) (library.Folder, string, error) {
	if lib == nil {
		return library.Folder{}, "", errors.New("Bibliothek nicht verfügbar")
	}
	selected, ok := lib.Folder(folderID)
	if !ok {
		return library.Folder{}, "", errors.New("Medium nicht mehr vorhanden")
	}
	if selected.Source != "" || selected.Kind == "playlist" {
		return library.Folder{}, "", errors.New("NAS und Playlists können hier nicht gelöscht werden")
	}
	if selected.Kind != "" {
		var exact *library.Folder
		for _, candidate := range lib.Folders {
			if candidate.Source != "" || candidate.Kind != "" || len(candidate.Tracks) != len(selected.Tracks) {
				continue
			}
			tracks := make(map[string]bool, len(candidate.Tracks))
			for _, track := range candidate.Tracks {
				tracks[track.Path] = true
			}
			equal := true
			for _, track := range selected.Tracks {
				if !tracks[track.Path] {
					equal = false
					break
				}
			}
			if equal {
				c := candidate
				if exact != nil {
					return library.Folder{}, "", errors.New("Album kann keinem einzelnen Ordner eindeutig zugeordnet werden")
				}
				exact = &c
			}
		}
		if exact == nil {
			return library.Folder{}, "", errors.New("Metadaten-Album verteilt sich auf mehrere Ordner oder enthält weitere Medien")
		}
		selected = *exact
	}
	relative := normalizeLocalFolderRelative(selected.Relative)
	if relative == "" || relative == "." || strings.HasPrefix(relative, "@") {
		return library.Folder{}, "", errors.New("Der Medien-Hauptordner darf nicht gelöscht werden")
	}
	root, err := filepath.EvalSymlinks(lib.Root)
	if err != nil {
		return library.Folder{}, "", err
	}
	path, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return library.Folder{}, "", err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return library.Folder{}, "", errors.New("Ordner außerhalb der lokalen Bibliothek")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return library.Folder{}, "", err
	}
	known := make(map[string]bool, len(selected.Tracks))
	for _, track := range selected.Tracks {
		if filepath.Clean(filepath.Dir(track.Path)) != filepath.Clean(path) {
			return library.Folder{}, "", errors.New("Ordner enthält Titel außerhalb des Zielverzeichnisses")
		}
		known[filepath.Base(track.Path)] = true
	}
	for _, entry := range entries {
		// Only leaf folders with audio and ordinary artwork/sidecar files.
		// Never remove a directory tree, symlink, or arbitrary user documents.
		info, e := entry.Info()
		if e != nil {
			return library.Folder{}, "", e
		}
		if !info.Mode().IsRegular() {
			return library.Folder{}, "", errors.New("Ordner enthält Unterordner oder Verknüpfungen und kann nicht komplett gelöscht werden")
		}
		if known[entry.Name()] {
			continue
		}
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".avif", ".lrc", ".nfo", ".cue", ".m3u", ".m3u8":
		default:
			return library.Folder{}, "", fmt.Errorf("Ordner enthält weitere Datei %q; zum Schutz nicht gelöscht", entry.Name())
		}
	}
	if len(selected.Tracks) == 0 {
		return library.Folder{}, "", errors.New("Leere oder nicht indizierte Ordner werden nicht gelöscht")
	}
	return selected, path, nil
}

func (a *API) registerLocalLibraryManageRoutes(mux *http.ServeMux) {
	a.registerLocalMediaFilesRoutes(mux)
	mux.HandleFunc("GET /api/local/library/search", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(q) > 160 {
			problem(w, http.StatusBadRequest, errors.New("Suchtext zu lang"))
			return
		}
		if settings := a.parentalSettings(); settings.Enabled && parentalProviderBlocked(settings, "local-library") {
			problem(w, http.StatusForbidden, errors.New("Lokale Medien sind durch die Elternkontrolle gesperrt"))
			return
		}
		lib := a.librarySnapshot()
		if lib == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("Bibliothek nicht verfügbar"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": a.withChosenCovers(localLibrarySearch(lib, q, 100, a.boxLanguage()))})
	})
	mux.HandleFunc("GET /api/admin/library/delete-info", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		folder, _, err := localDeleteFolder(a.librarySnapshot(), r.URL.Query().Get("id"))
		if err == nil {
			var protected bool
			var reason string
			protected, reason, _, err = a.localMediaCopyProtection(normalizeLocalFolderRelative(folder.Relative))
			if protected {
				err = errors.New(reason)
			}
		}
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"name": folder.Name, "tracks": len(folder.Tracks), "relative": folder.Relative})
	})
	mux.HandleFunc("DELETE /api/admin/library/folders/{id}", func(w http.ResponseWriter, r *http.Request) {
		// A first-run box without an Admin password must not expose an
		// anonymous LAN-accessible destructive operation.
		if !a.requireAdminProtected(w, r) {
			return
		}
		var request struct {
			Confirm string `json:"confirm"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if request.Confirm != "DELETE" {
			problem(w, http.StatusBadRequest, errors.New("explizite Löschbestätigung fehlt"))
			return
		}
		folder, _, err := localDeleteFolder(a.librarySnapshot(), r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		a.deleteLocalMediaAndRespond(w, normalizeLocalFolderRelative(folder.Relative))
	})
}
