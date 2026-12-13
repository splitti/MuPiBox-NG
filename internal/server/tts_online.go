package server

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/tts"
)

const (
	azureTTSDocsURL           = "https://learn.microsoft.com/azure/ai-services/speech-service/rest-text-to-speech"
	googleCloudTTSDocsURL     = "https://cloud.google.com/text-to-speech/docs"
	googleCloudTTSPricingURL  = "https://cloud.google.com/text-to-speech/pricing"
	googleTranslateServiceURL = "https://translate.google.com"
)

type onlineTTSVoiceInfo struct {
	ID           string   `json:"id"`
	Engine       string   `json:"engine"`
	Language     string   `json:"language"`
	VoiceFamily  string   `json:"voice_family"`
	DisplayName  string   `json:"display_name"`
	Quality      string   `json:"quality"`
	Gender       string   `json:"gender,omitempty"`
	Styles       []string `json:"styles,omitempty"`
	License      string   `json:"license"`
	SourceURL    string   `json:"source_url"`
	Installed    bool     `json:"installed"`
	Available    bool     `json:"available"`
	Experimental bool     `json:"experimental,omitempty"`
}

func (a *API) azureCredentials(region string) (tts.AzureCredentials, error) {
	if a.Store == nil {
		return tts.AzureCredentials{}, errors.New("persistent store unavailable")
	}
	if strings.TrimSpace(region) == "" {
		settings, err := a.currentSettings()
		if err != nil {
			return tts.AzureCredentials{}, err
		}
		region = settings.TTS.ProviderRegion
	}
	region, err := tts.NormalizeAzureRegion(region)
	if err != nil {
		return tts.AzureCredentials{}, err
	}
	key, ok, err := a.Store.LoadTTSProviderAPIKey("azure")
	if err != nil {
		return tts.AzureCredentials{}, err
	}
	if !ok {
		return tts.AzureCredentials{}, errors.New("Azure Speech API key is not configured")
	}
	return tts.AzureCredentials{Region: region, APIKey: key}, nil
}

func (a *API) googleCloudCredentials() (tts.GoogleCloudServiceAccount, error) {
	if a.Store == nil {
		return tts.GoogleCloudServiceAccount{}, errors.New("persistent store unavailable")
	}
	raw, ok, err := a.Store.LoadTTSProviderServiceAccount("google-cloud")
	if err != nil {
		return tts.GoogleCloudServiceAccount{}, err
	}
	if !ok {
		return tts.GoogleCloudServiceAccount{}, errors.New("Google Cloud TTS service account is not configured")
	}
	return tts.ParseGoogleCloudServiceAccount(raw)
}

func (a *API) listAndSyncAzureVoices(ctx context.Context, region, language string) ([]onlineTTSVoiceInfo, error) {
	credentials, err := a.azureCredentials(region)
	if err != nil {
		return nil, err
	}
	engine := tts.NewAzureEngine(func() (tts.AzureCredentials, error) { return credentials, nil }, nil)
	voices, err := engine.ListVoices(ctx, language)
	if err != nil {
		return nil, err
	}
	out := make([]onlineTTSVoiceInfo, 0, len(voices))
	for _, voice := range voices {
		if strings.TrimSpace(voice.ShortName) == "" || strings.TrimSpace(voice.Locale) == "" {
			continue
		}
		display := strings.TrimSpace(voice.LocalName)
		if display == "" {
			display = strings.TrimSpace(voice.DisplayName)
		}
		if display == "" {
			display = voice.ShortName
		}
		quality := "neural"
		if strings.TrimSpace(voice.VoiceType) != "" && !strings.Contains(strings.ToLower(voice.VoiceType), "neural") {
			quality = strings.ToLower(strings.TrimSpace(voice.VoiceType))
		}
		id := "azure:" + credentials.Region + ":" + voice.ShortName
		row := store.TTSVoice{
			ID: id, Engine: "azure", Language: voice.Locale, VoiceFamily: voice.ShortName,
			Quality: quality, DisplayName: display, ModelPath: "online://azure/" + voice.ShortName,
			ConfigPath: "online://azure-region/" + credentials.Region,
			License:    "Microsoft Azure AI Services terms", SourceURL: azureTTSDocsURL,
			Available: true,
		}
		if err := a.Store.UpsertTTSVoice(row); err != nil {
			return nil, err
		}
		out = append(out, onlineTTSVoiceInfo{
			ID: id, Engine: "azure", Language: voice.Locale, VoiceFamily: voice.ShortName,
			DisplayName: display, Quality: quality, Gender: voice.Gender, Styles: voice.StyleList,
			License: row.License, SourceURL: row.SourceURL, Installed: true, Available: true,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName)
	})
	return out, nil
}

func (a *API) listAndSyncGoogleTranslateVoices(language string) ([]onlineTTSVoiceInfo, error) {
	out := make([]onlineTTSVoiceInfo, 0, len(tts.GoogleTranslateLanguages))
	for _, lang := range tts.GoogleTranslateLanguages {
		if language != "" && !strings.EqualFold(language, lang.Locale) {
			continue
		}
		id := "google-translate:" + lang.Code + ":" + lang.Locale
		row := store.TTSVoice{
			ID: id, Engine: "google-translate", Language: lang.Locale, VoiceFamily: "google-default",
			Quality: "classic", DisplayName: "Google Translate · " + lang.DisplayName,
			ModelPath: "online://google-translate/" + lang.Code,
			License:   "Google Terms of Service; unofficial Translate TTS endpoint",
			SourceURL: googleTranslateServiceURL, Available: true,
		}
		if err := a.Store.UpsertTTSVoice(row); err != nil {
			return nil, err
		}
		out = append(out, onlineTTSVoiceInfo{
			ID: id, Engine: row.Engine, Language: row.Language, VoiceFamily: row.VoiceFamily,
			DisplayName: row.DisplayName, Quality: row.Quality, License: row.License,
			SourceURL: row.SourceURL, Installed: true, Available: true, Experimental: true,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName)
	})
	return out, nil
}

