package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

// Parents mark albums as heard or not heard, for one child or for the box.

const listeningAdminLimit = 200

type listeningAlbum struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Status string `json:"status"` // "", "completed", "unheard"
}

func localAlbumProvider(source string) string {
	switch {
	case source == "":
		return "local-library"
	case isUSBSource(source):
		return usbProvider
	}
	return "nas-library"
}

// providerAlbums are the Spotify albums on the box, as the home rows show
// them. Their id is the key itself. TIDAL albums are browse-only tiles without
// a listening mark on the display, so they are not offered.
func (a *API) providerAlbums() []listeningAlbum {
	if a.Store == nil {
		return nil
	}
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return nil
	}
	var out []listeningAlbum
	seen := map[string]bool{}
	for _, category := range nav.Categories {
		for _, row := range category.Rows {
			if row.Provider != "spotify" {
				continue
			}
			for _, item := range a.homeItemsForRow(HomeRowConfig{ID: row.ID, Provider: row.Provider, SourceType: row.SourceType, SourceRef: row.SourceRef}) {
				if t := item.PlaybackTarget; t == nil || !strings.Contains(t.Type, "album") {
					continue
				}
				if key := favoriteKey(item); key != "" && !seen[key] {
					seen[key] = true
					out = append(out, listeningAlbum{ID: key, Name: item.Title, Source: row.Provider})
				}
			}
		}
	}
	return out
}

// adminAlbums lists the albums of the own music and Spotify whose name
// or folder matches. The key is the one the display uses for the same album.
func (a *API) adminAlbums(query string) (albums []listeningAlbum, keys []string, total int) {
	albums = []listeningAlbum{}
	lib := a.librarySnapshot()
	query = strings.ToLower(strings.TrimSpace(query))
	for _, album := range a.providerAlbums() {
		if strings.Contains(strings.ToLower(album.Name), query) {
			albums = append(albums, album)
		}
	}
	if lib == nil {
		lib = &library.Library{}
	}
	for _, f := range lib.Folders {
		if f.Kind != "" || len(f.Tracks) == 0 || !strings.Contains(strings.ToLower(f.Name+"\n"+f.Relative), query) {
			continue
		}
		albums = append(albums, listeningAlbum{ID: f.ID, Name: f.Name, Source: localAlbumProvider(f.Source)})
	}
	slices.SortFunc(albums, func(x, y listeningAlbum) int {
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	total = len(albums)
	albums = albums[:min(total, listeningAdminLimit)]
	for _, album := range albums {
		if strings.Contains(album.ID, "|") {
			keys = append(keys, album.ID)
			continue
		}
		keys = append(keys, favoriteKey(HomeItem{PlaybackTarget: &PlaybackTarget{Provider: album.Source, Type: "local-folder", ID: album.ID}}))
	}
	return
}

// listeningProfiles are the children by id; an empty id stands for the box
// without a chosen child.
func (a *API) listeningProfiles() map[string]string {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	out := map[string]string{}
	for id, p := range a.loadParentalRuntimeLocked().Profiles {
		out[id] = p.Name
	}
	return out
}

func (a *API) registerListeningAdminRoutes(mux *http.ServeMux) {
	list := func(w http.ResponseWriter, profile, query string) {
		overrides, err := a.Store.ListeningOverridesForProfile(profile)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		albums, keys, total := a.adminAlbums(query)
		for i := range albums {
			albums[i].Status = overrides[keys[i]]
		}
		jsonResponse(w, http.StatusOK, map[string]any{"profiles": a.listeningProfiles(), "albums": albums, "total": total})
	}
	ready := func(w http.ResponseWriter, profile string) bool {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("storage unavailable"))
			return false
		}
		if _, ok := a.listeningProfiles()[profile]; profile != "" && !ok {
			problem(w, http.StatusBadRequest, errors.New("unknown profile"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/listening/albums", func(w http.ResponseWriter, r *http.Request) {
		if profile := r.URL.Query().Get("profile"); ready(w, profile) {
			list(w, profile, r.URL.Query().Get("q"))
		}
	})
	mux.HandleFunc("PUT /api/admin/listening/albums", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Profile string   `json:"profile"`
			Query   string   `json:"q"`
			IDs     []string `json:"ids"`
			Status  string   `json:"status"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if !ready(w, input.Profile) {
			return
		}
		if len(input.IDs) == 0 || len(input.IDs) > listeningAdminLimit {
			problem(w, http.StatusBadRequest, errors.New("choose albums"))
			return
		}
		lib := a.librarySnapshot()
		var keys []string
		known := map[string]bool{}
		for _, album := range a.providerAlbums() {
			known[album.ID] = true
		}
		for _, id := range input.IDs {
			if known[id] {
				keys = append(keys, id)
				continue
			}
			folder, ok := library.Folder{}, false
			if lib != nil {
				folder, ok = lib.Folder(id)
			}
			if !ok {
				problem(w, http.StatusNotFound, errors.New("the album no longer exists"))
				return
			}
			keys = append(keys, favoriteKey(HomeItem{PlaybackTarget: &PlaybackTarget{Provider: localAlbumProvider(folder.Source), Type: "local-folder", ID: id}}))
		}
		a.listeningStatusMu.Lock()
		defer a.listeningStatusMu.Unlock()
		for _, key := range keys {
			if err := a.Store.MarkListeningStatus(store.ProfileListeningKey(input.Profile, key), input.Status); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
		}
		list(w, input.Profile, input.Query)
	})
}
