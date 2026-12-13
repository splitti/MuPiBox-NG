package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mupibox/internal/tts"
	"mupibox/internal/tts/manifest"
)

const (
	defaultTTSVoicesDir    = "/usr/local/share/mupibox-ng/voices"
	maxTTSPreviewBytes     = 2 << 20
	ttsPreviewHTTPTimeout  = 20 * time.Second
	maxTTSPreviewRedirects = 8
)

func (a *API) ttsVoicesDir() string {
	if strings.TrimSpace(a.TTSVoicesDir) != "" {
		return a.TTSVoicesDir
	}
	return defaultTTSVoicesDir
}

func ttsCatalogVoice(id string) (manifest.Voice, error) {
	voices, err := manifest.Load()
	if err != nil {
		return manifest.Voice{}, err
	}
	voice, ok := manifest.FindSelectable(voices, id)
	if !ok {
		return manifest.Voice{}, fmt.Errorf("unknown or unavailable TTS voice %q", id)
	}
	return voice, nil
}

func validTTSPreviewHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "huggingface.co" || strings.HasSuffix(host, ".huggingface.co") ||
		host == "hf.co" || strings.HasSuffix(host, ".hf.co")
}

func validateTTSPreviewURL(raw string, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return errors.New("invalid TTS preview URL")
	}
	if allowInsecure {
		if u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("invalid TTS preview URL scheme")
		}
		return nil
	}
	if u.Scheme != "https" || !validTTSPreviewHost(u.Hostname()) {
		return errors.New("untrusted TTS preview URL")
	}
	return nil
}

func (a *API) ttsPreviewClient() *http.Client {
	if a.TTSPreviewHTTP != nil {
		return a.TTSPreviewHTTP
	}
	return &http.Client{
		Timeout: ttsPreviewHTTPTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxTTSPreviewRedirects {
				return errors.New("too many TTS preview redirects")
			}
			if req.URL.Scheme != "https" || !validTTSPreviewHost(req.URL.Hostname()) {
				return fmt.Errorf("refusing TTS preview redirect to %s", req.URL.Redacted())
			}
			return nil
		},
	}
}

func (a *API) downloadTTSPreview(ctx context.Context, rawURL string) (string, func(), error) {
	if err := validateTTSPreviewURL(rawURL, a.AllowInsecureTTSPreviewURLs); err != nil {
		return "", func() {}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", func() {}, err
	}
	resp, err := a.ttsPreviewClient().Do(req)
	if err != nil {
		return "", func() {}, fmt.Errorf("download TTS preview: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", func() {}, fmt.Errorf("download TTS preview: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxTTSPreviewBytes {
		return "", func() {}, errors.New("TTS preview is unexpectedly large")
	}
	f, err := os.CreateTemp("", "mupibox-tts-preview-*.mp3")
	if err != nil {
		return "", func() {}, err
	}
	path := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(path)
	}
	written, err := io.Copy(f, io.LimitReader(resp.Body, maxTTSPreviewBytes+1))
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	if written == 0 || written > maxTTSPreviewBytes {
		cleanup()
		return "", func() {}, errors.New("invalid TTS preview size")
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return path, cleanup, nil
}

func previewTextForLanguage(language string) string {
	if text := (tts.StaticSystemTexts{}).ForLanguage(language)["welcome"]; text != "" {
		return text
	}
	return "MuPiBox"
}

func (a *API) playTTSVoicePreview(ctx context.Context, voice manifest.Voice) error {
	// Installed voices are tested with the actual local model and MuPiBox's
	// canonical welcome phrase. This also proves that Piper can load them.
	if a.Store != nil && a.CurrentTTSManager() != nil {
		if row, ok, err := a.Store.GetTTSVoice(voice.ID()); err == nil && ok && row.Available {
			path, cleanup, err := a.CurrentTTSManager().RenderTestClip(ctx, row, previewTextForLanguage(voice.Language))
			if err == nil {
				if err = a.playTestClip(path, cleanup); err == nil {
					return nil
				}
				cleanup()
			}
		}
	}
	if strings.TrimSpace(voice.SampleURL) == "" {
		return errors.New("preview sample is unavailable until this voice is installed")
	}
	path, cleanup, err := a.downloadTTSPreview(ctx, voice.SampleURL)
	if err != nil {
		return err
	}
	if err := a.playTestClip(path, cleanup); err != nil {
		cleanup()
		return err
	}
	return nil
}
