package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/providers/spotify"
)

// PlaybackTarget is the provider-neutral "what to play" contract shared by
// touch/QML, REST, RFID and GPIO. Provider-specific resolution remains in the
// backend so clients never need a switch statement merely to start media.
//
// Type is the stable media kind (local-folder, radio-station, spotify-track,
// podcast-episode, audible-book, ...). Provider is explicit for generic remote
// providers such as Music Assistant/Jellyfin. URI/ContextURI preserve provider
// context (notably Spotify Show -> Episode), while Resume and Resolve cover the
// two stateful actions that cannot be represented by a plain provider ID.
type PlaybackTarget struct {
	Provider   string                     `json:"provider,omitempty"`
	Type       string                     `json:"type"`
	ID         string                     `json:"id,omitempty"`
	URI        string                     `json:"uri,omitempty"`
	ContextURI string                     `json:"context_uri,omitempty"`
	Source     string                     `json:"source,omitempty"`
	Name       string                     `json:"name,omitempty"`
	Cover      string                     `json:"cover,omitempty"`
	Resume     *ResumeTarget              `json:"resume,omitempty"`
	Resolve    *SpotifyAlbumResolveTarget `json:"resolve,omitempty"`
	// Restart bypasses stored positions for this launch, e.g. a second scan.
	Restart bool `json:"restart,omitempty"`
	// ItemIndex applies to a verified local folder in single-track mode.
	FolderQueue bool   `json:"folder_queue,omitempty"` // select an album track while retaining the complete queue
	ItemIndex   int    `json:"item_index,omitempty"`
	TrackID     string `json:"track_id,omitempty"` // stable local track identity
	// explicitRestart remembers a caller's Restart before Spotify forces it
	// for every category tap: only an explicit restart (RFID second scan)
	// may replace an older checkpoint at once.
	explicitRestart bool
	// Set by direct content UI requests, not by random or hardware launches.
	resumeFolder bool
}

func spotifyURIForTarget(t PlaybackTarget) (string, bool) {
	if strings.HasPrefix(strings.TrimSpace(t.URI), "spotify:") {
		return strings.TrimSpace(t.URI), true
	}
	switch t.Type {
	case "spotify-artist":
		return "spotify:artist:" + t.ID, true
	case "spotify-album":
		return "spotify:album:" + t.ID, true
	case "spotify-playlist":
		return "spotify:playlist:" + t.ID, true
	case "spotify-show":
		return "spotify:show:" + t.ID, true
	case "spotify-track":
		return "spotify:track:" + t.ID, true
	case "spotify-episode":
		return "spotify:episode:" + t.ID, true
	}
	return "", false
}

