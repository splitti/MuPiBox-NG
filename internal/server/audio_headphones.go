package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/store"
)

// localHardwareSinks returns independently routable, physical ALSA outputs.
// HDMI, Bluetooth, monitors and MuPiBox's own virtual bus are not headphone
// candidates. Selecting a secondary output never enables the HAT implicitly.
func localHardwareSinks(sinks []audioPipeWireSink) []audioPipeWireSink {
	out := make([]audioPipeWireSink, 0, len(sinks))
	seen := map[string]bool{}
	for _, sink := range sinks {
		name := strings.ToLower(sink.Name)
		if !strings.HasPrefix(name, "alsa_output.") || strings.Contains(name, "hdmi") || seen[sink.Name] {
			continue
		}
		seen[sink.Name] = true
		out = append(out, sink)
	}
	return out
}

// The optional output must not be the configured primary physical device.
// HAT-driven boxes normally identify their primary output by MAX98357A.
func isPrimaryAudioSink(settings store.BoxSettings, sink audioPipeWireSink) bool {
	device := strings.TrimSpace(settings.Audio.Device)
	if device == "pipewire/"+sink.Name {
		return true
	}
	if (settings.MuPiHAT.AudioEnabled || strings.Contains(strings.ToLower(device), "max98357a")) &&
		strings.Contains(strings.ToLower(sink.ALSACardID+" "+sink.Name+" "+sink.Description), "max98357a") {
		return true
	}
	if i := strings.Index(strings.ToUpper(device), "CARD="); i >= 0 {
		card := strings.SplitN(device[i+5:], ",", 2)[0]
		if card != "" && strings.Contains(strings.ToLower(sink.ALSACardID+" "+sink.Name), strings.ToLower(card)) {
			return true
		}
	}
	return false
}

func secondaryAudioCandidates(settings store.BoxSettings, sinks []audioPipeWireSink) []audioPipeWireSink {
	local := localHardwareSinks(sinks)
	if len(local) < 2 {
		return nil
	}
	out := make([]audioPipeWireSink, 0, len(local)-1)
	for _, sink := range local {
		if !isPrimaryAudioSink(settings, sink) {
			out = append(out, sink)
		}
	}
	return out
}

func activeHeadphoneSink(settings store.BoxSettings, sinks []audioPipeWireSink) bool {
	if !settings.Output.HeadphonesEnabled {
		return false
	}
	for _, sink := range secondaryAudioCandidates(settings, sinks) {
		if sink.Name == settings.Output.HeadphonesSink {
			return true
		}
	}
	return false
}

// registerHeadphoneRoutes is admin-only; the child's selection is handled by
// the existing /api/output-targets/select permission and routing flow.
// switchLocalHeadphones is intentionally not an HTTP endpoint: the child
// already uses /api/output-targets/select, while a physical button invokes
// the same verified selection path without creating a permission bypass.
func (a *API) switchLocalHeadphones(ctx context.Context) error {
	settings, err := a.currentSettings()
	if err != nil {
		return err
	}
	if a.parentalSettings().Enabled && a.parentalSettings().BlockOutputSelection {
		return errors.New("parental control: output switching is blocked")
	}
	if !settings.Output.HeadphonesEnabled {
		return nil
	}
	if settings.Output.TargetID != "local" && settings.Output.TargetID != "local-headphones" {
		return nil // Do not steal playback from an external Bluetooth/MA target.
	}
	next := "local-headphones"
	if settings.Output.TargetID == "local-headphones" {
		next = "local"
	}
	_, err = a.selectOutputTarget(ctx, next)
	return err
}

