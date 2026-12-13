package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"mupibox/internal/core"
	"mupibox/internal/library"
)

func safeLocalRelative(relative string) (string, error) {
	relative = strings.TrimSpace(strings.ReplaceAll(relative, "\\", "/"))
	if relative == "" || relative == "." {
		return "", nil
	}
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+relative)), "/")
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("path escapes local music library")
	}
	return clean, nil
}

func normalizeLocalFolderRelative(relative string) string {
	relative = filepath.ToSlash(strings.TrimSpace(relative))
	if relative == "." {
		return ""
	}
	return strings.TrimPrefix(relative, "./")
}

func localFolderByRelative(lib *library.Library, relative string) (library.Folder, bool) {
	if lib == nil {
		return library.Folder{}, false
	}
	for _, folder := range lib.Folders {
		if folder.Source == "" && folder.Kind == "" && normalizeLocalFolderRelative(folder.Relative) == relative {
			return folder, true
		}
	}
	return library.Folder{}, false
}

func localDescendantFolders(lib *library.Library, relative string) []library.Folder {
	if lib == nil {
		return nil
	}
	out := []library.Folder{}
	prefix := ""
	if relative != "" {
		prefix = relative + "/"
	}
	for _, folder := range lib.Folders {
		if folder.Source != "" || folder.Kind != "" {
			continue
		}
		path := normalizeLocalFolderRelative(folder.Relative)
		if relative == "" || strings.HasPrefix(path, prefix) {
			out = append(out, folder)
		}
	}
	return out
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func localPlaylistParent(relative string) string {
	parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(normalizeLocalFolderRelative(relative))))
	if parent == "." || parent == "/" {
		return ""
	}
	return strings.Trim(parent, "/")
}

func localPlaylistsAt(lib *library.Library, relative string) []library.Folder {
	if lib == nil {
		return nil
	}
	out := []library.Folder{}
	for _, folder := range lib.Folders {
		if folder.Source != "" || folder.Kind != "playlist" {
			continue
		}
		if localPlaylistParent(folder.Relative) == relative {
			out = append(out, folder)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return library.NaturalLess(out[i].Name, out[j].Name) })
	return out
}

func immediateLocalChildPaths(lib *library.Library, relative string) []string {
	children := []string{}
	seen := map[string]bool{}
	prefix := ""
	if relative != "" {
		prefix = relative + "/"
	}
	addPath := func(path string) {
		if path == relative {
			return
		}
		rest := path
		if relative != "" {
			if !strings.HasPrefix(path, prefix) {
				return
			}
			rest = strings.TrimPrefix(path, prefix)
		}
		if rest == "" {
			return
		}
		segment := strings.SplitN(rest, "/", 2)[0]
		child := segment
		if relative != "" {
			child = relative + "/" + segment
		}
		if !seen[child] {
			seen[child] = true
			children = append(children, child)
		}
	}
	for _, folder := range localDescendantFolders(lib, relative) {
		addPath(normalizeLocalFolderRelative(folder.Relative))
	}
	// A directory that contains only playlists still needs to be navigable.
	for _, folder := range lib.Folders {
		if folder.Source != "" || folder.Kind != "playlist" {
			continue
		}
		addPath(localPlaylistParent(folder.Relative))
	}
	sort.SliceStable(children, func(i, j int) bool { return library.NaturalLess(children[i], children[j]) })
	return children
}

func (a *API) localDirectoryPath(relative string) (string, error) {
	lib := a.librarySnapshot()
	if lib == nil || strings.TrimSpace(lib.Root) == "" {
		return "", errors.New("local library unavailable")
	}
	clean, err := safeLocalRelative(relative)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(lib.Root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(root, filepath.FromSlash(clean))
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("local media path escapes music root")
	}
	return real, nil
}

func (a *API) localDirectoryCover(relative string) string {
	if custom := a.customLocalDirectoryCover(relative); custom != "" {
		return custom
	}
	return a.automaticLocalDirectoryCover(relative)
}

func (a *API) localBrowseItemAsHome(child nasBrowseItem) HomeItem {
	if child.ProviderType == "local-metadata-root" {
		return HomeItem{
			ID: "local-metadata-root", Kind: "local-metadata-root", Title: child.Name,
			Subtitle: child.Subtitle, Cover: child.Cover, Provider: "local-library", ModifiedAt: child.ModifiedAt,
			OfflineAvailable: true, Capabilities: child.Capabilities,
			BrowseTarget: &ContentBrowseTarget{Provider: "local-library", Type: "metadata-root", ID: "metadata"},
		}
	}
	if child.ProviderType == "local-directory" {
		return HomeItem{
			ID: "local-dir:" + child.ProviderID, Kind: "local-directory", Title: child.Name,
			Subtitle: child.Subtitle, Cover: child.Cover, Provider: "local-library", ModifiedAt: child.ModifiedAt,
			OfflineAvailable: true, Capabilities: child.Capabilities,
			SpeechSourceType: child.SpeechSourceType, SpeechSourceRef: child.SpeechSourceRef,
			LocalBrowse: &LocalBrowseTarget{Path: child.ProviderID},
		}
	}
	item := HomeItem{
		ID: child.ProviderID, Kind: child.ProviderType, Title: child.Name, Subtitle: child.Subtitle,
		Cover: child.Cover, Provider: "local-library", OfflineAvailable: true, ModifiedAt: child.ModifiedAt,
		Capabilities: child.Capabilities, SpeechSourceType: child.SpeechSourceType, SpeechSourceRef: child.SpeechSourceRef,
	}
	if child.Command != nil {
		item.Command = *child.Command
		item.ResumePolicy = "position"
	}
	return item
}

