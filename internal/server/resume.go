package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

const spotifyProgressSaveInterval = 10 * time.Second

// Profile changes never copy the previous child's paused Connect position.
// An explicit local selection or a subsequently observed fresh session
// establishes the next owner. All persisted accounts are still real account
// IDs internally namespaced for the selected profile.
func (a *API) syncSpotifyProgressProfileLocked(profile string, status spotify.Status) {
	if !a.spotifyProgressProfileKnown {
		a.spotifyProgressProfileKnown = true
		a.spotifyProgressProfile = profile
		return
	}
	if a.spotifyProgressProfile == profile {
		return
	}
	a.spotifyProgressProfile = profile
	a.spotifyProgressBlockedURI = ""
	if status.Track != nil {
		a.spotifyProgressBlockedURI = status.Track.URI
	}
	if a.spotifyProgressLast.MediaID != "" {
		a.spotifyProgressBlockedURI = a.spotifyProgressLast.MediaID
	}
	a.spotifyProgressAwaitStart = true
	a.spotifyProgressSawIdle = !status.Playing()
	a.spotifyProgressLast = store.Progress{}
	a.spotifyProgressLastSave = time.Time{}
	a.spotifyProgressContext = ""
	a.spotifyProgressPendingContext = ""
	a.spotifyProgressPendingTarget = ""
	a.spotifyProgressPendingFromMedia = ""
	a.spotifyProgressHold = ""
	a.spotifyProgressHoldSeen = false
}

func (a *API) beginSpotifyProgressContextSwitch(contextID, targetMediaID string, status spotify.Status) {
	a.spotifyProgressMu.Lock()
	defer a.spotifyProgressMu.Unlock()
	a.syncSpotifyProgressProfileLocked(a.activeProgressProfile(), status)
	a.spotifyProgressAwaitStart = false
	a.spotifyProgressHold, a.spotifyProgressHoldSeen = "", false
	a.spotifyProgressPendingContext = strings.TrimSpace(contextID)
	a.spotifyProgressPendingTarget = strings.TrimSpace(targetMediaID)
	a.spotifyProgressPendingFromMedia = ""
	if status.Track != nil {
		a.spotifyProgressPendingFromMedia = strings.TrimSpace(status.Track.URI)
	}
}

// armSpotifyProgressHold mirrors core's fresh-start hold
// (internal/core/progress_policy.go, audit FINDING-005): a category tap on a
// Spotify album that already holds an unfinished checkpoint writes no
// checkpoint of its own until the first track played core.FreshStartHoldMS,
// ended or was skipped -- an accidental tap must not bury the older position
// in "Zuletzt gehört". Call after beginSpotifyProgressContextSwitch.
func (a *API) armSpotifyProgressHold(contextID, account string) {
	if a.Store == nil || strings.TrimSpace(contextID) == "" {
		return
	}
	buried, err := a.Store.HasUnfinishedProgressInContext("spotify", store.ProfileProgressAccount(a.activeProgressProfile(), "spotify", account), contextID, "")
	if err != nil || !buried {
		return
	}
	a.spotifyProgressMu.Lock()
	a.spotifyProgressHold, a.spotifyProgressHoldSeen = strings.TrimSpace(contextID), false
	a.spotifyProgressMu.Unlock()
}

func (a *API) cancelSpotifyProgressContextSwitch() {
	a.spotifyProgressMu.Lock()
	defer a.spotifyProgressMu.Unlock()
	a.spotifyProgressHold, a.spotifyProgressHoldSeen = "", false
	a.spotifyProgressPendingContext = ""
	a.spotifyProgressPendingFromMedia = ""
	a.spotifyProgressPendingTarget = ""
}

