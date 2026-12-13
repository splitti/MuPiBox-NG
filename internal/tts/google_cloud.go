package tts

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

const (
	googleCloudEngineVersion = "rest-v1"
	googleCloudTokenURL      = "https://oauth2.googleapis.com/token"
	googleCloudAPIBase       = "https://texttospeech.googleapis.com/v1"
	googleCloudScope         = "https://www.googleapis.com/auth/cloud-platform"
	maxGoogleCloudAudioBytes = 32 << 20
)

var googleCloudProjectPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

type GoogleCloudServiceAccount struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
}

type GoogleCloudCredentialsLoader func() (GoogleCloudServiceAccount, error)

type GoogleCloudVoice struct {
	LanguageCodes          []string `json:"languageCodes"`
	Name                   string   `json:"name"`
	SSMLGender             string   `json:"ssmlGender"`
	NaturalSampleRateHertz int      `json:"naturalSampleRateHertz"`
}

type googleCloudTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
	TokenType   string `json:"token_type"`
}

type GoogleCloudEngine struct {
	loadCredentials GoogleCloudCredentialsLoader
	client          *http.Client

	tokenMu       sync.Mutex
	token         string
	tokenExpires  time.Time
	tokenIdentity string
}

func NewGoogleCloudEngine(loader GoogleCloudCredentialsLoader, client *http.Client) *GoogleCloudEngine {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &GoogleCloudEngine{loadCredentials: loader, client: client}
}

func (g *GoogleCloudEngine) Name() string    { return "google-cloud" }
func (g *GoogleCloudEngine) Version() string { return googleCloudEngineVersion }

func ParseGoogleCloudServiceAccount(raw string) (GoogleCloudServiceAccount, error) {
	var account GoogleCloudServiceAccount
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &account); err != nil {
		return GoogleCloudServiceAccount{}, fmt.Errorf("invalid Google Cloud service-account JSON: %w", err)
	}
	account.Type = strings.TrimSpace(account.Type)
	account.ProjectID = strings.TrimSpace(account.ProjectID)
	account.PrivateKeyID = strings.TrimSpace(account.PrivateKeyID)
	account.PrivateKey = strings.TrimSpace(account.PrivateKey)
	account.ClientEmail = strings.TrimSpace(account.ClientEmail)
	if account.Type != "service_account" {
		return GoogleCloudServiceAccount{}, errors.New("Google Cloud credential must be a service-account JSON file")
	}
	if !googleCloudProjectPattern.MatchString(account.ProjectID) {
		return GoogleCloudServiceAccount{}, errors.New("Google Cloud project_id is invalid")
	}
	if account.ClientEmail == "" || !strings.Contains(account.ClientEmail, "@") {
		return GoogleCloudServiceAccount{}, errors.New("Google Cloud service-account client_email is invalid")
	}
	if _, err := parseGooglePrivateKey(account.PrivateKey); err != nil {
		return GoogleCloudServiceAccount{}, err
	}
	return account, nil
}

func parseGooglePrivateKey(raw string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("Google Cloud service-account private_key is invalid")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("Google Cloud service-account private_key is not RSA")
		}
		return rsaKey, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	return nil, errors.New("Google Cloud service-account private_key could not be parsed")
}

func GoogleCloudVoiceName(v store.TTSVoice) (string, error) {
	if strings.TrimSpace(v.Engine) != "google-cloud" {
		return "", fmt.Errorf("voice %q is not a Google Cloud voice", v.ID)
	}
	name := strings.TrimPrefix(strings.TrimSpace(v.ModelPath), "online://google-cloud/")
	if name == v.ModelPath || name == "" {
		return "", fmt.Errorf("Google Cloud voice %q has no provider voice name", v.ID)
	}
	return name, nil
}

func GoogleCloudVoiceProject(v store.TTSVoice) (string, error) {
	if strings.TrimSpace(v.Engine) != "google-cloud" {
		return "", fmt.Errorf("voice %q is not a Google Cloud voice", v.ID)
	}
	project := strings.TrimPrefix(strings.TrimSpace(v.ConfigPath), "online://google-cloud-project/")
	if project == v.ConfigPath || !googleCloudProjectPattern.MatchString(project) {
		return "", fmt.Errorf("Google Cloud voice %q has no valid project", v.ID)
	}
	return project, nil
}

func googleCloudVoiceQuality(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "chirp3-hd"), strings.Contains(lower, "chirp-3-hd"):
		return "chirp3-hd"
	case strings.Contains(lower, "neural2"):
		return "neural2"
	case strings.Contains(lower, "wavenet"):
		return "wavenet"
	case strings.Contains(lower, "studio"):
		return "studio"
	case strings.Contains(lower, "standard"):
		return "standard"
	default:
		return "neural"
	}
}

func GoogleCloudVoiceQuality(name string) string { return googleCloudVoiceQuality(name) }