func (a *API) executeSpotifyPlaybackTarget(ctx context.Context, target PlaybackTarget) error {
	if !a.spotifyUseAllowed() {
		return spotify.ErrUseDisabled
	}
	if err := a.checkTargetTiles(target); err != nil {
		return err
	}
	if a.Spotify == nil {
		return errors.New("spotify unavailable")
	}
	uri, ok := spotifyURIForTarget(target)
	if !ok || uri == "" {
		return errors.New("spotify playback target is incomplete")
	}
	contextURI := strings.TrimSpace(target.ContextURI)
	if contextURI == "" {
		contextURI = uri
	}
	skipTo := ""
	if contextURI != uri {
		skipTo = uri
	}
	client := a.Spotify.Client()
	a.holdSpotifyGateForStart()
	if a.Player != nil {
		playerStatus := a.Player.Status()
		if playerStatus.State == "playing" {
			_ = a.Player.Execute(core.Command{Action: "pause"})
		}
		if err := client.SetVolume(ctx, playerStatus.Volume); err != nil {
			return err
		}
	}
	current := a.Spotify.Status()
	a.observeSpotifyProgress(current, true)
	a.beginSpotifyProgressContextSwitch(contextURI, skipTo, current)
	if !target.explicitRestart {
		// Category taps start at 0:00 and must not bury an older
		// checkpoint of this album.
		a.armSpotifyProgressHold(contextURI, current.Username)
	}
	defer a.beginSpotifyStartMute()()
	if err := a.playSpotifyContext(ctx, client, contextURI, skipTo); err != nil {
		a.cancelSpotifyProgressContextSwitch()
		a.RequestInternetCheck()
		return err
	}
	dateSortedPlaylist := false
	if strings.HasPrefix(contextURI, "spotify:playlist:") {
		mode, modeErr := a.spotifyPlaylistPlaybackSort(strings.TrimPrefix(contextURI, "spotify:playlist:"))
		dateSortedPlaylist = modeErr == nil && mode != "spotify"
	}
	fresh, statusErr := client.FetchStatus(ctx)
	if statusErr == nil {
		// Date-sorted playlists start via Web API URIs. A briefly stale
		// local status must not trigger native playlist recovery or seeking.
		if !fresh.Connected && !dateSortedPlaylist {
			// First play after a reboot: go-librespot is advertised but no
			// controller has selected it yet. RFID, resume, collections and
			// /api/content/play must recover exactly like the Spotify tab does.
			var recoverErr error
			fresh, recoverErr = a.recoverSpotifyPlay(ctx, client, contextURI, skipTo)
			if recoverErr != nil {
				a.cancelSpotifyProgressContextSwitch()
				return recoverErr
			}
		}
		a.observeSpotifyProgress(fresh, true)
	}
	if target.Restart && !dateSortedPlaylist {
		// For some Connect backends Play(context) may retain a seek position;
		// the explicit rewind must be sent after Play/device activation.
		if err := client.Seek(ctx, 0); err != nil {
			time.Sleep(150 * time.Millisecond)
			if retryErr := client.Seek(ctx, 0); retryErr != nil {
				return fmt.Errorf("restart spotify from beginning: %w", retryErr)
			}
		}
	}
	return nil
}

// recoverSpotifyPlay activates the Connect device, re-applies the box volume
// and repeats the play request once. It returns the connected status.
func (a *API) recoverSpotifyPlay(ctx context.Context, client spotify.PlaybackClient, contextURI, skipTo string) (spotify.Status, error) {
	if err := a.activateSpotifyPlaybackSession(ctx, client); err != nil {
		return spotify.Status{}, fmt.Errorf("spotify device has no active session and automatic activation failed: %w", err)
	}
	if a.Player != nil {
		if err := client.SetVolume(ctx, a.Player.Status().Volume); err != nil {
			return spotify.Status{}, err
		}
	}
	if err := a.playSpotifyContext(ctx, client, contextURI, skipTo); err != nil {
		return spotify.Status{}, err
	}
	status, err := client.FetchStatus(ctx)
	if err != nil {
		return spotify.Status{}, err
	}
	if !status.Connected {
		return spotify.Status{}, errors.New("spotify device did not become active after automatic recovery")
	}
	return status, nil
}

// ExecutePlaybackTarget is the single playback entry point for all input
// modules. It deliberately reuses the existing provider helpers so Phase 17
// changes only the dispatch contract, not audio, resume or arbitration rules.
func (a *API) ExecutePlaybackTarget(ctx context.Context, target PlaybackTarget) error {
	return a.executePlaybackTarget(ctx, target, nil)
}