func (a *API) localBrowseHomeItems(relative string) []HomeItem {
	resp, err := a.localBrowseChildren(relative)
	if err != nil {
		return []HomeItem{}
	}
	items := make([]HomeItem, 0, len(resp.Items))
	for _, child := range resp.Items {
		items = append(items, a.localBrowseItemAsHome(child))
	}
	return items
}

func (a *API) localLibraryRootItem(row HomeRowConfig) (HomeItem, bool) {
	lib := a.librarySnapshot()
	if lib == nil {
		return HomeItem{}, false
	}
	hasLocal := false
	for _, folder := range lib.Folders {
		if folder.Source == "" {
			hasLocal = true
			break
		}
	}
	if !hasLocal {
		return HomeItem{}, false
	}
	language := "de"
	if a.Store != nil || a.Player != nil {
		language = a.boxLanguage()
	}
	title := strings.TrimSpace(resolveLabel(row.Labels, language))
	if title == "" {
		title = mediaKindLabel(language, "local_media")
	}
	resp, _ := a.localBrowseChildren("")
	return HomeItem{
		ID: "local-root:" + row.ID, Kind: "local-directory", Title: title,
		Subtitle: mediaCountLabel(a.boxLanguage(), resp.Total), Cover: a.localDirectoryCover(""),
		Provider: "local-library", OfflineAvailable: true,
		Capabilities:     CapabilitiesForKind("local-directory"),
		SpeechSourceType: "media", SpeechSourceRef: row.ID,
		LocalBrowse: &LocalBrowseTarget{Path: ""},
	}, true
}

func (a *API) selectedLocalPathItem(relative string) (HomeItem, bool) {
	lib := a.librarySnapshot()
	if lib == nil {
		return HomeItem{}, false
	}
	clean, err := safeLocalRelative(relative)
	if err != nil || clean == "" {
		return HomeItem{}, false
	}
	direct, hasDirect := localFolderByRelative(lib, clean)
	children := immediateLocalChildPaths(lib, clean)
	playlists := localPlaylistsAt(lib, clean)
	if len(children) > 0 || len(playlists) > 0 {
		title := filepath.Base(filepath.FromSlash(clean))
		return HomeItem{
			ID:               "local-dir:" + clean,
			Kind:             "local-directory",
			Title:            title,
			Subtitle:         mediaCountLabel(a.boxLanguage(), len(children)+len(playlists)+boolInt(hasDirect)),
			Cover:            a.localDirectoryCover(clean),
			Provider:         "local-library",
			OfflineAvailable: true,
			Capabilities:     CapabilitiesForKind("local-directory"),
			SpeechSourceType: "local-directory",
			SpeechSourceRef:  clean,
			LocalBrowse:      &LocalBrowseTarget{Path: clean},
		}, true
	}
	if hasDirect {
		cover := a.localFolderArtwork(direct)
		return HomeItem{
			ID: direct.ID, Kind: "local-folder", Title: direct.Name, ModifiedAt: direct.ModifiedAt,
			Subtitle: trackCountLabel(a.boxLanguage(), len(direct.Tracks)), Cover: cover,
			ResumePolicy: "position", Provider: "local-library", OfflineAvailable: true,
			Command:          core.Command{Action: "folder", FolderID: direct.ID, Cover: cover},
			Capabilities:     CapabilitiesForKind("local-folder"),
			SpeechSourceType: "library-folder", SpeechSourceRef: direct.ID,
		}, true
	}
	return HomeItem{}, false
}

func (a *API) localBrowseChildren(relative string) (nasBrowseResponse, error) {
	return a.localBrowseChildrenSorted(relative, "")
}

