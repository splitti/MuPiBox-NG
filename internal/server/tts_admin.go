package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
	"mupibox/internal/tts"
	"mupibox/internal/tts/manifest"
)

type ttsVoiceSummary struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Quality     string `json:"quality"`
	Engine      string `json:"engine"`
	License     string `json:"license,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
}

type ttsGenerationStatus struct {
	ID              int64  `json:"id"`
	Status          string `json:"status"`
	Language        string `json:"language"`
	VoiceID         string `json:"voice_id"`
	PendingHigh     int    `json:"pending_high"`
	PendingNormal   int    `json:"pending_normal"`
	PendingLow      int    `json:"pending_low"`
	Processing      int    `json:"processing"`
	Completed       int    `json:"completed"`
	Failed          int    `json:"failed"`
	ProgressPercent int    `json:"progress_percent"`
}

type ttsStatusResponse struct {
	Enabled             bool                 `json:"enabled"`
	Available           bool                 `json:"available"`
	Engine              string               `json:"engine,omitempty"`
	EngineVersion       string               `json:"engine_version,omitempty"`
	Language            string               `json:"language"`
	Voice               *ttsVoiceSummary     `json:"voice,omitempty"`
	CPULimitPercent     int                  `json:"cpu_limit_percent"`
	PreRenderingEnabled bool                 `json:"pre_rendering_enabled"`
	BackgroundPaused    bool                 `json:"background_paused"`
	WorkerRunning       bool                 `json:"worker_running"`
	ActiveGeneration    *ttsGenerationStatus `json:"active_generation,omitempty"`
	BuildingGeneration  *ttsGenerationStatus `json:"building_generation,omitempty"`
	CacheEntries        int                  `json:"cache_entries"`
	CacheSizeBytes      int64                `json:"cache_size_bytes"`
	LastError           string               `json:"last_error,omitempty"`
}

func generationProgressPercent(counts store.TTSJobCounts) int {
	total := counts.Done + counts.Error + counts.HighPending + counts.HighRunning + counts.NormalPending + counts.NormalRunning + counts.LowPending + counts.LowRunning
	if total == 0 {
		return 100
	}
	return (counts.Done + counts.Error) * 100 / total
}

func (a *API) ttsGenerationStatusFor(gen store.TTSGeneration) (ttsGenerationStatus, error) {
	counts, err := a.Store.CountTTSJobs(gen.ID)
	if err != nil {
		return ttsGenerationStatus{}, err
	}
	return ttsGenerationStatus{
		ID: gen.ID, Status: gen.Status, Language: gen.Language, VoiceID: gen.VoiceID,
		PendingHigh: counts.HighPending, PendingNormal: counts.NormalPending, PendingLow: counts.LowPending,
		Processing: counts.HighRunning + counts.NormalRunning + counts.LowRunning,
		Completed:  counts.Done, Failed: counts.Error, ProgressPercent: generationProgressPercent(counts),
	}, nil
}

// buildTTSStatus assembles the admin status view from the store's
// generation/job state and the manager's own runtime state. It never blocks
// on rendering: all figures are point-in-time reads of already-persisted
// state (see internal/tts's building/active/stale/purging state machine).
func (a *API) buildTTSStatus() (ttsStatusResponse, error) {
	settings, err := a.currentSettings()
	if err != nil {
		return ttsStatusResponse{}, err
	}
	out := ttsStatusResponse{
		Enabled: settings.TTS.Enabled, Language: settings.TTS.Language,
		CPULimitPercent: settings.TTS.BackgroundCPUPercent, PreRenderingEnabled: settings.TTS.PreRenderingEnabled,
		Available: a.CurrentTTSManager() != nil,
	}
	if a.CurrentTTSManager() != nil {
		out.Engine = a.CurrentTTSManager().EngineName()
		out.EngineVersion = a.CurrentTTSManager().EngineVersion()
		out.WorkerRunning = a.CurrentTTSManager().Running()
		out.BackgroundPaused = a.CurrentTTSManager().BackgroundPaused()
		out.LastError = a.CurrentTTSManager().LastError()
	}
	if a.Store == nil {
		return out, nil
	}
	gen, ok, err := a.Store.CurrentTTSGeneration()
	if err != nil {
		return ttsStatusResponse{}, err
	}
	if !ok {
		return out, nil
	}
	genStatus, err := a.ttsGenerationStatusFor(gen)
	if err != nil {
		return ttsStatusResponse{}, err
	}
	if gen.Status == store.GenerationActive {
		out.ActiveGeneration = &genStatus
	} else {
		out.BuildingGeneration = &genStatus
	}
	if voice, ok, err := a.Store.GetTTSVoice(gen.VoiceID); err == nil && ok {
		out.Voice = &ttsVoiceSummary{ID: voice.ID, DisplayName: voice.DisplayName, Quality: voice.Quality, Engine: voice.Engine, License: voice.License, SourceURL: voice.SourceURL}
	}
	if a.CurrentTTSManager() != nil {
		if count, size, err := a.CurrentTTSManager().CacheStats(gen.ID); err == nil {
			out.CacheEntries, out.CacheSizeBytes = count, size
		}
	}
	return out, nil
}

func (a *API) ttsConfigRequestDefaults() store.TTSSettings {
	settings, err := a.currentSettings()
	if err != nil {
		return store.TTSSettings{BackgroundCPUPercent: 30}
	}
	return settings.TTS
}

func voiceAvailabilityError(voice store.TTSVoice, ok bool, language string) error {
	if !ok || !voice.Available {
		return errors.New("selected voice is not installed or not available")
	}
	if voice.Language != language {
		return errors.New("selected voice does not match the selected language")
	}
	return nil
}

func (a *API) registerTTSRoutes(mux *http.ServeMux) {
	a.registerTTSOnlineRoutes(mux)
	mux.HandleFunc("GET /api/admin/tts/status", func(w http.ResponseWriter, r *http.Request) {
		status, err := a.buildTTSStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("GET /api/admin/tts/config", func(w http.ResponseWriter, r *http.Request) {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, settings.TTS)
	})

	mux.HandleFunc("PUT /api/admin/tts/config", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		// A config PUT is one logical state transition: read current settings,
		// save the new settings and switch the cache generation. Serialize that
		// sequence so two browser/API clients cannot both act on the same stale
		// snapshot and leave two non-stale generations behind.
		a.ttsConfigMu.Lock()
		defer a.ttsConfigMu.Unlock()

		var input store.TTSSettings
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		input.Language = strings.TrimSpace(input.Language)
		input.VoiceID = strings.TrimSpace(input.VoiceID)
		input.Provider = strings.ToLower(strings.TrimSpace(input.Provider))
		input.ProviderRegion = strings.ToLower(strings.TrimSpace(input.ProviderRegion))
		if input.BackgroundCPUPercent == 0 {
			input.BackgroundCPUPercent = 30
		}
		if input.BackgroundCPUPercent < 1 || input.BackgroundCPUPercent > 100 {
			problem(w, http.StatusBadRequest, errors.New("background_cpu_percent must be 1..100"))
			return
		}
		current, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = errors.New("settings not initialized")
			}
			problem(w, http.StatusInternalServerError, err)
			return
		}
		var voice store.TTSVoice
		if input.Enabled {
			if input.Language == "" || input.VoiceID == "" {
				problem(w, http.StatusBadRequest, errors.New("enabled tts requires language and voice_id"))
				return
			}
			voice, ok, err = a.Store.GetTTSVoice(input.VoiceID)
			if err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
			if verr := voiceAvailabilityError(voice, ok, input.Language); verr != nil {
				problem(w, http.StatusBadRequest, verr)
				return
			}
			if input.Provider == "" {
				input.Provider = strings.ToLower(strings.TrimSpace(voice.Engine))
			}
			if input.Provider != strings.ToLower(strings.TrimSpace(voice.Engine)) {
				problem(w, http.StatusBadRequest, errors.New("selected voice does not match the selected TTS provider"))
				return
			}
			if strings.TrimSpace(input.Quality) != "" && input.Quality != voice.Quality {
				problem(w, http.StatusBadRequest, errors.New("quality does not match the selected voice"))
				return
			}
			input.Quality = voice.Quality
			manager := a.CurrentTTSManager()
			if manager == nil || !manager.SupportsEngine(voice.Engine) {
				problem(w, http.StatusServiceUnavailable, errors.New("selected TTS engine is unavailable"))
				return
			}
			if input.Provider == "azure" {
				region, regionErr := tts.NormalizeAzureRegion(input.ProviderRegion)
				if regionErr != nil {
					problem(w, http.StatusBadRequest, regionErr)
					return
				}
				voiceRegion, voiceRegionErr := tts.AzureVoiceRegion(voice)
				if voiceRegionErr != nil || voiceRegion != region {
					problem(w, http.StatusBadRequest, errors.New("selected Azure voice was loaded for a different region; refresh the online voice list"))
					return
				}
				input.ProviderRegion = region
				if _, configured, keyErr := a.Store.LoadTTSProviderAPIKey("azure"); keyErr != nil {
					problem(w, http.StatusInternalServerError, keyErr)
					return
				} else if !configured {
					problem(w, http.StatusConflict, errors.New("Azure Speech API key is not configured"))
					return
				}
			} else {
				input.ProviderRegion = ""
			}
			if input.Provider == "google-cloud" {
				raw, configured, secretErr := a.Store.LoadTTSProviderServiceAccount("google-cloud")
				if secretErr != nil {
					problem(w, http.StatusInternalServerError, secretErr)
					return
				}
				if !configured {
					problem(w, http.StatusConflict, errors.New("Google Cloud TTS service account is not configured"))
					return
				}
				account, parseErr := tts.ParseGoogleCloudServiceAccount(raw)
				if parseErr != nil {
					problem(w, http.StatusConflict, parseErr)
					return
				}
				voiceProject, projectErr := tts.GoogleCloudVoiceProject(voice)
				if projectErr != nil || voiceProject != account.ProjectID {
					problem(w, http.StatusBadRequest, errors.New("selected Google Cloud voice belongs to a different project; refresh the online voice list"))
					return
				}
			}
		}
		next := current
		next.TTS = input
		next = store.NormalizeBoxSettings(next)
		if err = store.ValidateBoxSettings(next); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err = a.Store.SaveBoxSettings(next); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		// Switching automatic rendering off also stops a running NORMAL/LOW
		// synthesis, not just queued jobs. HIGH/on-demand speech is preserved.
		if (current.TTS.PreRenderingEnabled && !input.PreRenderingEnabled) || (current.TTS.Enabled && !input.Enabled) {
			if manager := a.CurrentTTSManager(); manager != nil {
				if _, pauseErr := manager.PauseBackgroundRendering(); pauseErr != nil {
					problem(w, http.StatusInternalServerError, pauseErr)
					return
				}
			}
			a.cancelAutomaticTTSPreRendering()
			// Scan cancellation is cooperative; prune anything queued in
			// the short interval before a scanner observed cancellation.
			if manager := a.CurrentTTSManager(); manager != nil {
				if _, pauseErr := manager.PauseBackgroundRendering(); pauseErr != nil {
					problem(w, http.StatusInternalServerError, pauseErr)
					return
				}
			}
		} else if input.Enabled && input.PreRenderingEnabled && a.CurrentTTSManager() != nil {
			a.CurrentTTSManager().ResumeBackgroundRendering()
		}
		a.TTS = TTSConfig{Enabled: next.TTS.Enabled, Language: next.TTS.Language, Provider: next.TTS.Provider}

		cacheRelevant := input.Enabled && (current.TTS.Language != input.Language || current.TTS.VoiceID != input.VoiceID || current.TTS.Provider != input.Provider || current.TTS.ProviderRegion != input.ProviderRegion)
		if input.Enabled && a.CurrentTTSManager() != nil {
			if _, hasGen, _ := a.Store.CurrentTTSGeneration(); !hasGen {
				cacheRelevant = true
			}
			if cacheRelevant {
				if _, err = a.CurrentTTSManager().SwitchLanguage(r.Context(), tts.Config{
					Enabled: true, Language: input.Language, VoiceID: input.VoiceID, Provider: input.Provider,
					ProviderRegion: input.ProviderRegion, BackgroundCPUPercent: input.BackgroundCPUPercent,
				}); err != nil {
					problem(w, http.StatusInternalServerError, err)
					return
				}
			} else if gen, hasGen, _ := a.Store.CurrentTTSGeneration(); hasGen && gen.BackgroundCPUPercent != input.BackgroundCPUPercent {
				if err = a.Store.UpdateTTSGenerationCPUPercent(gen.ID, input.BackgroundCPUPercent); err != nil {
					problem(w, http.StatusInternalServerError, err)
					return
				}
			}
			a.CurrentTTSManager().Start()
			// SwitchLanguage always seeds only the tiny fixed HIGH-priority
			// system set. Everything proactive beyond that (navigation,
			// library/provider content plus battery/clock/Wi-Fi phrases) is
			// controlled by pre_rendering_enabled. The wrapper below is a
			// silent no-op when the switch is off, so all four engines keep
			// the same lazy/on-demand semantics. Manual cache actions bypass
			// this automatic gate intentionally.
			a.ScheduleAutomaticTTSPreRendering()
		} else if !input.Enabled && a.CurrentTTSManager() != nil {
			a.CurrentTTSManager().Stop()
		}
		status, err := a.buildTTSStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"settings": next.TTS, "status": status})
	})

	mux.HandleFunc("GET /api/admin/tts/voices", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		language := strings.TrimSpace(r.URL.Query().Get("language"))
		catalog, err := manifest.Load()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		settings, _ := a.currentSettings()
		activeModelID := ""
		if activeVoice, ok := manifest.FindSelectable(catalog, settings.TTS.VoiceID); ok {
			activeModelID = activeVoice.ModelID()
		}
		type voiceInfo struct {
			ID               string `json:"id"`
			Language         string `json:"language"`
			VoiceFamily      string `json:"voice_family"`
			DisplayName      string `json:"display_name"`
			Engine           string `json:"engine"`
			Quality          string `json:"quality"`
			Tier             string `json:"tier"`
			Installed        bool   `json:"installed"`
			Available        bool   `json:"available"`
			Active           bool   `json:"active"`
			Removable        bool   `json:"removable"`
			PreviewAvailable bool   `json:"preview_available"`
			SpeakerSupport   bool   `json:"speaker_support"`
			SpeakerID        *int   `json:"speaker_id,omitempty"`
			License          string `json:"license"`
			SourceURL        string `json:"source_url"`
			ModelID          string `json:"model_id"`
			SharedModel      bool   `json:"shared_model"`
			ModelSizeBytes   int64  `json:"model_size_bytes,omitempty"`
			Recommended      bool   `json:"recommended,omitempty"`
			Experimental     bool   `json:"experimental,omitempty"`
			Note             string `json:"note,omitempty"`
		}
		out := []voiceInfo{}
		voicesDir := a.ttsVoicesDir()
		for _, v := range manifest.Selectable(catalog) {
			if language != "" && v.Language != language {
				continue
			}
			modelInfo, modelErr := os.Stat(manifest.ModelPath(voicesDir, v))
			configInfo, configErr := os.Stat(manifest.ConfigPath(voicesDir, v))
			installedOnDisk := modelErr == nil && configErr == nil && modelInfo.Mode().IsRegular() && configInfo.Mode().IsRegular() && modelInfo.Size() > 0 && configInfo.Size() > 0
			active := settings.TTS.VoiceID == v.ID()
			sharedModel := len(manifest.ModelMembers(catalog, v)) > 1
			info := voiceInfo{
				ID: v.ID(), Language: v.Language, VoiceFamily: v.VoiceFamily, DisplayName: v.DisplayName, Engine: "piper", Quality: v.Quality,
				Tier: string(v.Tier), Active: active,
				SpeakerSupport: v.SpeakerID != nil, SpeakerID: v.SpeakerID, License: v.License, SourceURL: v.SourceURL,
				ModelID: v.ModelID(), SharedModel: sharedModel, ModelSizeBytes: v.ModelSizeBytes,
				Recommended: v.Recommended, Experimental: v.Experimental, Note: v.Note,
			}
			if installedOnDisk {
				info.ModelSizeBytes = modelInfo.Size()
			}
			if row, ok, err := a.Store.GetTTSVoice(v.ID()); err == nil && ok {
				info.Installed = row.Available
				info.Available = row.Available
				if strings.TrimSpace(row.License) != "" {
					info.License = row.License
				}
			}
			info.Removable = info.Installed && v.Tier == manifest.TierOptional && !manifest.ModelRequiredByMandatory(catalog, v) && activeModelID != v.ModelID()
			info.PreviewAvailable = info.Installed || strings.TrimSpace(v.SampleURL) != ""
			out = append(out, info)
		}
		jsonResponse(w, http.StatusOK, map[string]any{"voices": out})
	})

	mux.HandleFunc("POST /api/admin/tts/voices/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		voice, err := ttsCatalogVoice(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		if a.NewAudioBackend == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("audio backend unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := a.playTTSVoicePreview(ctx, voice); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"playing": true})
	})

	mux.HandleFunc("POST /api/admin/tts/voices/{id}/install", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("TTS voice installation is unavailable"))
			return
		}
		voice, err := ttsCatalogVoice(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		a.ttsVoiceMu.Lock()
		defer a.ttsVoiceMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 9*time.Minute)
		defer cancel()
		changed, err := a.Connectivity.InstallTTSVoice(ctx, voice.ID())
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if _, err = tts.SyncInstalledVoices(a.Store, a.ttsVoicesDir()); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		row, ok, err := a.Store.GetTTSVoice(voice.ID())
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !ok || !row.Available {
			problem(w, http.StatusBadGateway, errors.New("voice files were downloaded but could not be activated"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"installed": true, "changed": changed, "voice_id": voice.ID()})
	})

	mux.HandleFunc("DELETE /api/admin/tts/voices/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("TTS voice removal is unavailable"))
			return
		}
		voice, err := ttsCatalogVoice(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		if voice.Tier != manifest.TierOptional {
			problem(w, http.StatusConflict, errors.New("mandatory TTS voices cannot be removed"))
			return
		}
		catalog, err := manifest.Load()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if manifest.ModelRequiredByMandatory(catalog, voice) {
			problem(w, http.StatusConflict, errors.New("this voice shares its model with a mandatory voice"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if activeVoice, ok := manifest.FindSelectable(catalog, settings.TTS.VoiceID); ok && activeVoice.ModelID() == voice.ModelID() {
			problem(w, http.StatusConflict, errors.New("select a voice from another model before removing this shared model"))
			return
		}
		a.ttsVoiceMu.Lock()
		defer a.ttsVoiceMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		changed, err := a.Connectivity.RemoveTTSVoice(ctx, voice.ID())
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if _, err = tts.SyncInstalledVoices(a.Store, a.ttsVoicesDir()); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"installed": false, "changed": changed, "voice_id": voice.ID()})
	})

	mux.HandleFunc("POST /api/admin/tts/test", func(w http.ResponseWriter, r *http.Request) {
		if a.CurrentTTSManager() == nil || a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("tts engine unavailable"))
			return
		}
		var input struct {
			Text     string `json:"text"`
			Language string `json:"language,omitempty"`
			VoiceID  string `json:"voice_id,omitempty"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(input.Text) == "" {
			problem(w, http.StatusBadRequest, errors.New("text is required"))
			return
		}
		voiceID := strings.TrimSpace(input.VoiceID)
		language := strings.TrimSpace(input.Language)
		if voiceID == "" {
			defaults := a.ttsConfigRequestDefaults()
			voiceID, language = defaults.VoiceID, defaults.Language
		}
		if voiceID == "" {
			problem(w, http.StatusBadRequest, errors.New("no voice selected"))
			return
		}
		voice, ok, err := a.Store.GetTTSVoice(voiceID)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if verr := voiceAvailabilityError(voice, ok, cmpLanguage(language, voice)); verr != nil {
			problem(w, http.StatusBadRequest, verr)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		path, cleanup, err := a.CurrentTTSManager().RenderTestClip(ctx, voice, input.Text)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if err := a.playTestClip(path, cleanup); err != nil {
			cleanup()
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"playing": true})
	})

	// Manual stop is deliberately separate from disabling TTS: only the
	// automatic flag and NORMAL/LOW cache queue are stopped; HIGH speech,
	// already cached WAVs and playback stay available. No reboot required.
	mux.HandleFunc("POST /api/admin/tts/cache/stop", func(w http.ResponseWriter, r *http.Request) {
		a.ttsConfigMu.Lock()
		defer a.ttsConfigMu.Unlock()
		manager := a.CurrentTTSManager()
		if manager == nil || a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("tts engine unavailable"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		settings.TTS.PreRenderingEnabled = false
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if _, err = manager.PauseBackgroundRendering(); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.cancelAutomaticTTSPreRendering()
		if _, err = manager.PauseBackgroundRendering(); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		status, err := a.buildTTSStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{"settings": settings.TTS, "status": status})
	})

	// Rebuild starts a fresh generation for the current configuration
	// through the exact same state machine as a language/voice change (see
	// PUT .../config): the previous generation is only marked stale, never
	// deleted synchronously, and this call returns as soon as the new
	// generation exists -- it never waits for rendering.
	mux.HandleFunc("POST /api/admin/tts/cache/rebuild", func(w http.ResponseWriter, r *http.Request) {
		a.ttsConfigMu.Lock()
		defer a.ttsConfigMu.Unlock()
		if a.CurrentTTSManager() == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("tts engine unavailable"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !settings.TTS.Enabled || settings.TTS.VoiceID == "" {
			problem(w, http.StatusConflict, errors.New("tts is not configured"))
			return
		}
		if _, err := a.CurrentTTSManager().SwitchLanguage(r.Context(), tts.Config{
			Enabled: true, Language: settings.TTS.Language, VoiceID: settings.TTS.VoiceID, Provider: settings.TTS.Provider,
			ProviderRegion: settings.TTS.ProviderRegion, BackgroundCPUPercent: settings.TTS.BackgroundCPUPercent,
		}); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.CurrentTTSManager().ResumeBackgroundRendering()
		a.CurrentTTSManager().Start()
		a.runManualTTSPreRendering(func(ctx context.Context) {
			_ = a.RegisterAllSpeakableContent(ctx)
			if ctx.Err() == nil {
				a.RegisterDynamicSpeechPhrases(ctx)
			}
		})
		status, err := a.buildTTSStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, status)
	})

	// FillMissing registers all currently known speakable content against
	// the CURRENT generation without creating a new one: EnsureText is a
	// no-op for text that already has a cache file, so this only ever
	// enqueues genuinely missing (or previously failed, see
	// store.EnqueueTTSJob) entries -- unlike rebuild, which always starts a
	// fresh generation.
	mux.HandleFunc("POST /api/admin/tts/cache/fill-missing", func(w http.ResponseWriter, r *http.Request) {
		a.ttsConfigMu.Lock()
		defer a.ttsConfigMu.Unlock()
		if a.CurrentTTSManager() == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("tts engine unavailable"))
			return
		}
		if _, ok, err := a.Store.CurrentTTSGeneration(); err != nil || !ok {
			problem(w, http.StatusConflict, errors.New("tts is not configured"))
			return
		}
		a.CurrentTTSManager().ResumeBackgroundRendering()
		a.runManualTTSPreRendering(func(ctx context.Context) {
			_ = a.RegisterAllSpeakableContent(ctx)
			if ctx.Err() == nil {
				a.RegisterDynamicSpeechPhrases(ctx)
			}
		})
		jsonResponse(w, http.StatusAccepted, map[string]bool{"started": true})
	})

	// Cleanup forces the same stale/purging sweep the worker performs
	// periodically on its own; it only ever removes generations that are
	// already not-current, never the active/building one.
	mux.HandleFunc("POST /api/admin/tts/cache/cleanup", func(w http.ResponseWriter, r *http.Request) {
		if a.CurrentTTSManager() == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("tts engine unavailable"))
			return
		}
		if err := a.CurrentTTSManager().PurgeNow(); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"cleaned": true})
	})

	// Speak is the touch-UI on-demand playback path (see docs/tts.md's
	// "USER REQUEST" flow): cache hit plays immediately, a cache miss
	// enqueues a bounded HIGH-priority render and waits for it. Not under
	// /api/admin/ -- the player itself uses this without admin auth, same
	// as /api/command and /api/home.
	mux.HandleFunc("POST /api/speak", func(w http.ResponseWriter, r *http.Request) {
		if a.CurrentTTSManager() == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("tts unavailable"))
			return
		}
		var input struct {
			SourceType string `json:"source_type"`
			SourceRef  string `json:"source_ref"`
			Text       string `json:"text"`
			// KeepMusic speaks over the music instead of pausing it.
			KeepMusic bool `json:"keep_music"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(input.Text) == "" {
			problem(w, http.StatusBadRequest, errors.New("text is required"))
			return
		}
		// Resolve the speech before interrupting playback. A cache miss can
		// take several seconds on a Pi; music should only pause when the
		// announcement is actually ready to start.
		// Same budget as /api/admin/tts/test (RenderTestClip): High-quality
		// Piper models are intentionally offered on demand and can take well
		// over 20s for an uncached sentence on a Pi 4/1 GB. The larger budget
		// is only a ceiling; cached or faster voices still return immediately.
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		path, err := a.CurrentTTSManager().ResolveSpeech(ctx, input.SourceType, input.SourceRef, input.Text)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		// Tap-to-speak always names its pre-registered speech source
		// (category, item, clock/status): that is navigation speech and stays
		// a plain clip at box volume. Only free-text messages without a
		// source (Admin, companion app) get the notification chime and boost.
		play := a.playNotificationSpeech
		if strings.TrimSpace(input.SourceType) != "" {
			play = func(path string, _ func()) error { return a.playNameClip(path, input.KeepMusic) }
		}
		if err := play(path, func() {}); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"speaking": true})
	})
}

// cmpLanguage lets a voice test omit language and just validate against the
// voice's own language, while still enforcing a match when a caller
// supplies one explicitly (e.g. testing a voice before saving it as the new
// global language).
func cmpLanguage(requested string, voice store.TTSVoice) string {
	if requested == "" {
		return voice.Language
	}
	return requested
}

// Silence between the end of a spoken clip and resuming interrupted playback.
const (
	announcementResumeGap = time.Second
	notificationResumeGap = 300 * time.Millisecond
)

type ttsPlaybackInterruption struct {
	api             *API
	resumePlayer    bool
	playerIdentity  string
	resumeSpotify   bool
	resumePhone     bool
	spotifyTrackURI string
}

func corePlaybackIdentity(status core.Status) string {
	if status.Index < 0 || status.Index >= len(status.Queue) {
		return ""
	}
	track := status.Queue[status.Index]
	return status.FolderID + "\x00" + track.Provider + "\x00" + track.ID
}

// interruptPlaybackForTTS pauses only playback that is actually running at
// the instant a TTS clip is ready. The returned token remembers exactly what
// MuPiBox paused so it can safely restore only that playback later.
func (a *API) interruptPlaybackForTTS() ttsPlaybackInterruption {
	interruption := ttsPlaybackInterruption{api: a}
	if a.Player != nil {
		status := a.Player.Status()
		if status.State == "playing" {
			if err := a.Player.Execute(core.Command{Action: "pause"}); err == nil {
				interruption.resumePlayer = true
				interruption.playerIdentity = corePlaybackIdentity(status)
			}
		}
	}
	// Only a phone that takes the keys of the box can be started again.
	if status := a.phoneStream().Status(); status.State == "playing" && status.Controls {
		interruption.resumePhone = a.phoneStream().Command(context.Background(), "pause") == nil
	}
	if a.Spotify != nil {
		status := a.Spotify.Status()
		if status.Playing() {
			trackURI := ""
			if status.Track != nil {
				trackURI = status.Track.URI
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := a.Spotify.Client().Pause(ctx)
			cancel()
			if err == nil {
				interruption.resumeSpotify = true
				interruption.spotifyTrackURI = trackURI
			}
		}
	}
	return interruption
}

// resumeAfter restores playback only when it is still in the exact state
// created by interruptPlaybackForTTS. A user stop, track change or manual
// resume during the announcement wins and is never undone by this callback.
func (i ttsPlaybackInterruption) resumeAfter(delay time.Duration) {
	if delay > 0 {
		time.Sleep(delay)
	}
	// Bedtime or a sleep timer may have begun during the announcement.
	if i.api == nil || i.api.parentalPlaybackAllowed("") != nil {
		return
	}
	if i.resumePhone && i.api.phoneStream().Status().State == "paused" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = i.api.phoneStream().Command(ctx, "play")
		cancel()
	}
	if i.resumePlayer && i.api.Player != nil {
		current := i.api.Player.Status()
		if current.State == "paused" && corePlaybackIdentity(current) == i.playerIdentity {
			_ = i.api.Player.Execute(core.Command{Action: "play"})
		}
	}
	if i.resumeSpotify && i.api.Spotify != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		current, err := i.api.Spotify.Client().FetchStatus(ctx)
		if err != nil {
			current = i.api.Spotify.Status()
		}
		sameTrack := i.spotifyTrackURI == ""
		if current.Track != nil && current.Track.URI == i.spotifyTrackURI {
			sameTrack = true
		}
		if current.Connected && current.Paused && !current.Stopped && sameTrack {
			_ = i.api.Spotify.Client().Resume(ctx)
		}
		cancel()
	}
}

// playNotificationSpeech adds a short chime to user-triggered messages, without
// affecting navigation speech or voice previews. The entire sequence owns one
// playback interruption so music cannot restart between chime and speech.
func (a *API) playNotificationSpeech(path string, cleanup func()) error {
	if a.NewAudioBackend == nil {
		return errors.New("audio backend unavailable")
	}
	volume := a.notificationSpeechVolume()
	interruption := a.interruptPlaybackForTTS()
	go func() {
		defer cleanup()
		defer interruption.resumeAfter(notificationResumeGap)
		time.Sleep(180 * time.Millisecond)
		chime, chimeErr := notificationSoundPath(a.notificationSoundID())
		if chimeErr != nil {
			chime, chimeErr = notificationSoundPath(defaultNotificationSoundID)
		}
		if chimeErr == nil {
			_ = a.playNotificationSegment(chime, a.notificationChimeVolume())
			time.Sleep(220 * time.Millisecond)
		}
		_ = a.playNotificationSegment(path, volume)
	}()
	return nil
}

// The very short chime needs more headroom than speech to be clearly audible.
// Preserve mute and the configured maximum volume.
func (a *API) notificationChimeVolume() int {
	volume := a.currentBoxVolume()
	if volume == 0 {
		return 0
	}
	boosted := volume * 2
	limit := 100
	if a.Player != nil && a.Player.Status().MaxVolume > 0 {
		limit = a.Player.Status().MaxVolume
	}
	if boosted > limit {
		boosted = limit
	}
	return boosted
}

// TTS renders tend to be quieter than compressed audiobooks. Apply a modest
// dedicated speech boost; never break mute or exceed the box volume limit.
func (a *API) notificationSpeechVolume() int {
	volume := a.currentBoxVolume()
	if volume == 0 {
		return 0
	}
	boosted := (volume*17 + 9) / 10
	limit := 100
	if a.Player != nil && a.Player.Status().MaxVolume > 0 {
		limit = a.Player.Status().MaxVolume
	}
	if boosted > limit {
		boosted = limit
	}
	return boosted
}

// playNotificationSegment waits for actual end-of-file, including mpv's
// keep-open mode where position reaches duration without setting Ended.
func (a *API) playNotificationSegment(path string, volume int) error {
	backend := a.NewAudioBackend()
	if backend == nil {
		return errors.New("audio backend unavailable")
	}
	defer backend.Close()
	if err := backend.Load(context.Background(), path, volume); err != nil {
		return err
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := backend.Snapshot()
		if err != nil {
			return err
		}
		if snapshot.Ended || (snapshot.Duration > 0 && snapshot.Position >= snapshot.Duration-0.05) {
			return nil
		}
		time.Sleep(60 * time.Millisecond)
	}
	return errors.New("notification audio timed out")
}

// playTestClip is the single playback path for TTS announcements and voice
// previews. It pauses active playback immediately before the clip starts and
// restores that same playback one second after the clip has finished. The
// TTS clip itself uses a dedicated one-shot backend and never enters the
// user's media queue.
func (a *API) playTestClip(path string, cleanup func()) error {
	return a.playClip(path, cleanup, a.interruptPlaybackForTTS)
}

func (a *API) playClip(path string, cleanup func(), interrupt func() ttsPlaybackInterruption) error {
	if a.NewAudioBackend == nil {
		return errors.New("audio backend unavailable")
	}
	backend := a.NewAudioBackend()
	// TTS shares the exact same provider-neutral box-volume policy as media
	// and system sounds. This includes mute (0) and the configured MaxVolume.
	volume := a.currentBoxVolume()
	interruption := interrupt()
	// TTS clips are a short, one-shot, dedicated backend instance (never the
	// shared player Controller), so there is nothing to supersede/cancel
	// here -- context.Background() is deliberate, not a placeholder; the
	// HW-001 cancellation path is specific to the Controller's own backend.
	if err := backend.Load(context.Background(), path, volume); err != nil {
		_ = backend.Close()
		go interruption.resumeAfter(0)
		return err
	}
	go func() {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			snapshot, err := backend.Snapshot()
			// mpv is started with --keep-open=yes. Depending on the mpv/ALSA
			// combination eof-reached may therefore stay false even though
			// time-pos has reached duration. Treat either signal as a
			// completed announcement so media is not left paused until the
			// 30-second safety timeout.
			finishedByPosition := snapshot.Duration > 0 && snapshot.Position >= snapshot.Duration-0.05
			if err != nil || snapshot.Ended || finishedByPosition {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		_ = backend.Close()
		cleanup()
		interruption.resumeAfter(announcementResumeGap)
	}()
	return nil
}