// The optional UI result is request-local; non-UI callers retain their existing behavior.
func (a *API) executePlaybackTarget(ctx context.Context, target PlaybackTarget, openNowPlaying *bool) error {
	if err := a.checkTargetTiles(target); err != nil {
		return err
	}
	if target.Resume != nil || target.Type == "resume" {
		if target.Resume == nil {
			return errors.New("resume playback target is incomplete")
		}
		if err := a.parentalPlaybackAllowed(parentalProviderForTarget(target)); err != nil {
			return err
		}
		_, _, err := a.executeResume(ctx, *target.Resume)
		return err
	}
	if target.Resolve != nil || target.Type == "spotify-album-resolve" {
		if err := a.parentalPlaybackAllowed("spotify"); err != nil {
			return err
		}
		if target.Resolve == nil || strings.TrimSpace(target.Resolve.ArtistID) == "" || strings.TrimSpace(target.Resolve.Key) == "" {
			return errors.New("spotify album resolve target is incomplete")
		}
		resolved, err := a.resolveAlbumTarget(ctx, target.Resolve.ArtistID, target.Resolve.Key)
		if err != nil {
			return err
		}
		if resolved.SkipToURI != "" {
			return a.executeSpotifyPlaybackTarget(ctx, PlaybackTarget{Provider: "spotify", Type: "spotify-track", URI: resolved.SkipToURI, ContextURI: resolved.URI})
		}
		return a.executeSpotifyPlaybackTarget(ctx, PlaybackTarget{Provider: "spotify", Type: "spotify-album", URI: resolved.URI, ContextURI: resolved.URI})
	}
	if err := a.parentalPlaybackAllowed(parentalProviderForTarget(target)); err != nil {
		return err
	}
	if strings.HasPrefix(target.Type, "spotify-") || target.Provider == "spotify" {
		// Reopening a started Spotify audiobook album should resume the
		// actual stored track and position, just like ARD Sounds and Audible.
		// Keep explicit Restart (RFID double-scan / "from beginning") intact.
		// Do not guess from the manual "started" filter: it can exist without
		// a positional checkpoint. Never resume a different Spotify account.
		if target.Type == "spotify-album" && !target.Restart && a.Store != nil && a.Spotify != nil {
			albumURI, ok := spotifyURIForTarget(target)
			if ok && albumURI != "" {
				status := a.Spotify.Status()
				if status.Username == "" {
					if fresh, err := a.Spotify.Client().FetchStatus(ctx); err == nil {
						status = fresh
					}
				}
				checkpoint, found, err := a.spotifyAlbumResumeCheckpoint(albumURI, status.Username)
				if err != nil {
					return fmt.Errorf("lookup Spotify album checkpoint: %w", err)
				}
				if found {
					_, _, err := a.executeResume(ctx, ResumeTarget{
						Provider: "spotify", AccountID: checkpoint.AccountID,
						MediaID: checkpoint.MediaID, ContextID: albumURI,
						PositionMS: checkpoint.PositionMS,
					})
					return err
				}
			}
		}
		// New albums and explicit restarts begin at zero. Other Spotify
		// media types keep their existing start policy.
		target.explicitRestart = target.Restart
		target.Restart = true
		return a.executeSpotifyPlaybackTarget(ctx, target)
	}
	switch target.Type {
	case "ard-sounds-episode":
		return a.playARDSoundsWithRestart(ctx, target.ID, target.ContextURI, target.Restart)
	case "ard-sounds-show":
		show, err := a.ardSoundsClient().FetchShow(ctx, target.ID)
		if err != nil {
			return err
		}
		if len(show.Episodes) == 0 {
			return errors.New("ARD Sounds show has no playable episodes")
		}
		return a.playARDSoundsWithRestart(ctx, show.Episodes[0].ID, show.ID, target.Restart)
	case "podcast-episode":
		if strings.TrimSpace(target.ContextURI) == "" {
			return errors.New("podcast episode target is missing feed context")
		}
		return a.playPodcastEpisodeWithRestart(ctx, target.ContextURI, target.ID, target.Restart)
	case "podcast-feed":
		if a.Player == nil {
			return errors.New("player unavailable")
		}
		feed, err := a.podcastClient().FetchFresh(ctx, target.ID)
		if err != nil {
			cached := a.podcastOfflineEntries(target.ID)
			if len(cached) == 0 {
				return err
			}
			return a.playPodcastEpisodeWithRestart(ctx, target.ID, a.pickCachedEpisode(cached), target.Restart)
		}
		episode, err := a.pickPodcastEpisode(a.chosenEpisodes(feed))
		if err != nil {
			return err
		}
		if err := a.pauseSpotifyIfPlaying("podcast"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Action: "podcast", StreamURL: episode.AudioURL, Title: episode.Title, TrackID: episode.ID, Cover: episode.ArtworkURL, ContextID: feed.URL, ContextTitle: feed.Title, Restart: target.Restart})
	case "audible-book":
		return a.playAudibleWithRestart(ctx, target.ID, target.Restart)
	case "radio-station":
		if a.Store == nil {
			return errors.New("store unavailable")
		}
		if a.Player == nil {
			return errors.New("player unavailable")
		}
		station, ok, err := a.Store.GetRadioStationByID(target.ID)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("radio station %q not found", target.ID)
		}
		if err := a.pauseSpotifyIfPlaying("radio"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Action: "radio", StreamURL: station.StreamURL, Title: station.DisplayName, TrackID: station.ID, Cover: a.radioStationCover(station)})
	case audiobookshelfTargetType:
		return a.absPlay(ctx, target.ID, target.Restart)
	case radioCatalogType:
		return a.playRadioCatalogStation(ctx, target)
	case "local-track":
		if a.Player == nil {
			return errors.New("player unavailable")
		}
		if strings.TrimSpace(target.ID) == "" {
			return errors.New("local track folder is incomplete")
		}
		if target.FolderQueue {
			return a.playFolderTrack(target)
		}
		index := target.ItemIndex
		if lib := a.librarySnapshot(); target.TrackID == "" && lib != nil {
			// Saved by an early version without the track's identity.
			if folder, found := lib.Folder(target.ID); found {
				target.TrackID, _ = library.LegacyTrackID(folder, index)
			}
		}
		if target.TrackID != "" {
			lib := a.librarySnapshot()
			if lib == nil {
				return errors.New("local media library not available")
			}
			folder, found := lib.Folder(target.ID)
			if !found {
				return errors.New("favorite album no longer exists")
			}
			index = -1
			for i, track := range folder.Tracks {
				if track.ID == target.TrackID {
					index = i
					break
				}
			}
			if index < 0 {
				return errors.New("favorite track no longer exists in the album")
			}
		}
		if err := a.pauseSpotifyIfPlaying("single local track"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Action: "single", FolderID: target.ID, ItemIndex: index, Cover: target.Cover, Restart: true})
	case "local-folder", "local-playlist":
		if a.Player == nil {
			return errors.New("player unavailable")
		}
		if err := a.pauseSpotifyIfPlaying("folder"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Action: "folder", FolderID: target.ID, Cover: target.Cover, Restart: target.Restart, ResumeFolder: target.resumeFolder && target.Type == "local-folder"})
	}
	if target.Provider == "tidal" {
		return a.executeTIDALPlaybackTarget(ctx, target)
	}
	if target.Provider == "music-assistant" {
		if strings.TrimSpace(target.URI) == "" {
			return errors.New("Music Assistant playback target is missing provider URI")
		}
		if a.tidalOverMusicAssistantBlocked(target.URI, target.ContextURI) {
			return errors.New("parental control: provider tidal is blocked")
		}
		if target.Type == "track" && strings.TrimSpace(target.ContextURI) != "" {
			return a.musicAssistantPlayWithUIResult(ctx, target.ContextURI, target.URI, openNowPlaying)
		}
		return a.musicAssistantPlayWithUIResult(ctx, target.URI, "", openNowPlaying)
	}
	if target.Provider == "jellyfin" {
		if a.Player == nil {
			return errors.New("player unavailable")
		}
		if target.Type == "album" || target.Type == "playlist" {
			return a.playJellyfinCollection(ctx, target)
		}
		return a.playJellyfinTrack(ctx, target.ID, target.Name, target.Cover, target.Restart)
	}
	return fmt.Errorf("unknown playback target type %q", target.Type)
}