func (g *GoogleCloudEngine) credentials() (GoogleCloudServiceAccount, error) {
	if g == nil || g.loadCredentials == nil {
		return GoogleCloudServiceAccount{}, errors.New("Google Cloud TTS credentials are unavailable")
	}
	account, err := g.loadCredentials()
	if err != nil {
		return GoogleCloudServiceAccount{}, err
	}
	// Loaders may already return parsed credentials; re-validate the material
	// without requiring callers to duplicate private-key parsing rules.
	raw, err := json.Marshal(account)
	if err != nil {
		return GoogleCloudServiceAccount{}, err
	}
	return ParseGoogleCloudServiceAccount(string(raw))
}

func base64RawJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func googleCloudJWT(account GoogleCloudServiceAccount, now time.Time) (string, error) {
	header, err := base64RawJSON(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claims, err := base64RawJSON(map[string]any{
		"iss":   account.ClientEmail,
		"scope": googleCloudScope,
		"aud":   googleCloudTokenURL,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	})
	if err != nil {
		return "", err
	}
	unsigned := header + "." + claims
	hash := sha256.Sum256([]byte(unsigned))
	key, err := parseGooglePrivateKey(account.PrivateKey)
	if err != nil {
		return "", err
	}
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (g *GoogleCloudEngine) accessToken(ctx context.Context, account GoogleCloudServiceAccount) (string, error) {
	identity := account.ProjectID + "|" + account.ClientEmail + "|" + account.PrivateKeyID
	g.tokenMu.Lock()
	defer g.tokenMu.Unlock()
	if g.token != "" && g.tokenIdentity == identity && time.Now().Add(2*time.Minute).Before(g.tokenExpires) {
		return g.token, nil
	}
	assertion, err := googleCloudJWT(account, time.Now())
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleCloudTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := g.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Google Cloud OAuth token: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("Google Cloud OAuth token: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var token googleCloudTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&token); err != nil {
		return "", fmt.Errorf("decode Google Cloud OAuth token: %w", err)
	}
	if strings.TrimSpace(token.AccessToken) == "" {
		return "", errors.New("Google Cloud OAuth token response did not include access_token")
	}
	if token.ExpiresIn <= 0 {
		token.ExpiresIn = 3600
	}
	g.token = token.AccessToken
	g.tokenIdentity = identity
	g.tokenExpires = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	return g.token, nil
}

func (g *GoogleCloudEngine) authenticatedRequest(ctx context.Context, method, endpoint string, body io.Reader, account GoogleCloudServiceAccount) (*http.Request, error) {
	token, err := g.accessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("x-goog-user-project", account.ProjectID)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	return req, nil
}

func (g *GoogleCloudEngine) ListVoices(ctx context.Context, language string) ([]GoogleCloudVoice, error) {
	account, err := g.credentials()
	if err != nil {
		return nil, err
	}
	endpoint := googleCloudAPIBase + "/voices"
	if strings.TrimSpace(language) != "" {
		endpoint += "?languageCode=" + url.QueryEscape(strings.TrimSpace(language))
	}
	req, err := g.authenticatedRequest(ctx, http.MethodGet, endpoint, nil, account)
	if err != nil {
		return nil, err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Google Cloud TTS voice list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("Google Cloud TTS voice list: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		Voices []GoogleCloudVoice `json:"voices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode Google Cloud TTS voice list: %w", err)
	}
	return payload.Voices, nil
}

func (g *GoogleCloudEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text string, outPath string, _ int) error {
	account, err := g.credentials()
	if err != nil {
		return err
	}
	project, err := GoogleCloudVoiceProject(voice)
	if err != nil {
		return err
	}
	if project != account.ProjectID {
		return errors.New("selected Google Cloud voice belongs to a different project; refresh the online voice list")
	}
	voiceName, err := GoogleCloudVoiceName(voice)
	if err != nil {
		return err
	}
	requestBody, err := json.Marshal(map[string]any{
		"input":       map[string]string{"text": text},
		"voice":       map[string]string{"languageCode": voice.Language, "name": voiceName},
		"audioConfig": map[string]string{"audioEncoding": "LINEAR16"},
	})
	if err != nil {
		return err
	}
	req, err := g.authenticatedRequest(ctx, http.MethodPost, googleCloudAPIBase+"/text:synthesize", strings.NewReader(string(requestBody)), account)
	if err != nil {
		return err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("Google Cloud TTS synthesis: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("Google Cloud TTS synthesis: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		AudioContent string `json:"audioContent"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxGoogleCloudAudioBytes*2)).Decode(&payload); err != nil {
		return fmt.Errorf("decode Google Cloud TTS audio: %w", err)
	}
	audio, err := base64.StdEncoding.DecodeString(payload.AudioContent)
	if err != nil {
		return fmt.Errorf("decode Google Cloud TTS audioContent: %w", err)
	}
	if len(audio) == 0 || len(audio) > maxGoogleCloudAudioBytes {
		return errors.New("Google Cloud TTS returned invalid audio size")
	}
	if err := os.WriteFile(outPath, audio, 0600); err != nil {
		return err
	}
	return nil
}