func (a *API) resolveSpotifyProgressContextLocked(status spotify.Status) {
	if status.ExternallyOriginated() {
		// An external controller owns the transition, so any MuPiBox-pending
		// context switch is no longer authoritative. Keep the last resolved
		// context for now: observeSpotifyProgress replaces it with a
		// verified selection from the box's library.
		a.spotifyProgressPendingContext = ""
		a.spotifyProgressPendingFromMedia = ""
		a.spotifyProgressPendingTarget = ""
		return
	}
	if a.spotifyProgressPendingContext == "" || status.Track == nil {
		return
	}
	mediaID := strings.TrimSpace(status.Track.URI)
	switched := mediaID != "" && ((a.spotifyProgressPendingTarget != "" && mediaID == a.spotifyProgressPendingTarget) ||
		a.spotifyProgressPendingFromMedia == "" ||
		mediaID != a.spotifyProgressPendingFromMedia)
	if !switched {
		return
	}
	a.spotifyProgressContext = a.spotifyProgressPendingContext
	a.spotifyProgressPendingContext = ""
	a.spotifyProgressPendingFromMedia = ""
	a.spotifyProgressPendingTarget = ""
}

func spotifyProgressFromStatus(status spotify.Status, contextID string) store.Progress {
	if status.Track == nil || strings.TrimSpace(status.Track.URI) == "" {
		return store.Progress{}
	}
	t := status.Track
	if strings.TrimSpace(contextID) == "" {
		contextID = t.URI
	}
	contextTitle := ""
	switch {
	case strings.HasPrefix(contextID, "spotify:album:"), strings.HasPrefix(contextID, "spotify:show:"):
		contextTitle = t.AlbumName
	case contextID == t.URI:
		contextTitle = t.Name
	}
	return store.Progress{
		Provider: "spotify", AccountID: status.Username, MediaID: t.URI,
		PositionMS: max(int64(0), t.PositionMS), DurationMS: max(int64(0), t.DurationMS),
		ContextID: contextID, Title: t.Name, Subtitle: strings.Join(t.ArtistNames, ", "),
		Cover: t.AlbumCoverURL, ContextTitle: contextTitle,
	}
}

func progressLooksCompleted(p store.Progress) bool {
	if p.DurationMS <= 0 || p.PositionMS <= 0 {
		return false
	}
	remaining := p.DurationMS - p.PositionMS
	return remaining <= 10000 || p.PositionMS*100 >= p.DurationMS*97
}

func (a *API) observeSpotifyProgress(status spotify.Status, force bool) {
	if a.Store == nil {
		return
	}
	now := time.Now()
	a.spotifyProgressMu.Lock()
	profile := a.activeProgressProfile()
	a.syncSpotifyProgressProfileLocked(profile, status)
	if a.spotifyProgressAwaitStart {
		if !status.Playing() {
			a.spotifyProgressSawIdle = true
			a.spotifyProgressMu.Unlock()
			return
		}
		// A stale event from before the profile switch must not seed the new
		// profile. Require an observed idle state or a different media identity.
		if !a.spotifyProgressSawIdle && (status.Track == nil || status.Track.URI == a.spotifyProgressBlockedURI) {
			a.spotifyProgressMu.Unlock()
			return
		}
		a.spotifyProgressAwaitStart = false
	}
	a.resolveSpotifyProgressContextLocked(status)
	contextID := a.spotifyProgressContext
	external := status.ExternallyOriginated()
	if external {
		contextID = a.spotifyExternalContent(status)
		a.spotifyProgressContext = contextID
		// A phone start is not a MuPiBox category tap. Never carry a
		// fresh-start hold or a stale local context into this session.
		a.spotifyProgressHold, a.spotifyProgressHoldSeen = "", false
	} else if status.Track != nil {
		contextID = a.spotifyProgressContextForMedia(status.Username, status.Track.URI, contextID)
		a.spotifyProgressContext = contextID
	}
	current := spotifyProgressFromStatus(status, contextID)
	if current.MediaID != "" {
		current.AccountID = store.ProfileProgressAccount(profile, "spotify", current.AccountID)
	}
	if (external && contextID == "") || !status.Connected {
		// Do not create a checkpoint or listening-history row for
		// unregistered Spotify media; a previous eligible track may flush.
		current = store.Progress{}
	}
	previous := a.spotifyProgressLast
	trackChanged := previous.MediaID != "" && (current.MediaID != previous.MediaID || current.AccountID != previous.AccountID)
	hold := a.spotifyProgressHold
	if hold != "" && current.MediaID != "" {
		if contextID == hold {
			a.spotifyProgressHoldSeen = true
		} else if a.spotifyProgressHoldSeen {
			// Playback left the held album (other context, external app).
			hold, a.spotifyProgressHold = "", ""
		}
	}
	saves := make([]store.Progress, 0, 2)
	if trackChanged {
		if progressLooksCompleted(previous) {
			previous.Completed = true
			previous.PositionMS = previous.DurationMS
		}
		heldPrevious := hold != "" && previous.ContextID == hold
		// A track skipped within the hold was no real listening: the older
		// checkpoint stays the album's newest. A skip or a natural end both
		// end the hold, exactly like next/previous/EOF in core.
		if !heldPrevious || previous.Completed || previous.PositionMS >= core.FreshStartHoldMS {
			saves = append(saves, previous)
		}
		if heldPrevious {
			hold, a.spotifyProgressHold = "", ""
		}
		a.spotifyProgressLastSave = time.Time{}
	}
	if current.MediaID != "" && (force || trackChanged ||
		status.Playing() && current.PositionMS > previous.PositionMS+750 &&
			now.Sub(a.spotifyProgressLastSave) >= spotifyProgressSaveInterval) {
		switch {
		case hold != "" && contextID == hold && current.PositionMS < core.FreshStartHoldMS:
		default:
			if hold != "" && contextID == hold {
				a.spotifyProgressHold = ""
			}
			saves = append(saves, current)
			a.spotifyProgressLastSave = now
		}
	}
	a.spotifyProgressLast = current
	a.spotifyProgressMu.Unlock()
	for _, progress := range saves {
		if err := a.Store.SaveProgress(progress); err != nil {
			// Resume persistence must never interrupt playback.
			continue
		}
	}
}