// TransportCommand is the shared play/pause/next/previous/volume
// vocabulary used identically by QML, REST, RFID and GPIO buttons (Phase 6
// "gemeinsame Command-Schicht": no separate control path per input
// module).
type TransportCommand string

const (
	CommandPlayPause  TransportCommand = "play_pause"
	CommandNext       TransportCommand = "next"
	CommandPrevious   TransportCommand = "previous"
	CommandVolumeUp   TransportCommand = "volume_up"
	CommandVolumeDown TransportCommand = "volume_down"
	CommandStop       TransportCommand = "stop"
	CommandRestart    TransportCommand = "restart" // album or playlist from the first title
	CommandForward    TransportCommand = "forward"
	CommandRewind     TransportCommand = "rewind"
	CommandShuffle    TransportCommand = "shuffle"
	CommandRepeat     TransportCommand = "repeat" // off, all, one, off
)

var transportCommands = []TransportCommand{
	CommandPlayPause, CommandNext, CommandPrevious, CommandVolumeUp, CommandVolumeDown,
	CommandStop, CommandShuffle, CommandRepeat, CommandRestart, CommandForward, CommandRewind,
}

// Five percent is the safe default for old settings. The selected step
// always refers to the permitted maximum, not the physical 100% range.
const transportVolumeStepPercent = 5

