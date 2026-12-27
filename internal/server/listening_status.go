package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"mupibox/internal/store"
)

// ListeningStatus is an *ever-heard* state, not the current resume checkpoint.
// Providers without a reliable chapter list do not get a falsely completed album.
type ListeningStatus struct {
	State        string `json:"state"`
	Percent      int    `json:"percent"`
	Plays        int    `json:"plays,omitempty"`
	ManualStatus string `json:"manual_status,omitempty"`
}

func recordPercent(p store.ListeningRecord) int {
	if p.Completed {
		return 100
	}
	if p.DurationMS <= 0 {
		if p.PositionMS > 0 {
			return 1
		}
		return 0
	}
	n := int(p.PositionMS * 100 / p.DurationMS)
	if n < 0 {
		return 0
	}
	if n > 99 {
		return 99
	}
	if n == 0 && p.PositionMS > 0 {
		return 1
	}
	return n
}

func selectListeningStatus(item HomeItem, records []store.ListeningRecord, knownTracks []string) ListeningStatus {
	status := ListeningStatus{State: "unheard"}
	normalizeHomeItemTargets(&item)
	target := item.PlaybackTarget
	if target == nil {
		return status
	}
	id := strings.TrimSpace(target.URI)
	if id == "" {
		id = strings.TrimSpace(target.ID)
	}
	if id == "" {
		id = strings.TrimSpace(item.Command.FolderID)
	}
	if id == "" {
		return status
	}
	provider := target.Provider
	if provider == "" {
		provider = item.Provider
	}
	album := target.Type == "local-folder" || target.Type == "spotify-album" || target.Type == "audible-book" ||
		target.Type == "spotify-playlist" || target.Type == "spotify-show"
	// A Spotify Connect device (or a resumed local track) may save the
	// correct track ID without a matching album context. When the album's
	// actual catalogue is known, its membership is authoritative and
	// avoids dropping correctly heard chapters from album progress.
	knownTrackSet := make(map[string]bool, len(knownTracks))
	for _, trackID := range knownTracks {
		knownTrackSet[trackID] = true
	}
	matches := map[string]store.ListeningRecord{}
	for _, rec := range records {
		if rec.Provider == "radio" {
			continue
		}
		belongs := false
		if album {
			belongs = rec.ContextID == id || knownTrackSet[rec.MediaID] ||
				(target.Type == "audible-book" && rec.MediaID == id)
		} else {
			belongs = rec.MediaID == id || (target.TrackID != "" && rec.MediaID == target.TrackID)
			if target.Type == "local-track" && rec.ContextID == target.ID && rec.MediaID == target.TrackID {
				belongs = true
			}
		}
		if !belongs {
			continue
		}
		if provider == "local-library" && rec.Provider != "local" {
			continue
		}
		if provider == usbProvider && rec.Provider != "usb" {
			continue
		}
		if provider == "nas-library" && rec.Provider != "nas" && rec.Provider != "local" {
			continue
		}
		if provider == "spotify" && rec.Provider != "spotify" {
			continue
		}
		if provider == "audible" && rec.Provider != "audible" {
			continue
		}
		if provider == "ard-sounds" && rec.Provider != "ard-sounds" {
			continue
		}
		if provider == "podcast" && rec.Provider != "podcast" {
			continue
		}
		// Keep the most complete history when multiple provider accounts
		// have recorded the same title. No account details leave the server.
		old, exists := matches[rec.MediaID]
		if !exists || recordPercent(rec) > recordPercent(old) {
			matches[rec.MediaID] = rec
		}
	}
	total := 0
	if len(knownTracks) > 0 {
		for _, trackID := range knownTracks {
			track, ok := matches[trackID]
			if !ok {
				continue
			}
			status.Percent += recordPercent(track)
			if track.Completed {
				total++
			}
			if track.PlayCount > status.Plays {
				status.Plays = track.PlayCount
			}
		}
		status.Percent /= len(knownTracks)
		if total == len(knownTracks) {
			status.State = "completed"
			status.Percent = 100
		} else if len(matches) > 0 {
			status.State = "started"
		}
		return status
	}
	if len(matches) == 0 {
		return status
	}
	best := 0
	allDone := true
	for _, rec := range matches {
		progress := recordPercent(rec)
		if progress > best {
			best = progress
		}
		if !rec.Completed {
			allDone = false
		}
		if rec.PlayCount > status.Plays {
			status.Plays = rec.PlayCount
		}
	}
	status.Percent = best
	// A single episode/track is directly verifiable; an album with an
	// unavailable catalogue cannot safely be inferred from one finished song.
	if !album && allDone || target.Type == "audible-book" && allDone && len(matches) == 1 {
		status.State = "completed"
		status.Percent = 100
	} else {
		status.State = "started"
	}
	return status
}

