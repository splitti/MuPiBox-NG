package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"mupibox/internal/store"
)

const (
	azureTTSEngineVersion = "rest-v1"
	maxAzureAudioBytes    = 32 << 20
)

var azureRegionPattern = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)

type AzureCredentials struct {
	Region string
	APIKey string
}

type AzureCredentialsLoader func() (AzureCredentials, error)

type AzureVoice struct {
	ShortName   string   `json:"ShortName"`
	Locale      string   `json:"Locale"`
	LocalName   string   `json:"LocalName"`
	DisplayName string   `json:"DisplayName"`
	Gender      string   `json:"Gender"`
	VoiceType   string   `json:"VoiceType"`
	StyleList   []string `json:"StyleList"`
}

type AzureEngine struct {
	loadCredentials AzureCredentialsLoader
	client          *http.Client
}

func NewAzureEngine(loader AzureCredentialsLoader, client *http.Client) *AzureEngine {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &AzureEngine{loadCredentials: loader, client: client}
}

func (a *AzureEngine) Name() string    { return "azure" }
func (a *AzureEngine) Version() string { return azureTTSEngineVersion }

func NormalizeAzureRegion(region string) (string, error) {
	region = strings.ToLower(strings.TrimSpace(region))
	if !azureRegionPattern.MatchString(region) {
		return "", errors.New("Azure Speech region is invalid")
	}
	return region, nil
}

func validateAzureCredentials(c AzureCredentials) (AzureCredentials, error) {
	region, err := NormalizeAzureRegion(c.Region)
	if err != nil {
		return AzureCredentials{}, err
	}
	c.Region = region
	c.APIKey = strings.TrimSpace(c.APIKey)
	if c.APIKey == "" {
		return AzureCredentials{}, errors.New("Azure Speech API key is not configured")
	}
	return c, nil
}

func azureBaseURL(region string) string {
	return "https://" + region + ".tts.speech.microsoft.com"
}

func azureVoiceName(v store.TTSVoice) (string, error) {
	if strings.TrimSpace(v.Engine) != "azure" {
		return "", fmt.Errorf("voice %q is not an Azure voice", v.ID)
	}
	if name := strings.TrimPrefix(strings.TrimSpace(v.ModelPath), "online://azure/"); name != v.ModelPath && name != "" {
		return name, nil
	}
	return "", fmt.Errorf("Azure voice %q has no provider voice name", v.ID)
}

// AzureVoiceRegion returns the immutable Azure region attached to a synced
// provider voice. Binding region to the voice row prevents a later Admin
// region edit from changing where an already-active cache generation renders.
func AzureVoiceRegion(v store.TTSVoice) (string, error) {
	if strings.TrimSpace(v.Engine) != "azure" {
		return "", fmt.Errorf("voice %q is not an Azure voice", v.ID)
	}
	region := strings.TrimPrefix(strings.TrimSpace(v.ConfigPath), "online://azure-region/")
	if region == v.ConfigPath || region == "" {
		return "", fmt.Errorf("Azure voice %q has no provider region", v.ID)
	}
	return NormalizeAzureRegion(region)
}

func escapeXMLText(value string) (string, error) {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(value)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func (a *AzureEngine) credentials() (AzureCredentials, error) {
	if a == nil || a.loadCredentials == nil {
		return AzureCredentials{}, errors.New("Azure Speech credentials are unavailable")
	}
	c, err := a.loadCredentials()
	if err != nil {
		return AzureCredentials{}, err
	}
	return validateAzureCredentials(c)
}

func (a *AzureEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text string, outPath string, _ int) error {
	creds, err := a.credentials()
	if err != nil {
		return err
	}
	region, err := AzureVoiceRegion(voice)
	if err != nil {
		return err
	}
	creds.Region = region
	voiceName, err := azureVoiceName(voice)
	if err != nil {
		return err
	}
	spoken, err := escapeXMLText(text)
	if err != nil {
		return err
	}
	voiceAttr, err := escapeXMLText(voiceName)
	if err != nil {
		return err
	}
	langAttr, err := escapeXMLText(voice.Language)
	if err != nil {
		return err
	}
	ssml := "<speak version='1.0' xml:lang='" + langAttr + "'><voice name='" + voiceAttr + "'>" + spoken + "</voice></speak>"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, azureBaseURL(creds.Region)+"/cognitiveservices/v1", strings.NewReader(ssml))
	if err != nil {
		return err
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", creds.APIKey)
	req.Header.Set("Content-Type", "application/ssml+xml")
	req.Header.Set("X-Microsoft-OutputFormat", "riff-24khz-16bit-mono-pcm")
	req.Header.Set("User-Agent", "MuPiBox-NG")
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("Azure Speech synthesis: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("Azure Speech synthesis: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if resp.ContentLength > maxAzureAudioBytes {
		return errors.New("Azure Speech response is unexpectedly large")
	}
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(outPath)
		}
	}()
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxAzureAudioBytes+1))
	if err != nil {
		return fmt.Errorf("write Azure Speech audio: %w", err)
	}
	if n == 0 || n > maxAzureAudioBytes {
		return errors.New("Azure Speech returned invalid audio size")
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func (a *AzureEngine) ListVoices(ctx context.Context, language string) ([]AzureVoice, error) {
	creds, err := a.credentials()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, azureBaseURL(creds.Region)+"/cognitiveservices/voices/list", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", creds.APIKey)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Azure Speech voice list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("Azure Speech voice list: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var voices []AzureVoice
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&voices); err != nil {
		return nil, fmt.Errorf("decode Azure Speech voices: %w", err)
	}
	language = strings.TrimSpace(language)
	if language == "" {
		return voices, nil
	}
	filtered := make([]AzureVoice, 0, len(voices))
	for _, voice := range voices {
		if strings.EqualFold(voice.Locale, language) {
			filtered = append(filtered, voice)
		}
	}
	return filtered, nil
}