func spotifyContextParts(uri string) (kind, id string, ok bool) {
	parts := strings.Split(strings.TrimSpace(uri), ":")
	if len(parts) != 3 || parts[0] != "spotify" || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	switch parts[1] {
	case "artist", "album", "playlist", "show", "track", "episode":
		return parts[1], parts[2], true
	default:
		return "", "", false
	}
}

func (a *API) spotifyProgressContextForMedia(accountID, mediaID, proposed string) string {
	mediaID = strings.TrimSpace(mediaID)
	proposed = strings.TrimSpace(proposed)
	if mediaID == "" {
		return proposed
	}
	validCandidate := func(candidate string) (string, bool) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || candidate == mediaID {
			return "", false
		}
		kind, id, ok := spotifyContextParts(candidate)
		if !ok {
			return "", false
		}
		if kind != "album" {
			return candidate, true
		}
		if a.Store == nil {
			return candidate, true
		}
		contains, known, err := a.Store.SpotifyCachedAlbumContainsTrack(id, mediaID)
		if err != nil || !known {
			return candidate, true
		}
		if contains {
			return candidate, true
		}
		return "", false
	}
	if candidate, ok := validCandidate(proposed); ok {
		return candidate
	}
	if a.Store != nil {
		if existing, found, err := a.Store.LoadProgress("spotify", store.ProfileProgressAccount(a.activeProgressProfile(), "spotify", accountID), mediaID); err == nil && found && existing.ContextID != proposed {
			if candidate, ok := validCandidate(existing.ContextID); ok {
				return candidate
			}
		}
		if albumID, found, err := a.Store.FindCachedSpotifyAlbumForTrack(mediaID); err == nil && found {
			return "spotify:album:" + albumID
		}
	}
	return mediaID
}

