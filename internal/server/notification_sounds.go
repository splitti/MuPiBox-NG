package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultNotificationSoundID = "notification_bubble_pop"

type notificationSoundTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	File        string `json:"-"`
	Author      string `json:"author,omitempty"`
	License     string `json:"license,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
}

// Only the sound recordings have this CC0 dedication. The MuPiBox software,
// UI, source code, generator and branding retain their own license.
var notificationTemplates = []notificationSoundTemplate{
	{ID: "notification_bubble_pop", Name: "Original Bubble Pop", Description: "Bisheriger Plopp – unverändert", File: "notification_bubble_pop.mp3", Author: "arttim", License: "CC0 1.0", SourceURL: "https://freesound.org/people/arttim/sounds/733264/"},
	{ID: "notification_soft_chime", Name: "MuPi Soft Chime", Description: "Zwei warme, aufsteigende Töne · 0,6 s", File: "notification_soft_chime.wav", Author: "MuPiBox NG / Olaf Splitt", License: "CC0 1.0"},
	{ID: "notification_bubble_pop_2", Name: "Bubble Pop 2.0", Description: "Zwei weiche Wasserplopps · 0,4 s", File: "notification_bubble_pop_2.wav", Author: "MuPiBox NG / Olaf Splitt", License: "CC0 1.0"},
	{ID: "notification_retro", Name: "Retro 8-Bit", Description: "Kurze dreistufige Spielkonsolen-Melodie · 0,4 s", File: "notification_retro.wav", Author: "MuPiBox NG / Olaf Splitt", License: "CC0 1.0"},
	{ID: "notification_crystal", Name: "Crystal Chime", Description: "Heller, weicher Glockenklang · 0,7 s", File: "notification_crystal.wav", Author: "MuPiBox NG / Olaf Splitt", License: "CC0 1.0"},
	{ID: "notification_wood", Name: "Gentle Wood", Description: "Zwei dezente, warme Holzklänge · 0,4 s", File: "notification_wood.wav", Author: "MuPiBox NG / Olaf Splitt", License: "CC0 1.0"},
}

func notificationSoundPath(id string) (string, error) {
	for _, item := range notificationTemplates {
		if item.ID != id {
			continue
		}
		locations := []string{
			filepath.Join("/opt/mupibox-release/current/system-sounds", item.File),
			filepath.Join("assets/system-sounds", item.File),
			filepath.Join("..", "..", "assets", "system-sounds", item.File),
		}
		for _, path := range locations {
			info, err := os.Stat(path)
			if err == nil && info.Mode().IsRegular() {
				return path, nil
			}
		}
		return "", errors.New("notification preset is not installed")
	}
	// Only files verified to belong to the notification category may be
	// selected. resolveSystemSound prevents path traversal and arbitrary reads.
	asset, err := resolveSystemSoundForEvent(id, "notification")
	if err != nil {
		return "", err
	}
	return asset.File, nil
}

func (a *API) notificationSoundID() string {
	settings, err := a.currentSettings()
	if err == nil && strings.TrimSpace(settings.Audio.NotificationSoundID) != "" {
		return strings.TrimSpace(settings.Audio.NotificationSoundID)
	}
	return defaultNotificationSoundID
}

func notificationSoundCatalog() []notificationSoundTemplate {
	items := append([]notificationSoundTemplate(nil), notificationTemplates...)
	for _, asset := range systemSoundCatalog() {
		if !asset.Custom {
			continue
		}
		for _, event := range asset.Events {
			if event == "notification" {
				items = append(items, notificationSoundTemplate{
					ID: asset.ID, Name: asset.Name,
					Description: "Eigener hochgeladener Benachrichtigungston",
				})
				break
			}
		}
	}
	return items
}

func (a *API) registerNotificationSoundRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/notification-sounds", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, map[string]any{
			"sounds":   notificationSoundCatalog(),
			"selected": a.notificationSoundID(),
		})
	})
	mux.HandleFunc("POST /api/admin/notification-sounds/preview", func(w http.ResponseWriter, r *http.Request) {
		if a.shutdownSoundPlayed.Load() {
			problem(w, http.StatusConflict, errors.New("power transition in progress"))
			return
		}
		var input struct {
			ID string `json:"id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		path, err := notificationSoundPath(strings.TrimSpace(input.ID))
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if a.NewAudioBackend == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("audio backend unavailable"))
			return
		}
		interruption := a.interruptPlaybackForTTS()
		go func() {
			defer interruption.resumeAfter(200 * time.Millisecond)
			time.Sleep(130 * time.Millisecond)
			_ = a.playNotificationSegment(path, a.notificationChimeVolume())
		}()
		jsonResponse(w, http.StatusAccepted, map[string]any{"playing": true, "id": input.ID})
	})
}