// localBrowseChildrenSorted applies a row's sort mode at every browse depth.
func (a *API) localBrowseChildrenSorted(relative, mode string) (nasBrowseResponse, error) {
	language := a.boxLanguage()
	clean, err := safeLocalRelative(relative)
	resp := nasBrowseResponse{ParentType: "local-directory", ParentID: clean, Items: []nasBrowseItem{}, Complete: true}
	if err != nil {
		return resp, err
	}
	lib := a.librarySnapshot()
	if lib == nil {
		return resp, errors.New("local library unavailable")
	}
	children := immediateLocalChildPaths(lib, clean)
	playlists := localPlaylistsAt(lib, clean)

	// The complete local library exposes an optional metadata-derived view in
	// addition to the user's physical folder tree. Path-selected rows stay
	// literal and therefore do not gain this synthetic node.
	if clean == "" && lib.Metadata.HasContent() {
		resp.Items = append(resp.Items, nasBrowseItem{
			ProviderType: "local-metadata-root", ProviderID: "metadata",
			Name: a.localMetadataLabel("root"), Subtitle: a.localMetadataSummary(lib),
			Cover: library.DefaultCover, Capabilities: CapabilitiesForKind("local-metadata-root"),
		})
	}

	// If the current directory itself contains audio as well as subfolders,
	// expose that playable folder first instead of making those tracks vanish.
	if direct, ok := localFolderByRelative(lib, clean); ok && (clean == "" || len(children) > 0 || len(playlists) > 0) {
		cover := a.localFolderArtwork(direct)
		cmd := core.Command{Action: "folder", FolderID: direct.ID, Cover: cover}
		resp.Items = append(resp.Items, nasBrowseItem{
			ProviderType: "local-folder", ProviderID: direct.ID, ProviderURI: clean,
			Name: direct.Name, Subtitle: trackCountLabel(language, len(direct.Tracks)), Cover: cover, ModifiedAt: direct.ModifiedAt,
			Capabilities: CapabilitiesForKind("local-folder"), Command: &cmd,
			SpeechSourceType: "library-folder", SpeechSourceRef: direct.ID,
		})
	}

	for _, playlist := range playlists {
		cover := a.localFolderArtwork(playlist)
		cmd := core.Command{Action: "folder", FolderID: playlist.ID, Cover: cover}
		resp.Items = append(resp.Items, nasBrowseItem{
			ProviderType: "local-playlist", ProviderID: playlist.ID, ProviderURI: playlist.Relative,
			Name: playlist.Name, Subtitle: trackCountLabel(language, len(playlist.Tracks)) + " · " + mediaKindLabel(language, "playlist"), Cover: cover, ModifiedAt: playlist.ModifiedAt,
			Capabilities: CapabilitiesForKind("local-playlist"), Command: &cmd,
			SpeechSourceType: "library-folder", SpeechSourceRef: playlist.ID,
		})
	}

	for _, childPath := range children {
		direct, hasDirect := localFolderByRelative(lib, childPath)
		deeper := immediateLocalChildPaths(lib, childPath)
		childPlaylists := localPlaylistsAt(lib, childPath)
		name := filepath.Base(filepath.FromSlash(childPath))
		if len(deeper) > 0 || len(childPlaylists) > 0 {
			resp.Items = append(resp.Items, nasBrowseItem{
				ProviderType: "local-directory", ProviderID: childPath, ProviderURI: childPath,
				Name: name, Subtitle: mediaCountLabel(language, len(deeper)+len(childPlaylists)+boolInt(hasDirect)), Cover: a.localDirectoryCover(childPath),
				ModifiedAt:       newestLibraryFolderModification(localDescendantFolders(lib, childPath)),
				Capabilities:     CapabilitiesForKind("local-directory"),
				SpeechSourceType: "local-directory", SpeechSourceRef: childPath,
			})
			continue
		}
		if hasDirect {
			cover := a.localFolderArtwork(direct)
			cmd := core.Command{Action: "folder", FolderID: direct.ID, Cover: cover}
			resp.Items = append(resp.Items, nasBrowseItem{
				ProviderType: "local-folder", ProviderID: direct.ID, ProviderURI: childPath,
				Name: direct.Name, Subtitle: trackCountLabel(language, len(direct.Tracks)), Cover: cover, ModifiedAt: direct.ModifiedAt,
				Capabilities: CapabilitiesForKind("local-folder"), Command: &cmd,
				SpeechSourceType: "library-folder", SpeechSourceRef: direct.ID,
			})
		}
	}
	sortLibraryBrowseItems(resp.Items, mode)
	resp.Total = len(resp.Items)
	return resp, nil
}

func (a *API) registerLocalBrowseRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/local/content/children", func(w http.ResponseWriter, r *http.Request) {
		result, err := a.localBrowseChildren(r.URL.Query().Get("path"))
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /api/local/directory-cover", func(w http.ResponseWriter, r *http.Request) {
		relative := r.URL.Query().Get("path")
		if custom := a.customLocalDirectoryCover(relative); custom != "" {
			http.Redirect(w, r, custom, http.StatusTemporaryRedirect)
			return
		}
		dir, err := a.localDirectoryPath(relative)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		cover := library.FindDirectoryCover(dir)
		if cover == "" {
			http.NotFound(w, r)
			return
		}
		if lib := a.librarySnapshot(); lib == nil || lib.Validate(cover) != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, cover)
	})
}
