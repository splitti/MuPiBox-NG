package server

// Lifting a media card pauses or stops what that card started, if the
// parents chose so. Anything started otherwise keeps playing.

import (
	"context"
	"log"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/rfid"
)

// rfidCardPlayback names the playback a card started. The player's session
// number changes with every new selection (not with the next title), so it
// tells whether something else took over, however it was started.
type rfidCardPlayback struct {
	uid, targetType, targetID string
	session                   uint64
	spotifyURI                string
	// anyContext: a sorted playlist is started as a list of titles, so
	// Spotify does not report it as the context.
	anyContext bool
	// lifted: the card was taken off and playback paused because of it.
	lifted bool
}

func (a *API) rfidRemoveAction() string {
	settings, _, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		return ""
	}
	return settings.RFID.RemoveAction
}

func (a *API) localPlaybackSession() uint64 {
	if a.Player == nil {
		return 0
	}
	return a.Player.Status().PlaybackSession
}

func (a *API) rememberCardPlayback(uid string, target PlaybackTarget) {
	owned := rfidCardPlayback{uid: uid, targetType: target.Type, targetID: target.ID, session: a.localPlaybackSession()}
	if uri, ok := spotifyURIForTarget(target); ok {
		owned.spotifyURI = uri
		if id, playlist := strings.CutPrefix(uri, "spotify:playlist:"); playlist {
			mode, err := a.spotifyPlaylistPlaybackSort(id)
			owned.anyContext = err == nil && mode != "spotify"
		}
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	state.cardPlayback = owned
	state.mu.Unlock()
}

// spotifyStillFromCard: the cached status may lag behind a fresh start, so
// an unknown context counts as ours.
func (a *API) spotifyStillFromCard(owned rfidCardPlayback) bool {
	if a.Spotify == nil || a.localPlaybackSession() != owned.session {
		return false
	}
	status := a.Spotify.Status()
	return !status.ExternallyOriginated() && (owned.anyContext || status.ContextURI == "" || status.ContextURI == owned.spotifyURI)
}

// cardStillPlaying answers for readers that report removals: the card never
// left, so reading it again (a missed poll, a reconnected reader) is no new
// scan and must not start the album over.
func (a *API) cardStillPlaying(uid string, target PlaybackTarget) bool {
	if a.rfidRemoveAction() == "" {
		return false
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	owned, reader := state.cardPlayback, state.reader
	state.mu.Unlock()
	if owned.lifted || owned.uid != uid || owned.targetType != target.Type || owned.targetID != target.ID {
		return false
	}
	if reader == nil || !reader.Info().ReportsRemoval {
		return false
	}
	if owned.spotifyURI != "" {
		return a.spotifyStillFromCard(owned)
	}
	if a.Player == nil {
		return false
	}
	status := a.Player.Status()
	// Also once it has ended or was stopped on screen: only lifting the card
	// or a failed start makes the next read a new scan.
	return status.PlaybackSession == owned.session && status.State != "error"
}

// handleRFIDRemoval runs under scanMu. It only ever pauses or stops, which
// parental rules always allow. The lifted UID need not be the owner: an
// action card may have been swapped in meanwhile, and now the reader is empty.
func (a *API) handleRFIDRemoval(ev rfid.TagEvent) {
	action := a.rfidRemoveAction()
	state := a.rfidLazyInit()
	state.mu.Lock()
	owned := state.cardPlayback
	state.mu.Unlock()
	// lifted: this card is long gone; what is on the reader now is another.
	if action == "" || owned.uid == "" || owned.lifted {
		return
	}
	// From here on the card is gone, whether or not pausing works.
	forget := func() {
		state.mu.Lock()
		state.clearScanReplay()
		state.cardPlayback = rfidCardPlayback{}
		state.mu.Unlock()
	}
	spotify := owned.spotifyURI != ""
	if spotify && !a.spotifyStillFromCard(owned) || !spotify && (a.Player == nil || a.localPlaybackSession() != owned.session) {
		forget() // something else plays by now
		return
	}
	var err error
	if spotify {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// Spotify has no stop: the card simply starts anew afterwards.
		err = a.Spotify.Client().Pause(ctx)
	} else {
		err = a.Player.Execute(core.Command{Action: action, ExpectedSession: &owned.session})
	}
	if err != nil {
		log.Printf("rfid card removed (%s): %v", action, err)
	} else {
		a.noteUIActivity()
	}
	if action != "pause" {
		forget()
		return
	}
	state.mu.Lock()
	state.clearScanReplay()
	state.cardPlayback.lifted = true
	state.mu.Unlock()
}

// continueLiftedCard handles the card coming back after a removal pause: go
// on where it was instead of starting over. Runs under scanMu.
func (a *API) continueLiftedCard(ctx context.Context, uid string, target PlaybackTarget) bool {
	state := a.rfidLazyInit()
	state.mu.Lock()
	owned := state.cardPlayback
	if owned.uid == uid {
		state.cardPlayback.lifted = false
	}
	state.mu.Unlock()
	if !owned.lifted || owned.uid != uid || owned.targetType != target.Type || owned.targetID != target.ID {
		return false
	}
	spotify := owned.spotifyURI != ""
	var playing bool
	if spotify {
		if !a.spotifyStillFromCard(owned) {
			return false
		}
		status := a.Spotify.Status()
		if status.Stopped {
			return false
		}
		playing = status.Playing()
	} else {
		if a.Player == nil {
			return false
		}
		status := a.Player.Status()
		if status.PlaybackSession != owned.session || (status.State != "playing" && status.State != "paused") {
			return false
		}
		playing = status.State == "playing"
	}
	if playing {
		return true // resumed by hand already: do not start over
	}
	if a.nowPlaying().State == "playing" {
		// Another source took over meanwhile: the card starts anew.
		return false
	}
	err := a.checkTargetTiles(target)
	if err == nil {
		err = a.parentalPlaybackAllowed(parentalProviderForTarget(target))
	}
	if err == nil {
		if spotify {
			defer a.beginSpotifyStartMute()()
			err = a.Spotify.Client().Resume(ctx)
		} else {
			err = a.Player.Execute(core.Command{Action: "play"})
		}
	}
	if err != nil {
		log.Printf("rfid card back on the reader: %v", err)
	}
	return true
}
