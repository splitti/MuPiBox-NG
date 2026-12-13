package tts

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestSplitGoogleTranslateTextKeepsChunksBounded(t *testing.T) {
	text := strings.Repeat("Ein langer Satz mit MuPiBox und Sprache. ", 20)
	chunks := splitGoogleTranslateText(text)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for _, chunk := range chunks {
		if got := len([]rune(chunk)); got > googleTranslateMaxChunkRunes {
			t.Fatalf("chunk too long: %d runes", got)
		}
		if strings.TrimSpace(chunk) == "" {
			t.Fatal("empty chunk")
		}
	}
}

func TestGoogleTranslateSynthesizeUsesClassicEndpointAndConverts(t *testing.T) {
	var requests int
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "translate.google.com" || r.URL.Path != "/translate_tts" {
			t.Fatalf("unexpected URL: %s", r.URL.String())
		}
		if got := r.URL.Query().Get("tl"); got != "de" {
			t.Fatalf("unexpected language code: %q", got)
		}
		if got := r.URL.Query().Get("client"); got != "tw-ob" {
			t.Fatalf("unexpected client: %q", got)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("fake-mp3"))}, nil
	})}
	engine := NewGoogleTranslateEngine(client)
	var converted []byte
	engine.convert = func(_ context.Context, mp3 []byte, out string) error {
		converted = append([]byte(nil), mp3...)
		return os.WriteFile(out, []byte("RIFF-test"), 0600)
	}
	out := t.TempDir() + "/out.wav"
	voice := store.TTSVoice{
		ID: "google-translate:de:de-DE", Engine: "google-translate", Language: "de-DE",
		ModelPath: "online://google-translate/de",
	}
	if err := engine.Synthesize(context.Background(), voice, "Hallo MuPiBox", out, 30); err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("expected one request, got %d", requests)
	}
	if !bytes.Equal(converted, []byte("fake-mp3")) {
		t.Fatalf("unexpected MP3 payload: %q", converted)
	}
	if info, err := os.Stat(out); err != nil || info.Size() == 0 {
		t.Fatalf("converted WAV missing: info=%v err=%v", info, err)
	}
}