// spotifyAlbumResumeCheckpoint matches the same stored progress used by
// "Fortsetzen" to an album selected under "Angefangen". A Spotify Connect
// session can have a valid chapter checkpoint with a track/playlist context
// instead of the album context. Listening-status correctly recognizes such
// chapters by album catalogue membership; album taps must do the same.
//
// A missing active Spotify username is common before Connect establishes a
// session. In that case, resume only if one account owns matching checkpoints;
// never silently pick a different user's point or overwrite it with 0:00.
func (a *API) spotifyAlbumResumeCheckpoint(albumURI, username string) (store.Progress, bool, error) {
	if a.Store == nil {
		return store.Progress{}, false, nil
	}
	profile := a.activeProgressProfile()
	if username != "" {
		// Fast path for ordinary album playback, with the saved context intact.
		if p, ok, err := a.Store.LatestUnfinishedProgressInContext("spotify", store.ProfileProgressAccount(profile, "spotify", username), albumURI); err != nil || ok {
			p.AccountID = store.ProfileProgressUnscopeAccount(profile, p.AccountID)
			return p, ok, err
		}
	}
	// Reuse the stored checkpoints behind the "Fortsetzen" category rather
	// than inferring a position from the ever-heard history or manual flag.
	recent, err := a.Store.ListRecentProgressForProfile(profile, 1000)
	if err != nil {
		return store.Progress{}, false, err
	}
	albumTracks := a.listeningTrackIDs(HomeItem{
		Provider:       "spotify",
		PlaybackTarget: &PlaybackTarget{Provider: "spotify", Type: "spotify-album", URI: albumURI},
	})
	members := make(map[string]bool, len(albumTracks))
	for _, uri := range albumTracks {
		members[uri] = true
	}
	var chosen store.Progress
	found := false
	account := ""
	for _, p := range recent {
		if p.Provider != "spotify" || p.MediaID == "" || p.Completed ||
			p.PositionMS < 5000 || p.DurationMS > 0 && p.PositionMS >= p.DurationMS-3000 {
			continue
		}
		if username != "" && p.AccountID != "" && p.AccountID != username {
			continue
		}
		if p.ContextID != albumURI && !members[p.MediaID] {
			continue
		}
		if username == "" && found && p.AccountID != account {
			return store.Progress{}, false, errors.New("Spotify account is not known; use Fortsetzen or connect the correct account")
		}
		if !found || p.UpdatedAt.After(chosen.UpdatedAt) {
			chosen = p
		}
		found, account = true, p.AccountID
	}
	return chosen, found, nil
}

func (a *API) spotifyCachedAlbumResumeIndex(contextID, mediaID string) (int, error) {
	if a.Store == nil {
		return -1, errors.New("Spotify-Albumcache für Fortsetzen nicht verfügbar")
	}
	albumID := strings.TrimPrefix(contextID, "spotify:album:")
	raw, found, _, err := a.Store.GetSpotifyCache("album-tracks", albumID)
	if err != nil {
		return -1, err
	}
	if !found {
		return -1, errors.New("Spotify-Albumtitel für Fortsetzen noch nicht geladen; Album einmal in der Bibliothek öffnen")
	}
	var tracks []struct {
		URI string `json:"uri"`
		ID  string `json:"id"`
	}
	if err = json.Unmarshal([]byte(raw), &tracks); err != nil {
		return -1, err
	}
	for i, t := range tracks {
		uri := t.URI
		if uri == "" {
			uri = "spotify:track:" + t.ID
		}
		if uri == mediaID {
			return i, nil
		}
	}
	return -1, errors.New("Fortsetzen-Titel fehlt in der gespeicherten Spotify-Albumfolge")
}

// A saved checkpoint can outlive the metadata cache (e.g. after retention
// cleanup or restore). Refresh the album on demand rather than requiring the
// listener to open its detail page manually. Never guess a chapter index.
func (a *API) spotifyAlbumResumeIndex(ctx context.Context, contextID, mediaID string) (int, error) {
	index, cacheErr := a.spotifyCachedAlbumResumeIndex(contextID, mediaID)
	if cacheErr == nil {
		return index, nil
	}
	if a.Store == nil {
		return -1, cacheErr
	}
	kind, id, ok := spotifyContextParts(contextID)
	if !ok || kind != "album" {
		return -1, cacheErr
	}
	tracks, err := a.fetchAlbumTracks(ctx, id)
	if err != nil {
		return -1, fmt.Errorf("Spotify-Albumtitel für Fortsetzen konnten nicht geladen werden: %w", err)
	}
	for i, track := range tracks {
		uri := track.URI
		if uri == "" && track.ID != "" {
			uri = "spotify:track:" + track.ID
		}
		if uri == mediaID {
			a.cacheMeta("album-tracks", id, tracks, albumTracksCacheTTL)
			return i, nil
		}
	}
	return -1, errors.New("Fortsetzen-Titel fehlt in der geladenen Spotify-Albumfolge")
}