func (a *API) listAndSyncGoogleCloudVoices(ctx context.Context, language string) ([]onlineTTSVoiceInfo, error) {
	credentials, err := a.googleCloudCredentials()
	if err != nil {
		return nil, err
	}
	engine := tts.NewGoogleCloudEngine(func() (tts.GoogleCloudServiceAccount, error) { return credentials, nil }, nil)
	voices, err := engine.ListVoices(ctx, language)
	if err != nil {
		return nil, err
	}
	out := make([]onlineTTSVoiceInfo, 0, len(voices))
	for _, voice := range voices {
		name := strings.TrimSpace(voice.Name)
		if name == "" {
			continue
		}
		for _, locale := range voice.LanguageCodes {
			locale = strings.TrimSpace(locale)
			if locale == "" || (language != "" && !strings.EqualFold(locale, language)) {
				continue
			}
			id := "google-cloud:" + credentials.ProjectID + ":" + locale + ":" + name
			quality := tts.GoogleCloudVoiceQuality(name)
			row := store.TTSVoice{
				ID: id, Engine: "google-cloud", Language: locale, VoiceFamily: name,
				Quality: quality, DisplayName: name, ModelPath: "online://google-cloud/" + name,
				ConfigPath: "online://google-cloud-project/" + credentials.ProjectID,
				License:    "Google Cloud Platform / Cloud Text-to-Speech terms",
				SourceURL:  googleCloudTTSDocsURL, Available: true,
			}
			if err := a.Store.UpsertTTSVoice(row); err != nil {
				return nil, err
			}
			out = append(out, onlineTTSVoiceInfo{
				ID: id, Engine: row.Engine, Language: locale, VoiceFamily: name, DisplayName: name,
				Quality: quality, Gender: voice.SSMLGender, License: row.License,
				SourceURL: row.SourceURL, Installed: true, Available: true,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName)
	})
	return out, nil
}

func (a *API) registerTTSOnlineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/tts/online/providers", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		_, azureConfigured, err := a.Store.LoadTTSProviderAPIKey("azure")
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		googleRaw, googleConfigured, err := a.Store.LoadTTSProviderServiceAccount("google-cloud")
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		googleProject := ""
		if googleConfigured {
			if account, parseErr := tts.ParseGoogleCloudServiceAccount(googleRaw); parseErr == nil {
				googleProject = account.ProjectID
			} else {
				googleConfigured = false
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"providers": []map[string]any{
			{
				"id": "azure", "display_name": "Microsoft Azure Speech", "configured": azureConfigured,
				"region": settings.TTS.ProviderRegion, "official": true, "source_url": azureTTSDocsURL,
			},
			{
				"id": "google-translate", "display_name": "Google Translate Classic", "configured": true,
				"experimental": true, "official": false, "requires_credentials": false,
				"source_url": googleTranslateServiceURL,
			},
			{
				"id": "google-cloud", "display_name": "Google Cloud Text-to-Speech", "configured": googleConfigured,
				"project_id": googleProject, "official": true, "requires_credentials": true,
				"source_url": googleCloudTTSDocsURL, "pricing_url": googleCloudTTSPricingURL,
			},
		}})
	})

	mux.HandleFunc("PUT /api/admin/tts/online/azure", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		if !a.requireAdminProtected(w, r) {
			return
		}
		var input struct {
			Region string  `json:"region"`
			APIKey *string `json:"api_key"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		region, err := tts.NormalizeAzureRegion(input.Region)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		settings.TTS.ProviderRegion = region
		settings = store.NormalizeBoxSettings(settings)
		if err := store.ValidateBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if input.APIKey != nil {
			if err := a.Store.SaveTTSProviderAPIKey("azure", *input.APIKey); err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
		}
		_, configured, _ := a.Store.LoadTTSProviderAPIKey("azure")
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true, "configured": configured, "region": region})
	})

	mux.HandleFunc("PUT /api/admin/tts/online/google-cloud", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		if !a.requireAdminProtected(w, r) {
			return
		}
		var input struct {
			ServiceAccountJSON string `json:"service_account_json"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if len(input.ServiceAccountJSON) > 64*1024 {
			problem(w, http.StatusBadRequest, errors.New("Google Cloud service-account JSON is too large"))
			return
		}
		account, err := tts.ParseGoogleCloudServiceAccount(input.ServiceAccountJSON)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.SaveTTSProviderServiceAccount("google-cloud", input.ServiceAccountJSON); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true, "configured": true, "project_id": account.ProjectID})
	})

	mux.HandleFunc("DELETE /api/admin/tts/online/google-cloud", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		if !a.requireAdminProtected(w, r) {
			return
		}
		if err := a.Store.SaveTTSProviderServiceAccount("google-cloud", ""); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"configured": false})
	})

	mux.HandleFunc("GET /api/admin/tts/online/voices", func(w http.ResponseWriter, r *http.Request) {
		provider := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
		language := strings.TrimSpace(r.URL.Query().Get("language"))
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		var (
			voices []onlineTTSVoiceInfo
			err    error
		)
		switch provider {
		case "azure":
			voices, err = a.listAndSyncAzureVoices(ctx, r.URL.Query().Get("region"), language)
		case "google-translate":
			voices, err = a.listAndSyncGoogleTranslateVoices(language)
		case "google-cloud":
			voices, err = a.listAndSyncGoogleCloudVoices(ctx, language)
		default:
			problem(w, http.StatusBadRequest, errors.New("unsupported online TTS provider"))
			return
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"voices": voices})
	})
}
