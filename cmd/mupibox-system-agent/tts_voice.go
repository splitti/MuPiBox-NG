package main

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

	"mupibox/internal/tts/manifest"
)

const (
	ttsVoicesDir       = "/usr/local/share/mupibox-ng/voices"
	maxTTSModelBytes   = 256 << 20
	maxTTSConfigBytes  = 2 << 20
	maxTTSRedirects    = 8
	ttsDownloadTimeout = 8 * time.Minute
)

func validTTSDownloadHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "huggingface.co" || strings.HasSuffix(host, ".huggingface.co") ||
		host == "hf.co" || strings.HasSuffix(host, ".hf.co")
}

func validateTTSDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return errors.New("invalid TTS download URL")
	}
	if !validTTSDownloadHost(u.Hostname()) {
		return fmt.Errorf("untrusted TTS download host %q", u.Hostname())
	}
	return nil
}

func ttsDownloadClient() *http.Client {
	return &http.Client{
		Timeout: ttsDownloadTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxTTSRedirects {
				return errors.New("too many TTS download redirects")
			}
			if req.URL.Scheme != "https" || !validTTSDownloadHost(req.URL.Hostname()) {
				return fmt.Errorf("refusing TTS redirect to %s", req.URL.Redacted())
			}
			return nil
		},
	}
}

func downloadTTSFile(ctx context.Context, rawURL, dir, pattern string, maxBytes int64) (string, error) {
	if err := validateTTSDownloadURL(rawURL); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := ttsDownloadClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("download TTS file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("download TTS file: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return "", fmt.Errorf("TTS file exceeds %d bytes", maxBytes)
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	written, err := io.Copy(tmp, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", fmt.Errorf("write TTS file: %w", err)
	}
	if written == 0 {
		return "", errors.New("downloaded TTS file is empty")
	}
	if written > maxBytes {
		return "", fmt.Errorf("TTS file exceeds %d bytes", maxBytes)
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		return "", err
	}
	ok = true
	return tmpPath, nil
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

func regularNonEmpty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

type ttsDownloadFunc func(context.Context, string, string, string, int64) (string, error)

func installTTSVoice(ctx context.Context, id string) (bool, error) {
	return installTTSVoiceAt(ctx, id, ttsVoicesDir, downloadTTSFile)
}

func installTTSVoiceAt(ctx context.Context, id, voicesDir string, download ttsDownloadFunc) (bool, error) {
	voice, err := ttsCatalogVoice(id)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(voicesDir, 0755); err != nil {
		return false, fmt.Errorf("create TTS voices directory: %w", err)
	}
	modelPath := manifest.ModelPath(voicesDir, voice)
	configPath := manifest.ConfigPath(voicesDir, voice)
	if regularNonEmpty(modelPath) && regularNonEmpty(configPath) {
		return false, nil
	}
	modelTmp, err := download(ctx, voice.ModelURL, voicesDir, "."+voice.ModelID()+".model-*", maxTTSModelBytes)
	if err != nil {
		return false, err
	}
	defer os.Remove(modelTmp)
	configTmp, err := download(ctx, voice.ConfigURL, voicesDir, "."+voice.ModelID()+".config-*", maxTTSConfigBytes)
	if err != nil {
		return false, err
	}
	defer os.Remove(configTmp)
	if err := os.Rename(configTmp, configPath); err != nil {
		return false, fmt.Errorf("activate TTS voice config: %w", err)
	}
	if err := os.Rename(modelTmp, modelPath); err != nil {
		_ = os.Remove(configPath)
		return false, fmt.Errorf("activate TTS voice model: %w", err)
	}
	return true, nil
}

func removeTTSVoice(id string) (bool, error) {
	return removeTTSVoiceAt(id, ttsVoicesDir)
}

func removeTTSVoiceAt(id, voicesDir string) (bool, error) {
	voice, err := ttsCatalogVoice(id)
	if err != nil {
		return false, err
	}
	if voice.Tier != manifest.TierOptional {
		return false, errors.New("mandatory TTS voices cannot be removed")
	}
	voices, err := manifest.Load()
	if err != nil {
		return false, err
	}
	if manifest.ModelRequiredByMandatory(voices, voice) {
		return false, errors.New("TTS model is shared with a mandatory voice and cannot be removed")
	}
	changed := false
	for _, path := range []string{manifest.ModelPath(voicesDir, voice), manifest.ConfigPath(voicesDir, voice)} {
		if err := os.Remove(path); err == nil {
			changed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return changed, err
		}
	}
	return changed, nil
}
