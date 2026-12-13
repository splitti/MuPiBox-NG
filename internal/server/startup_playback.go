package server

import (
	"context"
	"errors"
	"log"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

func startupPlaybackSnapshot(status core.Status, source string, resumePositions bool) store.StartupPlayback {
	if source != "local" || (status.State != "playing" && status.State != "paused") || status.Index < 0 || status.Index >= len(status.Queue) {
		return store.StartupPlayback{}
	}
	t := status.Queue[status.Index]
	if t.ID == "" {
		return store.StartupPlayback{}
	}
	value := store.StartupPlayback{Provider: t.Provider, TrackID: t.ID}
	switch t.Provider {
	case "radio":
	case "local", "nas":
		if status.FolderID == "" {
			return store.StartupPlayback{}
		}
		value.FolderID = status.FolderID
		if resumePositions && t.ResumePolicy == "position" && status.Position > 0 && status.Position < 7*24*3600 {
			value.PositionMS = int64(status.Position * 1000)
		}
	default:
		return store.StartupPlayback{}
	}
	return value
}

func (a *API) restoreStartupPlayback(ctx context.Context, value store.StartupPlayback) error {
	if value.TrackID == "" || a.Player == nil {
		return nil
	}
	// Do not replace playback started by a user, RFID, or an external provider.
	if a.Player.Status().PlaybackSession != 0 || a.nowPlaying().State != "stopped" {
		return nil
	}
	switch value.Provider {
	case "radio":
		if a.Store == nil {
			return errors.New("store unavailable")
		}
		if err := a.parentalPlaybackAllowed("radio"); err != nil {
			return err
		}
		station, ok, err := a.Store.GetRadioStationByID(value.TrackID)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("saved station unavailable")
		}
		if err := a.pauseSpotifyIfPlaying("radio"); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return a.Player.Execute(core.Command{Action: "radio", StreamURL: station.StreamURL, Title: station.DisplayName, TrackID: station.ID, Cover: a.radioStationCover(station), OnlyIfUnstarted: true})
	case "local", "nas":
		if err := a.parentalPlaybackAllowed("local-library"); err != nil {
			return err
		}
		lib := a.librarySnapshot()
		if lib == nil {
			return errors.New("library unavailable")
		}
		folder, ok := lib.Folder(value.FolderID)
		if !ok {
			return errors.New("saved folder unavailable")
		}
		for index, track := range folder.Tracks {
			if track.ID != value.TrackID || track.Provider != value.Provider {
				continue
			}
			if err := a.pauseSpotifyIfPlaying("resume"); err != nil {
				return err
			}
			if a.Player.Status().PlaybackSession != 0 || ctx.Err() != nil {
				return nil
			}
			return a.Player.Execute(core.Command{Action: "resume", FolderID: folder.ID, ItemIndex: index, Restart: value.PositionMS <= 0, StartMS: value.PositionMS, OnlyIfUnstarted: true})
		}
		return errors.New("saved track unavailable")
	}
	return nil
}

// RunStartupPlayback restores at most once and writes only when identity or
// a 15-second position checkpoint changes. The caller waits for shutdown.
func (a *API) RunStartupPlayback(ctx context.Context) {
	if a.Store == nil || a.Player == nil {
		return
	}
	previous, err := a.Store.LoadStartupPlayback()
	if err != nil {
		log.Printf("startup playback: load failed")
		return
	}
	settings, _, err := a.Store.LoadBoxSettings()
	if err == nil && settings.Player.StartupResume == "on" && previous.TrackID != "" {
		select {
		case <-a.UIReadySignal():
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return
		}
		// Headless boxes need a bounded delay too, not a dependency on QML.
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return
		}
		settings, _, err = a.Store.LoadBoxSettings()
		if err == nil && settings.Player.StartupResume == "on" {
			if settings.Player.ResumePositions != "on" {
				previous.PositionMS = 0
			}
			if err := a.restoreStartupPlayback(ctx, previous); err != nil {
				log.Printf("startup playback: saved media unavailable")
			}
		}
	}
	capture := func(force bool) {
		settings, _, err := a.Store.LoadBoxSettings()
		if err != nil {
			return
		}
		value := store.StartupPlayback{}
		if settings.Player.StartupResume == "on" {
			now := a.nowPlaying()
			value = startupPlaybackSnapshot(a.Player.Status(), now.Source, settings.Player.ResumePositions == "on")
		}
		if value == previous {
			return
		}
		if !force && value.Provider == previous.Provider && value.FolderID == previous.FolderID && value.TrackID == previous.TrackID && value.PositionMS >= previous.PositionMS && value.PositionMS-previous.PositionMS < 15000 {
			return
		}
		if a.Store.SaveStartupPlayback(value) == nil {
			previous = value
		}
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	capture(false)
	for {
		select {
		case <-ctx.Done():
			capture(true)
			return
		case <-ticker.C:
			capture(false)
		}
	}
}
