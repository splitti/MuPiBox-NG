package server

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"net/http"
	"strings"
)

func sdkLibraryProvider(f library.Folder) string {
	if isUSBSource(f.Source) {
		return usbProvider
	}
	if f.Source != "" || (len(f.Tracks) > 0 && f.Tracks[0].Provider == "nas") {
		return "nas-library"
	}
	return "local-library"
}

func sdkLibraryPage(offset, limit int) (int, bool) {
	if limit == 0 {
		limit = 50
	}
	return limit, offset >= 0 && limit > 0 && limit <= 100
}

func sdkLibraryID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// Only the already indexed local/NAS media catalog is exposed. Apps cannot
// cause filesystem walks, provider searches, path reads or network requests.
func (a *API) handlePluginSDKLibrary(w http.ResponseWriter, r *http.Request, method string, payload json.RawMessage) {
	lib := a.librarySnapshot()
	invalid := func() { problem(w, 400, errors.New("invalid library payload")) }
	if lib == nil {
		problem(w, 503, errors.New("library unavailable"))
		return
	}
	switch method {
	case "library.folders":
		var input struct {
			Query  string `json:"query"`
			Offset int    `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if decodeSDKPlayback(payload, &input) != nil || len(input.Query) > 80 {
			invalid()
			return
		}
		limit, ok := sdkLibraryPage(input.Offset, input.Limit)
		if !ok {
			invalid()
			return
		}
		q := strings.ToLower(strings.TrimSpace(input.Query))
		localAllowed := a.pluginSDKParentalAllowed("local-library") == nil
		nasAllowed := a.pluginSDKParentalAllowed("nas-library") == nil
		usbAllowed := a.pluginSDKParentalAllowed(usbProvider) == nil
		results := make([]map[string]any, 0, 100)
		start := min(input.Offset, len(lib.Folders))
		end := start + min(500, len(lib.Folders)-start)
		i := start
		for ; i < end && len(results) < limit; i++ {
			f := lib.Folders[i]
			if len(f.Tracks) == 0 || !sdkLibraryID(f.ID) || (sdkLibraryProvider(f) == "local-library" && !localAllowed || sdkLibraryProvider(f) == "nas-library" && !nasAllowed || sdkLibraryProvider(f) == usbProvider && !usbAllowed) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(f.Name), q) {
				continue
			}
			results = append(results, map[string]any{"id": f.ID, "title": truncateRunes(f.Name, 160), "provider": sdkLibraryProvider(f), "trackCount": len(f.Tracks)})
		}
		next := -1
		if i < len(lib.Folders) {
			next = i
		}
		jsonResponse(w, 200, map[string]any{"folders": results, "nextOffset": next})
	case "library.tracks":
		var input struct {
			FolderID string `json:"folder_id"`
			Offset   int    `json:"offset"`
			Limit    int    `json:"limit"`
		}
		if decodeSDKPlayback(payload, &input) != nil || !sdkLibraryID(input.FolderID) {
			invalid()
			return
		}
		limit, ok := sdkLibraryPage(input.Offset, input.Limit)
		if !ok {
			invalid()
			return
		}
		f, ok := lib.Folder(input.FolderID)
		if !ok || len(f.Tracks) == 0 || a.pluginSDKParentalAllowed(sdkLibraryProvider(f)) != nil {
			problem(w, 404, errors.New("folder unavailable"))
			return
		}
		start := min(input.Offset, len(f.Tracks))
		end := start + min(limit, len(f.Tracks)-start)
		tracks := make([]map[string]any, 0, end-start)
		for i := start; i < end; i++ {
			item := f.Tracks[i]
			tracks = append(tracks, map[string]any{"index": i, "track_id": item.ID, "revision": item.IndexedRevision, "title": truncateRunes(firstText(item.Metadata.Title, item.Title), 160)})
		}
		next := -1
		if end < len(f.Tracks) {
			next = end
		}
		jsonResponse(w, 200, map[string]any{"tracks": tracks, "nextOffset": next})
	case "library.play":
		var input struct {
			FolderID string `json:"folder_id"`
			Index    *int   `json:"index"`
			TrackID  string `json:"track_id"`
			Revision string `json:"revision"`
		}
		if decodeSDKPlayback(payload, &input) != nil || !sdkLibraryID(input.FolderID) || (input.Index != nil && *input.Index < 0) || ((input.TrackID != "" || input.Revision != "") && (input.Index == nil || !sdkLibraryID(input.TrackID) || !sdkLibraryID(input.Revision))) {
			invalid()
			return
		}
		f, ok := lib.Folder(input.FolderID)
		if !ok || len(f.Tracks) == 0 || a.pluginSDKParentalAllowed(sdkLibraryProvider(f)) != nil {
			problem(w, 404, errors.New("folder unavailable"))
			return
		}
		cmd := core.Command{Action: "folder", FolderID: f.ID, Restart: true}
		if input.Index != nil {
			if *input.Index >= len(f.Tracks) {
				if input.TrackID != "" {
					problem(w, 409, core.ErrLibrarySelectionChanged)
				} else {
					invalid()
				}
				return
			}
			if input.TrackID != "" && (f.Tracks[*input.Index].ID != input.TrackID || (input.Revision != "" && f.Tracks[*input.Index].IndexedRevision != input.Revision)) {
				problem(w, 409, core.ErrLibrarySelectionChanged)
				return
			}
			cmd.ExpectedTrackID, cmd.ExpectedTrackRevision = input.TrackID, input.Revision
			cmd.Action = "resume"
			cmd.ItemIndex = *input.Index
		}
		if a.Player == nil {
			problem(w, 409, errors.New("player unavailable"))
			return
		}
		if err := a.parentalCommandAllowed(cmd); err != nil {
			problem(w, 403, errors.New("playback forbidden"))
			return
		}
		if err := a.pauseSpotifyIfPlaying(cmd.Action); err != nil {
			problem(w, 409, errors.New("playback unavailable"))
			return
		}
		if err := a.Player.Execute(cmd); err != nil {
			if errors.Is(err, core.ErrLibrarySelectionChanged) {
				problem(w, 409, core.ErrLibrarySelectionChanged)
				return
			}
			problem(w, 409, errors.New("playback unavailable"))
			return
		}
		jsonResponse(w, 200, a.nowPlaying())
	default:
		invalid()
	}
}