func (a *API) listeningTrackIDs(item HomeItem) []string {
	normalizeHomeItemTargets(&item)
	target := item.PlaybackTarget
	if target == nil {
		return nil
	}
	if target.Type == "local-folder" {
		if lib := a.librarySnapshot(); lib != nil {
			if folder, ok := lib.Folder(target.ID); ok {
				ids := make([]string, 0, len(folder.Tracks))
				for _, t := range folder.Tracks {
					ids = append(ids, t.ID)
				}
				return ids
			}
		}
	}
	if target.Type == "spotify-album" && a.Store != nil {
		id := strings.TrimPrefix(target.URI, "spotify:album:")
		if id == "" {
			id = target.ID
		}
		raw, ok, _, err := a.Store.GetSpotifyCache("album-tracks", id)
		if err == nil && ok {
			var tracks []struct {
				ID  string `json:"id"`
				URI string `json:"uri"`
			}
			if json.Unmarshal([]byte(raw), &tracks) == nil {
				ids := make([]string, 0, len(tracks))
				for _, t := range tracks {
					uri := t.URI
					if uri == "" && t.ID != "" {
						uri = "spotify:track:" + t.ID
					}
					if uri != "" {
						ids = append(ids, uri)
					}
				}
				return ids
			}
		}
	}
	return nil
}

// The history table contains only chapters that have already started. For
// albums available in the library/catalogue, show the complete chapter count
// rather than the misleading "heard / heard+1" denominator. Unknown catalogues
// are explicitly labelled as recorded-only in the Admin UI.
func (a *API) listeningContextsWithCatalogue(contexts []store.ListeningContext, history []store.ListeningRecord) []store.ListeningContext {
	for i := range contexts {
		c := &contexts[i]
		item := HomeItem{Provider: c.Provider, PlaybackTarget: &PlaybackTarget{ID: c.ContextID}}
		switch c.Provider {
		case "local":
			item.Provider = "local-library"
			item.PlaybackTarget.Provider = "local-library"
			item.PlaybackTarget.Type = "local-folder"
		case "nas":
			item.Provider = "nas-library"
			item.PlaybackTarget.Provider = "nas-library"
			item.PlaybackTarget.Type = "local-folder"
		case "usb":
			item.Provider = usbProvider
			item.PlaybackTarget.Provider = usbProvider
			item.PlaybackTarget.Type = "local-folder"
		case "spotify":
			if !strings.HasPrefix(c.ContextID, "spotify:album:") {
				continue
			}
			item.PlaybackTarget.Provider = "spotify"
			item.PlaybackTarget.Type = "spotify-album"
			item.PlaybackTarget.URI = c.ContextID
		default:
			continue
		}
		known := make(map[string]bool)
		for _, id := range a.listeningTrackIDs(item) {
			if id != "" {
				known[id] = true
			}
		}
		if len(known) == 0 {
			continue
		}
		completed := make(map[string]bool)
		for _, rec := range history {
			if !known[rec.MediaID] || !rec.Completed {
				continue
			}
			// Spotify Connect sometimes saves a track without album context;
			// catalogue membership identifies it reliably. NAS playback may
			// have been recorded under the local provider before a remount.
			if rec.Provider == c.Provider || c.Provider == "nas" && rec.Provider == "local" {
				completed[rec.MediaID] = true
			}
		}
		c.Tracks = len(known)
		c.Completed = len(completed)
		c.TotalKnown = true
	}
	return contexts
}

