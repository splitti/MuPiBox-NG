package tts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"mupibox/internal/store"
)

const (
	googleTranslateEngineVersion = "translate-tts-v1"
	googleTranslateMaxChunkRunes = 180
	googleTranslateMaxAudioBytes = 16 << 20
)

type GoogleTranslateLanguage struct {
	Locale      string
	Code        string
	DisplayName string
}

var GoogleTranslateLanguages = []GoogleTranslateLanguage{
	{Locale: "de-DE", Code: "de", DisplayName: "Deutsch"},
	{Locale: "en-US", Code: "en", DisplayName: "English"},
	{Locale: "fr-FR", Code: "fr", DisplayName: "Français"},
	{Locale: "es-ES", Code: "es", DisplayName: "Español"},
	{Locale: "it-IT", Code: "it", DisplayName: "Italiano"},
	{Locale: "nl-NL", Code: "nl", DisplayName: "Nederlands"},
	{Locale: "da-DK", Code: "da", DisplayName: "Dansk"},
	{Locale: "sv-SE", Code: "sv", DisplayName: "Svenska"},
	{Locale: "nb-NO", Code: "no", DisplayName: "Norsk"},
	{Locale: "fi-FI", Code: "fi", DisplayName: "Suomi"},
	{Locale: "pl-PL", Code: "pl", DisplayName: "Polski"},
	{Locale: "cs-CZ", Code: "cs", DisplayName: "Čeština"},
	{Locale: "tr-TR", Code: "tr", DisplayName: "Türkçe"},
	{Locale: "pt-PT", Code: "pt", DisplayName: "Português"},
	{Locale: "el-GR", Code: "el", DisplayName: "Ελληνικά"},
	{Locale: "ru-RU", Code: "ru", DisplayName: "Русский"},
	{Locale: "uk-UA", Code: "uk", DisplayName: "Українська"},
	{Locale: "ar-SA", Code: "ar", DisplayName: "العربية"},
	{Locale: "zh-CN", Code: "zh", DisplayName: "中文"},
	{Locale: "hi-IN", Code: "hi", DisplayName: "हिन्दी"},
	{Locale: "ja-JP", Code: "ja", DisplayName: "日本語"},
}

type mp3ToWAVConverter func(ctx context.Context, mp3 []byte, outPath string) error

type GoogleTranslateEngine struct {
	client  *http.Client
	convert mp3ToWAVConverter
}

func NewGoogleTranslateEngine(client *http.Client) *GoogleTranslateEngine {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &GoogleTranslateEngine{client: client, convert: ffmpegMP3ToWAV}
}

func (g *GoogleTranslateEngine) Name() string    { return "google-translate" }
func (g *GoogleTranslateEngine) Version() string { return googleTranslateEngineVersion }

func GoogleTranslateCode(v store.TTSVoice) (string, error) {
	if strings.TrimSpace(v.Engine) != "google-translate" {
		return "", fmt.Errorf("voice %q is not a Google Translate voice", v.ID)
	}
	code := strings.TrimPrefix(strings.TrimSpace(v.ModelPath), "online://google-translate/")
	if code == v.ModelPath || code == "" {
		return "", fmt.Errorf("Google Translate voice %q has no language code", v.ID)
	}
	return code, nil
}

func splitGoogleTranslateText(text string) []string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return nil
	}
	runes := []rune(text)
	var out []string
	for len(runes) > googleTranslateMaxChunkRunes {
		cut := googleTranslateMaxChunkRunes
		for cut > googleTranslateMaxChunkRunes/2 && !strings.ContainsRune(" .,;:!?-–—", runes[cut-1]) {
			cut--
		}
		if cut <= googleTranslateMaxChunkRunes/2 {
			cut = googleTranslateMaxChunkRunes
		}
		out = append(out, strings.TrimSpace(string(runes[:cut])))
		runes = []rune(strings.TrimSpace(string(runes[cut:])))
	}
	if len(runes) > 0 {
		out = append(out, strings.TrimSpace(string(runes)))
	}
	return out
}

func (g *GoogleTranslateEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text string, outPath string, _ int) error {
	code, err := GoogleTranslateCode(voice)
	if err != nil {
		return err
	}
	chunks := splitGoogleTranslateText(text)
	if len(chunks) == 0 {
		return errors.New("text is required")
	}
	var joined bytes.Buffer
	for _, chunk := range chunks {
		params := url.Values{"ie": {"UTF-8"}, "q": {chunk}, "tl": {code}, "client": {"tw-ob"}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://translate.google.com/translate_tts?"+params.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "MuPiBox-NG")
		resp, err := g.client.Do(req)
		if err != nil {
			return fmt.Errorf("Google Translate TTS: %w", err)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			resp.Body.Close()
			return fmt.Errorf("Google Translate TTS: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		part, err := io.ReadAll(io.LimitReader(resp.Body, googleTranslateMaxAudioBytes-int64(joined.Len())+1))
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("read Google Translate TTS audio: %w", err)
		}
		if len(part) == 0 {
			return errors.New("Google Translate TTS returned empty audio")
		}
		if joined.Len()+len(part) > googleTranslateMaxAudioBytes {
			return errors.New("Google Translate TTS response is unexpectedly large")
		}
		joined.Write(part)
	}
	if g.convert == nil {
		return errors.New("Google Translate audio converter is unavailable")
	}
	return g.convert(ctx, joined.Bytes(), outPath)
}

func ffmpegMP3ToWAV(ctx context.Context, mp3 []byte, outPath string) error {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("ffmpeg is required for Google Translate TTS")
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-y", "-hide_banner", "-loglevel", "error", "-f", "mp3", "-i", "pipe:0", "-ac", "1", "-ar", "24000", "-f", "wav", outPath)
	cmd.Stdin = bytes.NewReader(mp3)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(outPath)
		return fmt.Errorf("convert Google Translate audio: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	info, err := os.Stat(outPath)
	if err != nil || info.Size() == 0 {
		_ = os.Remove(outPath)
		return errors.New("Google Translate TTS conversion produced no audio")
	}
	return nil
}