// Soloist has no native skip_to_uri-in-album request. Starting a single
// track drops its album queue (so playback ends after that chapter).
// Rebuild the original album context, then advance to the desired track using
// the already-cached album order, never inventing a track index.
func (a *API) playSpotifyResumeInAlbum(ctx context.Context, client spotify.PlaybackClient, contextID, mediaID string) (resumeErr error) {
	stage := "start"
	defer func() {
		if resumeErr != nil && strings.HasPrefix(contextID, "spotify:album:") {
			// Only log the failure stage; never log account, URI or credentials.
			log.Printf("spotify: album resume failed (stage=%s)", stage)
		}
	}()
	if _, soloist := client.(*spotify.SoloistClient); !soloist ||
		!strings.HasPrefix(contextID, "spotify:album:") || contextID == mediaID {
		skip := ""
		if contextID != mediaID {
			skip = mediaID
		}
		return client.Play(ctx, contextID, skip)
	}
	stage = "album-metadata"
	index, err := a.spotifyAlbumResumeIndex(ctx, contextID, mediaID)
	if err != nil {
		return err
	}
	if index > 75 {
		return errors.New("Fortsetzen-Titel zu weit hinten für Soloist-Albumstart (max. 75 Titel)")
	}
	stage = "start"
	if err := client.Play(ctx, contextID, ""); err != nil {
		return err
	}
	stage = "chapter-skip"
	for i := 0; i < index; i++ {
		if err := client.Next(ctx); err != nil {
			return fmt.Errorf("Spotify-Album Kapitelsprung %d/%d: %w", i+1, index, err)
		}
	}
	// Avoid seeking into a stale first-track status while Soloist dispatches
	// the chapter transitions. Fail visibly rather than silently losing queue.
	stage = "chapter-confirmation"
	for attempt := 0; attempt < 8; attempt++ {
		st, err := client.FetchStatus(ctx)
		if err == nil && st.Track != nil && st.Track.URI == mediaID {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return errors.New("Spotify-Album konnte die gewünschte Kapitelposition nicht bestätigen")
}

func (a *API) executeResume(ctx context.Context, target ResumeTarget) (string, any, error) {
	if err := a.checkTargetTiles(PlaybackTarget{Resume: &target}); err != nil {
		return "", nil, err
	}
	switch target.Provider {
	case "local", "nas", "usb":
		if a.Player == nil {
			return "", nil, errors.New("player unavailable")
		}
		if strings.TrimSpace(target.ContextID) == "" {
			return "", nil, errors.New("library resume context is missing")
		}
		if err := a.pauseSpotifyIfPlaying("resume"); err != nil {
			return "", nil, err
		}
		cover := ""
		if lib := a.librarySnapshot(); lib != nil {
			if folder, ok := lib.Folder(target.ContextID); ok {
				// The order may have changed since the target was built.
				for i, track := range folder.Tracks {
					if track.ID == target.MediaID {
						target.ItemIndex = i
						break
					}
				}
				if target.Provider == "local" {
					cover = a.localFolderArtwork(folder)
				}
			}
		}
		if err := a.Player.Execute(core.Command{Action: "resume", FolderID: target.ContextID, ItemIndex: target.ItemIndex, Cover: cover}); err != nil {
			return "", nil, err
		}
		return target.Provider, a.Player.Status(), nil
	case "ard-sounds":
		if strings.TrimSpace(target.MediaID) == "" {
			return "", nil, errors.New("ARD Sounds resume target is incomplete")
		}
		if err := a.playARDSounds(ctx, target.MediaID, target.ContextID); err != nil {
			return "", nil, err
		}
		if err := a.Player.ResumeCurrentAt(target.PositionMS); err != nil {
			return "", nil, err
		}
		return "ard-sounds", a.Player.Status(), nil
	case "audible":
		if strings.TrimSpace(target.MediaID) == "" {
			return "", nil, errors.New("audible resume target is incomplete")
		}
		// playAudible resumes by itself and also knows whether the Audible
		// account holds a newer position than this tile was built from.
		if err := a.playAudible(ctx, target.MediaID); err != nil {
			return "", nil, err
		}
		return "audible", a.Player.Status(), nil
	case "spotify":
		if a.Spotify == nil {
			return "", nil, errors.New("spotify unavailable")
		}
		status := a.Spotify.Status()
		if target.AccountID != "" && status.Username != "" && target.AccountID != status.Username {
			return "", nil, fmt.Errorf("spotify account does not match saved progress")
		}
		if a.Player != nil {
			local := a.Player.Status()
			if local.State == "playing" {
				_ = a.Player.Execute(core.Command{Action: "pause"})
			}
		}
		client := a.Spotify.Client()
		current := a.Spotify.Status()
		a.observeSpotifyProgress(current, true)
		contextID := strings.TrimSpace(target.ContextID)
		if contextID == "" {
			contextID = target.MediaID
		}
		if strings.TrimSpace(target.MediaID) == "" || contextID == "" {
			return "", nil, errors.New("spotify resume target is incomplete")
		}
		if a.Player != nil {
			if err := client.SetVolume(ctx, a.Player.Status().Volume); err != nil {
				return "", nil, err
			}
		}
		a.beginSpotifyProgressContextSwitch(contextID, target.MediaID, current)
		defer a.beginSpotifyStartMute()()
		var playErr error
		if strings.HasPrefix(contextID, "spotify:playlist:") {
			playErr = a.playSpotifyContext(ctx, client, contextID, target.MediaID)
		} else {
			playErr = a.playSpotifyResumeInAlbum(ctx, client, contextID, target.MediaID)
		}
		if playErr != nil {
			a.cancelSpotifyProgressContextSwitch()
			return "", nil, playErr
		}
		if target.PositionMS >= 5000 {
			if err := client.Seek(ctx, target.PositionMS); err != nil {
				time.Sleep(150 * time.Millisecond)
				if err = client.Seek(ctx, target.PositionMS); err != nil {
					return "", nil, err
				}
			}
		}
		fresh, err := client.FetchStatus(ctx)
		if err != nil {
			fresh = a.Spotify.Status()
		}
		if !fresh.Connected {
			a.cancelSpotifyProgressContextSwitch()
			return "", nil, errors.New("spotify device has no active session")
		}
		a.observeSpotifyProgress(fresh, true)
		return "spotify", a.spotifyStatusResponse(fresh), nil
	case "podcast":
		feedURL := strings.TrimSpace(target.ContextID)
		if feedURL == "" || strings.TrimSpace(target.MediaID) == "" {
			return "", nil, errors.New("podcast resume target is incomplete")
		}
		if err := a.playPodcastEpisode(ctx, feedURL, target.MediaID); err != nil {
			return "", nil, err
		}
		if err := a.Player.ResumeCurrentAt(target.PositionMS); err != nil {
			return "", nil, err
		}
		return "podcast", a.Player.Status(), nil
	case "radio":
		return "", nil, errors.New("live radio has no resume position")
	default:
		return "", nil, fmt.Errorf("resume provider %q is not supported", target.Provider)
	}
}

func (a *API) registerResumeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/resume", func(w http.ResponseWriter, r *http.Request) {
		var target ResumeTarget
		if err := decode(w, r, &target); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		// executeResume bypasses ExecutePlaybackTarget, so enforce the parental
		// lock/provider block here for direct HTTP callers.
		if err := a.parentalPlaybackAllowed(parentalProviderForTarget(PlaybackTarget{Resume: &target})); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		// Soloist album restore needs up to 45 seconds; date-sorted
		// Spotify playlists may require several Web API requests.
		timeout := 45 * time.Second
		if target.Provider == "spotify" && strings.HasPrefix(target.ContextID, "spotify:playlist:") {
			timeout = 50 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		provider, status, err := a.executeResume(ctx, target)
		if err != nil {
			code := http.StatusBadRequest
			if strings.Contains(err.Error(), "unavailable") {
				code = http.StatusServiceUnavailable
			} else if strings.Contains(err.Error(), "account does not match") {
				code = http.StatusConflict
			}
			problem(w, code, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"provider": provider, "status": status})
	})
}