func (a *API) registerListeningStatusRoutes(mux *http.ServeMux) {
	// Admin-only endpoints share the existing /api/admin/* session gate.
	// Full reset additionally requires a typed confirmation token.
	mux.HandleFunc("GET /api/admin/listening-history", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Store == nil {
			problem(w, 503, errors.New("storage unavailable"))
			return
		}
		a.profileSwitchMu.Lock()
		defer a.profileSwitchMu.Unlock()
		profile := strings.TrimSpace(r.URL.Query().Get("profile"))
		snapshot := a.parentalRuntimeSnapshot()
		if profile != "" {
			if _, ok := snapshot.Profiles[profile]; !ok {
				problem(w, 404, errors.New("unknown profile"))
				return
			}
		}
		contexts, err := a.Store.ListListeningContextsForProfile(profile, 500)
		if err != nil {
			problem(w, 500, err)
			return
		}
		history, err := a.Store.ListListeningHistoryForProfile(profile)
		if err != nil {
			problem(w, 500, err)
			return
		}
		contexts = a.listeningContextsWithCatalogue(contexts, history)
		w.Header().Set("Cache-Control", "no-store")
		profiles := []map[string]string{}
		for _, p := range profileList(snapshot).Profiles {
			profiles = append(profiles, map[string]string{"id": p.ID, "name": p.Name})
		}
		jsonResponse(w, 200, map[string]any{"contexts": contexts, "profile": profile, "profiles": profiles})
	})
	mux.HandleFunc("POST /api/admin/listening-history/reset", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Store == nil {
			problem(w, 503, errors.New("storage unavailable"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var input struct {
			Profile   string `json:"profile,omitempty"`
			Scope     string `json:"scope"`
			Provider  string `json:"provider"`
			ContextID string `json:"context_id"`
			Confirm   string `json:"confirm"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		a.profileSwitchMu.Lock()
		defer a.profileSwitchMu.Unlock()
		if input.Profile != "" {
			if _, ok := a.parentalRuntimeSnapshot().Profiles[input.Profile]; !ok {
				problem(w, 404, errors.New("unknown profile"))
				return
			}
		}
		a.listeningStatusMu.Lock()
		defer a.listeningStatusMu.Unlock()
		if input.Confirm != "RESET_LISTENING_HISTORY" {
			problem(w, 400, errors.New("reset confirmation required"))
			return
		}
		switch input.Scope {
		case "all":
			if input.Provider != "" || input.ContextID != "" {
				problem(w, 400, errors.New("full reset must not specify an individual context"))
				return
			}
		case "item":
			if strings.TrimSpace(input.Provider) == "" || strings.TrimSpace(input.ContextID) == "" {
				problem(w, 400, errors.New("provider and context_id required"))
				return
			}
		default:
			problem(w, 400, errors.New("scope must be all or item"))
			return
		}
		affected, err := a.Store.ResetListeningHistoryForProfile(input.Profile, input.Provider, input.ContextID)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"reset": true, "tracks_removed": affected})
	})
	mux.HandleFunc("POST /api/listening-status/resolve", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("storage unavailable"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 512*1024)
		var request struct {
			Items []HomeItem `json:"items"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		a.profileSwitchMu.Lock()
		defer a.profileSwitchMu.Unlock()
		policy := a.activeProgressPolicy()
		profile := policy.Profile
		a.listeningStatusMu.Lock()
		defer a.listeningStatusMu.Unlock()
		if len(request.Items) > 200 {
			problem(w, http.StatusBadRequest, errors.New("maximum 200 items"))
			return
		}
		history, err := a.Store.ListListeningHistoryWithPolicy(profile, policy.AudibleShared)
		if err != nil {
			problem(w, 500, err)
			return
		}
		overrides, err := a.Store.ListeningOverridesForProfile(profile)
		if err != nil {
			problem(w, 500, err)
			return
		}
		remembered, err := a.Store.ListeningCompletedAlbumsForProfile(profile)
		if err != nil {
			problem(w, 500, err)
			return
		}
		result := map[string]ListeningStatus{}
		for _, item := range request.Items {
			if parentalProviderBlocked(a.parentalSettings(), item.Provider) {
				continue
			}
			key := favoriteKey(item)
			if key == "" || len(key) > 1024 {
				continue
			}
			knownTracks := a.listeningTrackIDs(item)
			status := selectListeningStatus(item, history, knownTracks)
			// A formerly cached partial catalogue must not keep an album
			// green after the complete chapter list becomes available.
			if remembered[key] && len(knownTracks) > 0 && status.State != "completed" &&
				item.PlaybackTarget != nil && (item.PlaybackTarget.Type == "local-folder" || item.PlaybackTarget.Type == "spotify-album") {
				if err := a.Store.ForgetCompletedAlbum(store.ProfileListeningKey(profile, key)); err != nil {
					problem(w, 500, err)
					return
				}
				delete(remembered, key)
			}
			if status.State == "completed" && !remembered[key] && item.PlaybackTarget != nil &&
				(item.PlaybackTarget.Type == "local-folder" || item.PlaybackTarget.Type == "spotify-album") {
				if err := a.Store.RememberCompletedAlbum(store.ProfileListeningKey(profile, key)); err != nil {
					problem(w, 500, err)
					return
				}
				remembered[key] = true
			}
			if remembered[key] {
				status.State = "completed"
				status.Percent = 100
			}
			switch overrides[key] {
			case "completed":
				status.State = "completed"
				status.Percent = 100
				status.ManualStatus = "completed"
			case "unheard":
				status.State = "unheard"
				status.Percent = 0
				status.ManualStatus = "unheard"
			}
			result[key] = status
		}
		jsonResponse(w, 200, map[string]any{"statuses": result})
	})
	mux.HandleFunc("POST /api/listening-status/mark", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, errors.New("storage unavailable"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 20*1024)
		var request struct {
			Scope  string   `json:"scope"`
			Item   HomeItem `json:"item"`
			Status string   `json:"status"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		item, err := cleanFavorite(request.Item)
		if err != nil {
			problem(w, 400, err)
			return
		}
		if parentalProviderBlocked(a.parentalSettings(), item.Provider) {
			problem(w, 403, errors.New("provider locked"))
			return
		}
		if item.PlaybackTarget == nil || item.PlaybackTarget.Provider == "radio" ||
			strings.Contains(item.PlaybackTarget.Type, "radio") {
			problem(w, 400, errors.New("only playable on-demand media may be marked"))
			return
		}
		a.profileSwitchMu.Lock()
		defer a.profileSwitchMu.Unlock()
		profile := a.activeProgressProfile()
		if (profile != "" || request.Scope != "") && request.Scope != favoriteScope(profile) {
			problem(w, 409, errors.New("profile changed"))
			return
		}
		a.listeningStatusMu.Lock()
		defer a.listeningStatusMu.Unlock()
		key := favoriteKey(item)
		if err := a.Store.MarkListeningStatus(store.ProfileListeningKey(profile, key), request.Status); err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"key": key, "status": request.Status})
	})
}
