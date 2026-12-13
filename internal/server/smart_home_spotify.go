package server

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

func (a *API) smartHomeSpotifyPreload(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if !haV1Parse(w, r, &in) {
		return
	}
	if a.Store != nil {
		cfg, e := a.Store.LoadSpotifySmartSync()
		if e == nil && cfg.Enabled {
			if e = a.startSpotifySmartSync(); e != nil {
				haV1Error(w, 409, "unavailable", e.Error())
				return
			}
			jsonResponse(w, 202, map[string]bool{"accepted": true})
			return
		}
	}
	if _, err := a.StartSpotifyPreload(preloadTracks); err != nil {
		haV1Error(w, 409, "unavailable", "Spotify preload unavailable or already running")
		return
	}
	jsonResponse(w, 202, map[string]bool{"accepted": true})
}
func (a *API) smartHomeSpotifyPreloadStatus(w http.ResponseWriter, r *http.Request) {
	if a.Store != nil {
		if cfg, e := a.Store.LoadSpotifySmartSync(); e == nil && cfg.Enabled {
			jsonResponse(w, 200, a.smartSyncStatus())
			return
		}
	}
	st := a.preload.snapshot()
	st.Current = ""
	st.Message = ""
	jsonResponse(w, 200, st)
}
func (a *API) smartHomeSpotifyPlaylists(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Library unavailable")
		return
	}
	if cfg, e := a.Store.LoadSpotifySmartSync(); e == nil && cfg.Enabled {
		st, e := a.Store.LoadSpotifySmartSyncState()
		if e == nil {
			names := []string{}
			for _, p := range st.Playlists {
				if len(names) >= 40 {
					break
				}
				names = append(names, fmt.Sprintf("%s · %d", p.Name, p.Items))
			}
			jsonResponse(w, 200, names)
			return
		}
	}
	items, err := a.Store.ListAllSpotifyContentItems()
	if err != nil {
		haV1Error(w, 503, "unavailable", "Library unavailable")
		return
	}
	names := []string{}
	seen := map[string]bool{}
	for _, it := range items {
		if it.ProviderType != "playlist" || seen[it.ProviderID] {
			continue
		}
		seen[it.ProviderID] = true
		n := strings.TrimSpace(firstText(it.DisplayName, it.ProviderName))
		if n == "" {
			continue
		}
		if len([]rune(n)) > 60 {
			n = string([]rune(n)[:60])
		}
		names = append(names, n)
		if len(names) >= 40 {
			break
		}
	}
	sort.Strings(names)
	jsonResponse(w, 200, names)
}