func (a *API) registerHeadphoneRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/admin/audio/headphones", func(w http.ResponseWriter, r *http.Request) {
		a.cppPolicyMu.Lock()
		defer a.cppPolicyMu.Unlock()
		if a.cppLabSelected() {
			problem(w, http.StatusConflict, errors.New("Switch Sendspin to Go before changing headphone configuration"))
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("settings store unavailable"))
			return
		}
		var input struct {
			Enabled   bool   `json:"enabled"`
			Sink      string `json:"sink"`
			MaxVolume int    `json:"max_volume"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if input.Enabled {
			if input.MaxVolume < 1 || input.MaxVolume > 100 {
				problem(w, http.StatusBadRequest, errors.New("output.headphones_max_volume must be 1..100"))
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			sinks := parsePipeWireSinks(commandText(ctx, "pw-dump"))
			cancel()
			desired := settings
			desired.Output.HeadphonesEnabled = true
			desired.Output.HeadphonesSink = strings.TrimSpace(input.Sink)
			desired.Output.HeadphonesMaxVolume = input.MaxVolume
			if err := store.ValidateBoxSettings(store.NormalizeBoxSettings(desired)); err != nil {
				problem(w, http.StatusBadRequest, err)
				return
			}
			if !activeHeadphoneSink(desired, sinks) {
				problem(w, http.StatusConflict, errors.New("secondary ALSA output missing, identical to primary, or no second local output detected"))
				return
			}
		}
		previousSettings := settings
		wasHeadphones := settings.Output.TargetID == "local-headphones"
		settings.Output.HeadphonesEnabled = input.Enabled
		if input.Enabled {
			settings.Output.HeadphonesSink = strings.TrimSpace(input.Sink)
			settings.Output.HeadphonesMaxVolume = input.MaxVolume
		} else {
			settings.Output.HeadphonesSink = ""
			if wasHeadphones {
				settings.Output.TargetID = "local"
			}
		}
		settings = store.NormalizeBoxSettings(settings)
		if err := store.ValidateBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		routeChanged := previousSettings.Output.TargetID != settings.Output.TargetID || previousSettings.Output.HeadphonesSink != settings.Output.HeadphonesSink
		limitChanged := store.EffectiveOutputMaxVolume(previousSettings) != store.EffectiveOutputMaxVolume(settings)
		if routeChanged || limitChanged {
			if err := a.prepareCppPolicy(r.Context(), previousSettings, settings, routeChanged); err != nil {
				problem(w, http.StatusBadGateway, err)
				return
			}
		}
		// Clamp before publishing a route back to speakers, including when the
		// headphone configuration is disabled from Admin during playback.
		if wasHeadphones && !input.Enabled && a.Player != nil {
			level := min(a.currentBoxVolume(), safeSpeakerSwitchVolume, store.EffectiveOutputMaxVolume(settings))
			if err := a.switchOutputPlaybackLevel("local", level); err != nil {
				problem(w, http.StatusBadGateway, err)
				return
			}
		}
		if a.Player != nil && store.EffectiveOutputMaxVolume(settings) < a.Player.Status().MaxVolume {
			if err := a.Player.SetMaxVolume(store.EffectiveOutputMaxVolume(settings)); err != nil {
				problem(w, http.StatusBadGateway, err)
				return
			}
		}
		if err := a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		// Reconcile the current physical contact when a secondary output is
		// newly enabled or replaced, without resetting manual overrides on
		// volume-only edits.
		if input.Enabled && (!previousSettings.Output.HeadphonesEnabled || previousSettings.Output.HeadphonesSink != settings.Output.HeadphonesSink) {
			if err := a.StartHeadphoneDetector(settings); err != nil {
				log.Printf("headphone detector reconfiguration: %v", err)
			}
		}
		if a.Player != nil {
			if err := a.Player.SetMaxVolume(store.EffectiveOutputMaxVolume(settings)); err != nil {
				problem(w, http.StatusBadGateway, err)
				return
			}
			a.pushBoxVolumeToSpotify("headphone limit changed")
		}
		// Do not increase the current level while the old headphone sink
		// can still be audible until the PipeWire retarget is confirmed.
		if a.Connectivity != nil && (wasHeadphones || settings.Output.TargetID == "local") {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			err := a.Connectivity.RetargetAudioBus(ctx)
			cancel()
			if err != nil {
				// The audio-bus daemon also polls persisted settings each second.
				// The response must disclose that immediate application failed.
				jsonResponse(w, http.StatusAccepted, map[string]any{"saved": true, "retarget_deferred": true})
				return
			}
		}
		if ((!routeChanged && limitChanged) || (routeChanged && a.Connectivity != nil)) && cppLabSettingsSelected(settings) {
			if err := a.finishCppPolicy(r.Context(), settings); err != nil {
				problem(w, http.StatusBadGateway, err)
				return
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true, "retarget_deferred": false})
	})
}
