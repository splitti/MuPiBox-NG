package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"mupibox/internal/store"
)

const musicAssistantLocalPlayerID = "@mupibox"

func effectiveSendspinPlayerName(settings store.BoxSettings) string {
	if name := strings.TrimSpace(settings.Services.Sendspin.PlayerName); name != "" {
		return name
	}
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "mupibox"
	}
	return "MuPiBox · " + strings.TrimSpace(hostname)
}

func (a *API) sendspinStatus(ctx context.Context) map[string]any {
	status := map[string]any{
		"enabled":    false,
		"installed":  false,
		"active":     false,
		"registered": false,
	}
	if a.Store == nil {
		status["error"] = "persistent store unavailable"
		return status
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		if err != nil {
			status["error"] = err.Error()
		} else {
			status["error"] = "settings not initialized"
		}
		return status
	}
	cfg := settings.Services.Sendspin
	status["engine"] = cfg.Engine
	status["cpp_available"] = cppLabAvailable()
	status["enabled"] = cfg.Enabled
	status["player_name"] = effectiveSendspinPlayerName(settings)
	status["preferred_codec"] = cfg.PreferredCodec
	status["buffer_ms"] = cfg.BufferMS
	status["static_delay_ms"] = cfg.StaticDelayMS
	if _, statErr := os.Stat("/opt/mupibox-release/current/bin/sendspin-player"); statErr == nil {
		status["installed"] = true
	}
	if raw, readErr := os.ReadFile("/opt/mupibox-release/current/bin/sendspin-version"); readErr == nil {
		status["version"] = strings.TrimSpace(string(raw))
	}
	status["active"] = strings.TrimSpace(commandText(ctx, "systemctl", "is-active", "mupibox-sendspin.service")) == "active"
	if cfg.Engine == "cpp" {
		status["installed"] = cppLabAvailable()
		status["version"] = "C++ " + cppVersion
		status["cpp_output_mode"] = cppLabMode()
		if local, err := readCppLabStatus(ctx); err == nil {
			status["cpp_connected"] = local.Connected
			status["cpp_paired"] = local.Paired
			status["cpp_output"] = local.Output
			if local.Cap >= 0 {
				status["cpp_volume_cap"] = local.Cap
			}
		}
	}

	ma := settings.Providers.MusicAssistant
	if !cfg.Enabled || !ma.Enabled || strings.TrimSpace(ma.ServerURL) == "" {
		return status
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	players, playerErr := a.musicAssistantPlayers(lookupCtx)
	if playerErr != nil {
		status["music_assistant_error"] = playerErr.Error()
		return status
	}
	for _, player := range players {
		local, _ := player["local"].(bool)
		if !local {
			continue
		}
		status["registered"] = true
		status["music_assistant_player_id"] = player["id"]
		status["music_assistant_available"] = player["available"]
		break
	}
	return status
}

func (a *API) resolveLocalMusicAssistantPlayerID(ctx context.Context) (string, error) {
	if a.Store == nil {
		return "", fmt.Errorf("persistent store unavailable")
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("settings not initialized")
	}
	if !settings.Services.Sendspin.Enabled {
		return "", fmt.Errorf("MuPiBox Sendspin player is disabled")
	}
	players, err := a.musicAssistantPlayers(ctx)
	if err != nil {
		return "", err
	}
	for _, player := range players {
		local, _ := player["local"].(bool)
		id, _ := player["id"].(string)
		if id == "" || !local {
			continue
		}
		if available, ok := player["available"].(bool); ok && !available {
			return "", fmt.Errorf("MuPiBox Sendspin player is currently unavailable in Music Assistant")
		}
		return id, nil
	}
	return "", fmt.Errorf("MuPiBox Sendspin player is not registered in Music Assistant yet")
}

func (a *API) registerSendspinRoutes(mux *http.ServeMux) {
	a.registerLocalSendspinVolumeRoute(mux)
	mux.HandleFunc("GET /api/admin/sendspin/status", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		jsonResponse(w, http.StatusOK, a.sendspinStatus(ctx))
	})
	mux.HandleFunc("GET /api/admin/sendspin/pairing-code", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !a.adminAuthenticated(r) {
			problem(w, http.StatusUnauthorized, errors.New("Admin login required"))
			return
		}
		if !a.cppLabSelected() || !cppLabAvailable() {
			problem(w, http.StatusConflict, errors.New("C++ receiver is not enabled"))
			return
		}
		out, err := cppLabCommand(r.Context(), "status-kv")
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		code, err := cppPairingCode(out)
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{"code": code})
	})
	mux.HandleFunc("POST /api/admin/sendspin/restart", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, fmt.Errorf("Sendspin runtime unavailable"))
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !ok || !settings.Services.Sendspin.Enabled {
			problem(w, http.StatusConflict, fmt.Errorf("Sendspin player is disabled"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		err = a.Connectivity.SetSendspinService(ctx, true)
		cancel()
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"restarted": true})
	})
}