func (a *API) transportVolumeStep() int {
	percent := transportVolumeStepPercent
	if a.Store != nil {
		if settings, _, err := a.Store.LoadBoxSettings(); err == nil {
			if configured := settings.Audio.VolumeStepPercent; configured == 1 || configured == 2 || configured == 5 || configured == 10 {
				percent = configured
			}
		}
	}
	return a.volumeStep(percent)
}

// volumeStep turns a percentage of the permitted volume into player steps.
func (a *API) volumeStep(percent int) int {
	maxVolume := 100
	if a.Player != nil {
		maxVolume = a.Player.Status().MaxVolume
	}
	if maxVolume < 1 {
		maxVolume = 1
	}
	return max(1, (maxVolume*percent+50)/100)
}

// spotifyActive mirrors ui/qtquick/Main.qml's spotifyActive computed
// property exactly (connected && (playing || paused)) so the backend and
// the touch UI never disagree about which backend is "active" right now.
func (a *API) spotifyActive() bool {
	if a.Spotify == nil || !a.spotifyUseAllowed() {
		return false
	}
	s := a.Spotify.Status()
	return s.Connected && (s.Playing() || s.Paused)
}

func clampVolumePercent(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func (a *API) clampBoxVolume(v int) int {
	v = clampVolumePercent(v)
	if a.Player != nil {
		if max := a.Player.Status().MaxVolume; v > max {
			return max
		}
	}
	return v
}

// ExecuteTransport dispatches one of the shared transport commands to
// whichever backend is currently active. There is always at most one
// active backend by construction (see the arbitration rules above), so no
// separate "which input sent this" branching is needed here at all.
func (a *API) ExecuteTransport(ctx context.Context, cmd TransportCommand) error {
	return a.executeTransport(ctx, cmd, 0)
}

// executeTransport takes a volume step in percent, 0 for the step of the box.
func (a *API) executeTransport(ctx context.Context, cmd TransportCommand, stepPercent int) error {
	if cmd != CommandVolumeUp && cmd != CommandVolumeDown {
		if _, err := a.awaitMusicAssistantStart(ctx); err != nil {
			return err
		}
	}
	// Use the same active-source decision as the web player, so an old
	// paused Spotify/mpv session cannot steal controls from Sendspin.
	now := a.nowPlaying()
	sendspinTarget := now.Source == "music-assistant"
	phoneTarget := now.Source == phoneProvider
	spotifyTarget := a.spotifyActive() && !sendspinTarget && !phoneTarget && now.Source != "local"
	settings := a.parentalSettings()
	if settings.Enabled {
		provider := a.currentLocalProvider()
		playing := a.Player != nil && a.Player.Status().State == "playing"
		if spotifyTarget {
			provider = "spotify"
			playing = a.Spotify.Status().Playing()
		} else if sendspinTarget {
			provider = "music-assistant"
			playing = now.State == "playing"
		} else if phoneTarget {
			provider = phoneProvider
			playing = now.State == "playing"
		}
		if parentalProviderBlocked(settings, provider) {
			switch cmd {
			case CommandVolumeUp, CommandVolumeDown, CommandStop:
				// Volume may always be reduced or adjusted; it never starts playback.
			case CommandPlayPause:
				if !playing {
					return fmt.Errorf("parental control: provider %s is blocked", provider)
				}
			default:
				return fmt.Errorf("parental control: provider %s is blocked", provider)
			}
		}
		if a.parentalStatusAt(time.Now()).Locked {
			switch cmd {
			case CommandVolumeUp, CommandVolumeDown, CommandStop:
				// Volume remains adjustable even while playback is locked.
			case CommandPlayPause:
				if !playing {
					return errParentalPlaybackLocked
				}
			default:
				return errParentalPlaybackLocked
			}
		}
	}
	if (cmd == CommandPlayPause && !a.parentalPlaybackActive()) || cmd == CommandNext || cmd == CommandPrevious || cmd == CommandRepeat || cmd == CommandShuffle || cmd == CommandRestart {
		if err := a.checkCurrentTiles(); err != nil {
			return err
		}
	}
	step := a.transportVolumeStep()
	if stepPercent > 0 {
		step = a.volumeStep(stepPercent)
	}
	// All transports, including hardware buttons, follow the same local
	// Sendspin state. Relative volume changes also update the box volume.
	if (cmd == CommandVolumeUp || cmd == CommandVolumeDown) && a.volumeFollowsMusicAssistant() {
		if cmd == CommandVolumeDown {
			step = -step
		}
		_, err := a.setSendspinBoxVolume(ctx, step, true)
		return err
	}
	if sendspinTarget {
		_ = a.PlayConfiguredSystemSound("button")
		return a.controlSendspinPlayback(ctx, cmd)
	}
	// Hardware buttons and other transport inputs share the same optional
	// feedback sound as the touch/API controls. The sound uses a separate
	// PipeWire stream and never changes the active player state.
	_ = a.PlayConfiguredSystemSound("button")
	if phoneTarget && cmd != CommandVolumeUp && cmd != CommandVolumeDown {
		return a.controlPhone(ctx, cmd)
	}
	if spotifyTarget {
		client := a.Spotify.Client()
		status := a.Spotify.Status()
		switch cmd {
		case CommandPlayPause:
			if status.Paused {
				defer a.beginSpotifyStartMute()()
				return client.Resume(ctx)
			}
			return client.Pause(ctx)
		case CommandNext:
			return client.Next(ctx)
		case CommandPrevious:
			return client.Previous(ctx)
		case CommandVolumeUp, CommandVolumeDown:
			// Use the last accepted box volume, not Soloist's possibly
			// transient 100% echo during device activation.
			target := a.currentBoxVolume()
			if cmd == CommandVolumeUp {
				target += step
			} else {
				target -= step
			}
			target = a.clampBoxVolume(target)
			a.spotifyVolumeHandoff.noteLocalVolume(target)
			return client.SetVolume(ctx, target)
		case CommandStop:
			return client.Pause(ctx) // Spotify has no stop
		case CommandRestart:
			return a.restartPlayback(ctx, true, status)
		case CommandForward:
			return a.seekBy(ctx, inputSeekSeconds)
		case CommandRewind:
			return a.seekBy(ctx, -inputSeekSeconds)
		case CommandShuffle:
			return setSpotifyShuffle(ctx, client, status, !status.ShuffleContext)
		case CommandRepeat:
			return setSpotifyRepeat(ctx, client, status, nextRepeat(status.RepeatMode()))
		}
		return fmt.Errorf("unknown transport command %q", cmd)
	}
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	switch cmd {
	case CommandPlayPause:
		return a.Player.Execute(core.Command{Action: "toggle"})
	case CommandNext:
		return a.Player.Execute(core.Command{Action: "next"})
	case CommandPrevious:
		return a.Player.Execute(core.Command{Action: "previous"})
	case CommandVolumeUp:
		return a.Player.Execute(core.Command{Action: "volume_delta", Value: float64(step)})
	case CommandVolumeDown:
		return a.Player.Execute(core.Command{Action: "volume_delta", Value: -float64(step)})
	case CommandStop:
		return a.Player.Execute(core.Command{Action: "stop"})
	case CommandRestart:
		return a.restartPlayback(ctx, false, spotify.Status{})
	case CommandForward:
		return a.seekBy(ctx, inputSeekSeconds)
	case CommandRewind:
		return a.seekBy(ctx, -inputSeekSeconds)
	case CommandShuffle:
		value := 1.0
		if a.Player.Status().Shuffle {
			value = 0
		}
		return a.Player.Execute(core.Command{Action: "shuffle", Value: value})
	case CommandRepeat:
		return a.Player.Execute(core.Command{Action: "repeat", Mode: nextRepeat(a.Player.Status().Repeat)})
	}
	return fmt.Errorf("unknown transport command %q", cmd)
}