func resumeSubtitle(progress store.Progress, fallback string) string {
	label := strings.TrimSpace(fallback)
	if progress.DurationMS <= 0 {
		return label
	}
	percent := int(progress.PositionMS * 100 / progress.DurationMS)
	if progress.PositionMS > 0 && percent < 1 {
		percent = 1
	}
	if percent > 99 {
		percent = 99
	}
	if label == "" {
		return fmt.Sprintf("%d%%", percent)
	}
	return fmt.Sprintf("%s · %d%%", label, percent)
}

func (a *API) localResumeItem(progress store.Progress) (HomeItem, bool) {
	lib := a.librarySnapshot()
	if lib == nil || progress.ContextID == "" {
		return HomeItem{}, false
	}
	folder, ok := lib.Folder(progress.ContextID)
	if !ok || len(folder.Tracks) == 0 {
		return HomeItem{}, false
	}
	index := progress.ItemIndex
	if index < 0 || index >= len(folder.Tracks) || folder.Tracks[index].ID != progress.MediaID {
		index = -1
		for i, track := range folder.Tracks {
			if track.ID == progress.MediaID {
				index = i
				break
			}
		}
	}
	if index < 0 {
		return HomeItem{}, false
	}
	track := folder.Tracks[index]
	provider := progress.Provider
	if provider == "" {
		provider = "local"
	}
	if provider != "local" && provider != "nas" && provider != "usb" {
		return HomeItem{}, false
	}
	if provider == "usb" && !a.usbMediaVisible() {
		return HomeItem{}, false
	}
	target := &ResumeTarget{
		Provider: provider, MediaID: progress.MediaID, ContextID: folder.ID,
		ItemIndex: index, PositionMS: progress.PositionMS,
	}
	cover := folder.Cover
	if provider == "local" {
		cover = a.localFolderArtwork(folder)
	}
	return HomeItem{
		ID: "resume-" + provider + "-" + progress.MediaID, Kind: "resume", Title: folder.Name,
		Subtitle: resumeSubtitle(progress, track.Title), Cover: cover,
		ResumePolicy: "position", Provider: provider, OfflineAvailable: provider == "local",
		Command:      core.Command{Action: "resume", FolderID: folder.ID, ItemIndex: index, Cover: cover},
		ResumeTarget: target, Capabilities: CapabilitiesForKind("local-folder"),
		SpeechSourceType: "library-folder", SpeechSourceRef: folder.ID,
		CreatedAt: progress.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}, true
}
func (a *API) spotifyResumeItem(progress store.Progress) (HomeItem, bool) {
	if a.Spotify == nil || strings.TrimSpace(progress.MediaID) == "" {
		return HomeItem{}, false
	}
	contextID := a.spotifyProgressContextForMedia(progress.AccountID, progress.MediaID, progress.ContextID)
	title := strings.TrimSpace(progress.ContextTitle)
	cover := progress.Cover
	speechType, speechRef := "", ""
	kind, providerID, parsed := spotifyContextParts(contextID)
	if parsed && a.Store != nil {
		if item, found, err := a.Store.FindSpotifyContentItemByProvider(kind, providerID); err == nil && found {
			title = item.DisplayName
			if resolvedCover := a.spotifyItemCover(item); resolvedCover != "" {
				cover = resolvedCover
			}
			speechType, speechRef = "spotify-item", item.ID
		}
	}
	if title == "" {
		title = progress.Title
	}
	if title == "" {
		title = "Spotify"
	}
	subtitleBase := progress.Title
	if subtitleBase == "" || subtitleBase == title {
		subtitleBase = progress.Subtitle
	}
	caps := MediaCapabilities{CanPlay: true, HasArtwork: cover != "", CanTTS: speechType != ""}
	target := &ResumeTarget{
		Provider: "spotify", AccountID: progress.AccountID, MediaID: progress.MediaID,
		ContextID: contextID, ItemIndex: progress.ItemIndex, PositionMS: progress.PositionMS,
	}
	return HomeItem{
		ID:   "resume-spotify-" + strings.ReplaceAll(progress.MediaID, ":", "-"),
		Kind: "resume", Title: title, Subtitle: resumeSubtitle(progress, subtitleBase),
		Cover: cover, ResumePolicy: "position", Provider: "spotify",
		OfflineAvailable: false, ResumeTarget: target, Capabilities: caps,
		SpeechSourceType: speechType, SpeechSourceRef: speechRef,
		CreatedAt: progress.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}, true
}

