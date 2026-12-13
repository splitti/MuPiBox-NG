package tts

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"mupibox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAzureSynthesizeUsesVoiceBoundRegionAndEscapesSSML(t *testing.T) {
	var gotHost, gotKey, gotBody string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotHost = r.URL.Host
		gotKey = r.Header.Get("Ocp-Apim-Subscription-Key")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(bytes.NewReader([]byte("RIFF-test-wave"))),
		}, nil
	})}
	engine := NewAzureEngine(func() (AzureCredentials, error) {
		return AzureCredentials{Region: "northeurope", APIKey: "secret-key"}, nil
	}, client)
	out := t.TempDir() + "/test.wav"
	voice := store.TTSVoice{
		ID: "azure:westeurope:de-DE-KatjaNeural", Engine: "azure", Language: "de-DE",
		ModelPath: "online://azure/de-DE-KatjaNeural", ConfigPath: "online://azure-region/westeurope",
	}
	if err := engine.Synthesize(context.Background(), voice, "Tom & <MuPiBox>", out, 30); err != nil {
		t.Fatal(err)
	}
	if gotHost != "westeurope.tts.speech.microsoft.com" {
		t.Fatalf("voice-bound region not used: host=%q", gotHost)
	}
	if gotKey != "secret-key" {
		t.Fatalf("subscription key header mismatch: %q", gotKey)
	}
	if !strings.Contains(gotBody, "Tom &amp; &lt;MuPiBox&gt;") || !strings.Contains(gotBody, "de-DE-KatjaNeural") {
		t.Fatalf("unexpected SSML body: %s", gotBody)
	}
}

func TestAzureListVoicesFiltersLocale(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "westeurope.tts.speech.microsoft.com" {
			t.Fatalf("unexpected host: %s", r.URL.Host)
		}
		body := `[
			{"ShortName":"de-DE-KatjaNeural","Locale":"de-DE","LocalName":"Katja","Gender":"Female","VoiceType":"Neural"},
			{"ShortName":"en-US-JennyNeural","Locale":"en-US","LocalName":"Jenny","Gender":"Female","VoiceType":"Neural"}
		]`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	engine := NewAzureEngine(func() (AzureCredentials, error) {
		return AzureCredentials{Region: "westeurope", APIKey: "key"}, nil
	}, client)
	voices, err := engine.ListVoices(context.Background(), "de-DE")
	if err != nil {
		t.Fatal(err)
	}
	if len(voices) != 1 || voices[0].ShortName != "de-DE-KatjaNeural" {
		t.Fatalf("unexpected voices: %#v", voices)
	}
}

func TestNormalizeAzureRegionRejectsHostInjection(t *testing.T) {
	for _, value := range []string{"", "https://westeurope", "westeurope.example.com", "west/europe", "west_europe"} {
		if _, err := NormalizeAzureRegion(value); err == nil {
			t.Fatalf("expected invalid region %q to be rejected", value)
		}
	}
	if got, err := NormalizeAzureRegion(" WestEurope "); err != nil || got != "westeurope" {
		t.Fatalf("valid region normalization failed: got=%q err=%v", got, err)
	}
}
