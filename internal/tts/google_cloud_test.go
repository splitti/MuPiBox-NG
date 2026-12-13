package tts

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func testGoogleCloudServiceAccount(t *testing.T) GoogleCloudServiceAccount {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return GoogleCloudServiceAccount{
		Type: "service_account", ProjectID: "mupibox-test-123", PrivateKeyID: "key-id",
		PrivateKey:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		ClientEmail: "mupibox@mupibox-test-123.iam.gserviceaccount.com",
	}
}

func TestParseGoogleCloudServiceAccount(t *testing.T) {
	account := testGoogleCloudServiceAccount(t)
	raw, _ := json.Marshal(account)
	parsed, err := ParseGoogleCloudServiceAccount(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ProjectID != account.ProjectID || parsed.ClientEmail != account.ClientEmail {
		t.Fatalf("unexpected parsed account: %#v", parsed)
	}
	var bad map[string]any
	_ = json.Unmarshal(raw, &bad)
	bad["project_id"] = "https://evil.invalid"
	badRaw, _ := json.Marshal(bad)
	if _, err := ParseGoogleCloudServiceAccount(string(badRaw)); err == nil {
		t.Fatal("invalid project_id accepted")
	}
}

func TestGoogleCloudVoiceListAndSynthesis(t *testing.T) {
	account := testGoogleCloudServiceAccount(t)
	tokenCalls := 0
	voiceCalls := 0
	synthCalls := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.String() == googleCloudTokenURL:
			tokenCalls++
			body, _ := io.ReadAll(r.Body)
			values, _ := url.ParseQuery(string(body))
			if values.Get("grant_type") == "" || values.Get("assertion") == "" {
				t.Fatalf("OAuth form incomplete: %s", body)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"access_token":"token-123","expires_in":3600,"token_type":"Bearer"}`))}, nil
		case r.URL.Path == "/v1/voices":
			voiceCalls++
			if r.Header.Get("Authorization") != "Bearer token-123" || r.Header.Get("x-goog-user-project") != account.ProjectID {
				t.Fatalf("voice list auth headers missing: %#v", r.Header)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"voices":[{"languageCodes":["de-DE"],"name":"de-DE-Neural2-A","ssmlGender":"FEMALE","naturalSampleRateHertz":24000}]}`))}, nil
		case r.URL.Path == "/v1/text:synthesize":
			synthCalls++
			if r.Header.Get("Authorization") != "Bearer token-123" {
				t.Fatalf("synthesis auth missing: %#v", r.Header)
			}
			audio := base64.StdEncoding.EncodeToString([]byte("RIFF-google-cloud"))
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"audioContent":"` + audio + `"}`))}, nil
		default:
			t.Fatalf("unexpected request: %s", r.URL.String())
			return nil, nil
		}
	})}
	engine := NewGoogleCloudEngine(func() (GoogleCloudServiceAccount, error) { return account, nil }, client)
	voices, err := engine.ListVoices(context.Background(), "de-DE")
	if err != nil {
		t.Fatal(err)
	}
	if len(voices) != 1 || voices[0].Name != "de-DE-Neural2-A" || GoogleCloudVoiceQuality(voices[0].Name) != "neural2" {
		t.Fatalf("unexpected voices: %#v", voices)
	}
	voice := store.TTSVoice{
		ID: "google-cloud:mupibox-test-123:de-DE:de-DE-Neural2-A", Engine: "google-cloud", Language: "de-DE",
		ModelPath: "online://google-cloud/de-DE-Neural2-A", ConfigPath: "online://google-cloud-project/mupibox-test-123",
	}
	out := t.TempDir() + "/voice.wav"
	if err := engine.Synthesize(context.Background(), voice, "Hallo MuPiBox", out, 30); err != nil {
		t.Fatal(err)
	}
	if tokenCalls != 1 || voiceCalls != 1 || synthCalls != 1 {
		t.Fatalf("unexpected request counts token=%d voices=%d synth=%d", tokenCalls, voiceCalls, synthCalls)
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "RIFF-google-cloud" {
		t.Fatalf("unexpected synthesized file: %q err=%v", got, err)
	}
}