func (a *API) podcastResumeItem(progress store.Progress) (HomeItem, bool) {
	if strings.TrimSpace(progress.MediaID) == "" || strings.TrimSpace(progress.ContextID) == "" {
		return HomeItem{}, false
	}
	title := strings.TrimSpace(progress.Title)
	if title == "" {
		title = "Podcast"
	}
	contextTitle := strings.TrimSpace(progress.ContextTitle)
	if contextTitle == "" {
		contextTitle = strings.TrimSpace(progress.Subtitle)
	}
	if contextTitle == "" {
		contextTitle = "Podcast"
	}
	target := &ResumeTarget{
		Provider: "podcast", MediaID: progress.MediaID, ContextID: progress.ContextID,
		PositionMS: progress.PositionMS,
	}
	return HomeItem{
		ID: "resume-podcast-" + progress.MediaID, Kind: "resume",
		Title: title, Subtitle: resumeSubtitle(progress, contextTitle),
		Cover: progress.Cover, ResumePolicy: "position", Provider: "podcast",
		OfflineAvailable: false, ResumeTarget: target,
		Capabilities:     MediaCapabilities{CanPlay: true, HasArtwork: strings.TrimSpace(progress.Cover) != "", CanTTS: true},
		SpeechSourceType: "podcast-episode", SpeechSourceRef: progress.MediaID,
		CreatedAt: progress.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}, true
}

func (a *API) ardSoundsResumeItem(progress store.Progress) (HomeItem, bool) {
	if strings.TrimSpace(progress.MediaID) == "" {
		return HomeItem{}, false
	}
	title := strings.TrimSpace(progress.Title)
	if title == "" {
		title = "ARD Sounds"
	}
	contextTitle := strings.TrimSpace(progress.ContextTitle)
	if contextTitle == "" {
		contextTitle = strings.TrimSpace(progress.Subtitle)
	}
	if contextTitle == "" {
		contextTitle = "ARD Sounds"
	}
	target := &ResumeTarget{
		Provider: "ard-sounds", MediaID: progress.MediaID, ContextID: progress.ContextID,
		PositionMS: progress.PositionMS,
	}
	return HomeItem{
		ID: "resume-ard-sounds-" + strings.ReplaceAll(progress.MediaID, ":", "-"), Kind: "resume",
		Title: title, Subtitle: resumeSubtitle(progress, contextTitle), Cover: progress.Cover,
		ResumePolicy: "position", Provider: "ard-sounds", OfflineAvailable: false,
		ResumeTarget: target, Capabilities: CapabilitiesForKind("ard-sounds-episode"),
		SpeechSourceType: "ard-sounds-episode", SpeechSourceRef: progress.MediaID,
		CreatedAt: progress.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}, true
}

func (a *API) buildResumeItems(limit int) []HomeItem {
	if a.Store == nil {
		return []HomeItem{}
	}
	policy := a.activeProgressPolicy()
	recent, err := a.Store.ListRecentProgressWithPolicy(policy.Profile, policy.AudibleShared, min(1000, limit*20))
	if err != nil {
		return []HomeItem{}
	}
	items := make([]HomeItem, 0, limit)
	seen := map[string]bool{}
	// Audible progress is account-wide and can contain adult books played in
	// the Audible app or on other devices. The MuPiBox resume row must only
	// expose books explicitly selected in this box's content/navigation.
	audibleAllowed := a.audibleContentASINs()
	for _, progress := range recent {
		var item HomeItem
		var ok bool
		switch progress.Provider {
		case "local", "nas", "usb":
			item, ok = a.localResumeItem(progress)
		case "spotify":
			item, ok = a.spotifyResumeItem(progress)
		case "audible":
			if _, allowed := audibleAllowed[strings.ToUpper(strings.TrimSpace(progress.MediaID))]; !allowed {
				continue
			}
			item, ok = a.audibleResumeItem(progress)
		case "podcast":
			if positionExpired(a.podcastMarks(), progress, time.Now()) {
				continue
			}
			item, ok = a.podcastResumeItem(progress)
		case "ard-sounds":
			item, ok = a.ardSoundsResumeItem(progress)
		case "radio":
			ok = false
		default:
			ok = false
		}
		if !ok {
			continue
		}
		contextID := progress.ContextID
		if item.ResumeTarget != nil && item.ResumeTarget.ContextID != "" {
			contextID = item.ResumeTarget.ContextID
		}
		if contextID == "" {
			contextID = progress.MediaID
		}
		key := progress.Provider + "|" + progress.AccountID + "|" + contextID
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, item)
		if len(items) >= limit {
			break
		}
	}
	return items
}
