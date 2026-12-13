package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeTokenStore struct {
	token  string
	scopes string
}

func (f *fakeTokenStore) LoadSpotifyRefreshToken() (string, bool, error) {
	return f.token, f.token != "", nil
}
func (f *fakeTokenStore) SaveSpotifyRefreshToken(token string) error {
	f.token = token
	return nil
}
func (f *fakeTokenStore) LoadSpotifyOAuthScopes() (string, bool, error) {
	return f.scopes, strings.TrimSpace(f.scopes) != "", nil
}
func (f *fakeTokenStore) SaveSpotifyOAuthScopes(scopes string) error {
	f.scopes = strings.TrimSpace(scopes)
	return nil
}

func TestParseCallbackExtractsCodeAndState(t *testing.T) {
	code, state, err := ParseCallback("http://127.0.0.1:8888/callback?code=AQD123&state=xyz")
	if err != nil || code != "AQD123" || state != "xyz" {
		t.Fatalf("code=%q state=%q err=%v", code, state, err)
	}
}
func TestParseCallbackHandlesBareCode(t *testing.T) {
	code, state, err := ParseCallback("  AQD123  ")
	if err != nil || code != "AQD123" || state != "" {
		t.Fatalf("code=%q state=%q err=%v", code, state, err)
	}
}
func TestParseCallbackSurfacesSpotifyError(t *testing.T) {
	_, _, err := ParseCallback("http://127.0.0.1:8888/callback?error=access_denied&state=xyz")
	if err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("expected an access_denied error, got %v", err)
	}
}
func TestParseCallbackRejectsEmpty(t *testing.T) {
	if _, _, err := ParseCallback("   "); err == nil {
		t.Fatal("expected an error for empty input")
	}
}

func TestStartAuthRequiresClientID(t *testing.T) {
	m := NewAuthManager(&fakeTokenStore{})
	if _, _, err := m.StartAuth(); err == nil {
		t.Fatal("expected an error without a configured client_id")
	}
}

func TestLegacySpotifyAuthorizationRequiresPlaybackReauthorization(t *testing.T) {
	legacy := NewAuthManager(&fakeTokenStore{token: "RT-old"})
	if !legacy.Connected() {
		t.Fatal("legacy token should still count as connected")
	}
	if legacy.PlaybackControlScopesGranted() || !legacy.NeedsPlaybackReauthorization() {
		t.Fatal("token without stored scope metadata must require one reauthorization")
	}

	current := NewAuthManager(&fakeTokenStore{
		token:  "RT-new",
		scopes: "playlist-read-private user-modify-playback-state user-read-playback-state",
	})
	if !current.PlaybackControlScopesGranted() || current.NeedsPlaybackReauthorization() {
		t.Fatal("token with both playback-control scopes must be accepted")
	}
}

func TestStartAuthBuildsPKCEURL(t *testing.T) {
	m := NewAuthManager(&fakeTokenStore{})
	m.SetClientID("client-123")
	authURL, state, err := m.StartAuth()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != "client-123" {
		t.Fatalf("client_id: %q", q.Get("client_id"))
	}
	if q.Get("code_challenge_method") != "S256" {
		t.Fatalf("code_challenge_method: %q", q.Get("code_challenge_method"))
	}
	if q.Get("code_challenge") == "" {
		t.Fatal("expected a non-empty code_challenge")
	}
	if q.Get("redirect_uri") != HostedRedirectURI {
		t.Fatalf("redirect_uri: %q", q.Get("redirect_uri"))
	}
	if q.Get("scope") != spotifyScopes {
		t.Fatalf("scope: got %q want %q", q.Get("scope"), spotifyScopes)
	}
	if !strings.Contains(q.Get("scope"), "user-read-playback-position") {
		t.Fatalf("Spotify Show/Episode scope missing: %q", q.Get("scope"))
	}
	if !strings.Contains(q.Get("scope"), "user-read-playback-state") || !strings.Contains(q.Get("scope"), "user-modify-playback-state") {
		t.Fatalf("Spotify first-play recovery scopes missing: %q", q.Get("scope"))
	}
	if strings.Contains(q.Get("scope"), "user-library-read") || strings.Contains(q.Get("scope"), "user-follow-read") {
		t.Fatalf("unexpected overbroad Spotify scopes: %q", q.Get("scope"))
	}
	if q.Get("state") != state {
		t.Fatalf("state mismatch: url=%q returned=%q", q.Get("state"), state)
	}
}

// tokenServer stubs accounts.spotify.com/api/token, capturing the last
// request's form values and returning a canned response.
func tokenServer(t *testing.T, response string) (*httptest.Server, *url.Values) {
	t.Helper()
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		captured = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(response))
	}))
	return srv, &captured
}

func patchTokenURL(t *testing.T, u string) {
	t.Helper()
	original := tokenURL
	tokenURL = u
	t.Cleanup(func() { tokenURL = original })
}

func TestCompleteAuthExchangesCodeAndPersistsToken(t *testing.T) {
	srv, captured := tokenServer(t, `{"access_token":"AT1","token_type":"Bearer","expires_in":3600,"refresh_token":"RT1"}`)
	defer srv.Close()
	patchTokenURL(t, srv.URL)

	store := &fakeTokenStore{}
	m := NewAuthManager(store)
	m.SetClientID("client-123")
	_, state, err := m.StartAuth()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CompleteAuth(context.Background(), "the-code", state); err != nil {
		t.Fatal(err)
	}
	if store.token != "RT1" {
		t.Fatalf("expected refresh token persisted, got %q", store.token)
	}
	if store.scopes != spotifyScopes {
		t.Fatalf("expected requested scopes persisted, got %q", store.scopes)
	}
	if !m.Connected() {
		t.Fatal("expected Connected() to be true after a successful exchange")
	}
	if !m.PlaybackControlScopesGranted() || m.NeedsPlaybackReauthorization() {
		t.Fatal("fresh authorization should include the playback-control scopes")
	}
	if captured.Get("grant_type") != "authorization_code" || captured.Get("code") != "the-code" || captured.Get("client_id") != "client-123" || captured.Get("code_verifier") == "" || captured.Get("redirect_uri") != HostedRedirectURI {
		t.Fatalf("unexpected token request form: %#v", captured)
	}
}

func TestCompleteAuthRejectsUnknownState(t *testing.T) {
	m := NewAuthManager(&fakeTokenStore{})
	m.SetClientID("client-123")
	if _, _, err := m.StartAuth(); err != nil {
		t.Fatal(err)
	}
	if err := m.CompleteAuth(context.Background(), "code", "not-the-real-state"); err == nil {
		t.Fatal("expected rejection of a state that does not match any pending login")
	}
}

func TestCompleteAuthConsumesStateOnce(t *testing.T) {
	srv, _ := tokenServer(t, `{"access_token":"AT1","expires_in":3600,"refresh_token":"RT1"}`)
	defer srv.Close()
	patchTokenURL(t, srv.URL)
	m := NewAuthManager(&fakeTokenStore{})
	m.SetClientID("client-123")
	_, state, _ := m.StartAuth()
	if err := m.CompleteAuth(context.Background(), "code", state); err != nil {
		t.Fatal(err)
	}
	if err := m.CompleteAuth(context.Background(), "code", state); err == nil {
		t.Fatal("expected the same state to be rejected the second time (CSRF/replay protection)")
	}
}

func TestAccessTokenRefreshesAndRotatesRefreshToken(t *testing.T) {
	srv, captured := tokenServer(t, `{"access_token":"AT2","expires_in":3600,"refresh_token":"RT2-rotated"}`)
	defer srv.Close()
	patchTokenURL(t, srv.URL)
	store := &fakeTokenStore{token: "RT1"}
	m := NewAuthManager(store)
	m.SetClientID("client-123")
	token, err := m.AccessToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if token != "AT2" {
		t.Fatalf("expected the refreshed access token, got %q", token)
	}
	if captured.Get("grant_type") != "refresh_token" || captured.Get("refresh_token") != "RT1" {
		t.Fatalf("unexpected refresh request: %#v", captured)
	}
	if store.token != "RT2-rotated" {
		t.Fatalf("expected the rotated refresh token persisted, got %q", store.token)
	}
}

func TestAccessTokenReusesCachedTokenBeforeExpiry(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`{"access_token":"AT1","expires_in":3600,"refresh_token":"RT1"}`))
	}))
	defer srv.Close()
	patchTokenURL(t, srv.URL)
	m := NewAuthManager(&fakeTokenStore{token: "RT1"})
	m.SetClientID("client-123")
	if _, err := m.AccessToken(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AccessToken(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("expected the cached access token to be reused, got %d refresh calls", calls)
	}
}

func TestAccessTokenFailsWithoutConnection(t *testing.T) {
	m := NewAuthManager(&fakeTokenStore{})
	m.SetClientID("client-123")
	if _, err := m.AccessToken(context.Background()); err == nil {
		t.Fatal("expected an error when no account is connected")
	}
}

func TestDisconnectClearsTokens(t *testing.T) {
	store := &fakeTokenStore{token: "RT1"}
	m := NewAuthManager(store)
	if !m.Connected() {
		t.Fatal("expected Connected() to reflect the pre-loaded token")
	}
	if err := m.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if m.Connected() || store.token != "" {
		t.Fatalf("expected tokens cleared: connected=%v stored=%q", m.Connected(), store.token)
	}
}

// With a client secret the catalog gets app tokens (client credentials,
// Basic auth), cached until shortly before expiry; without one it needs the
// account.
func TestClientSecretGivesTheCatalogAppTokens(t *testing.T) {
	var calls int
	var user, pass, grant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		user, pass, _ = r.BasicAuth()
		_ = r.ParseForm()
		grant = r.PostForm.Get("grant_type")
		w.Write([]byte(`{"access_token":"APP1","token_type":"Bearer","expires_in":3600}`))
	}))
	defer srv.Close()
	patchTokenURL(t, srv.URL)

	m := NewAuthManager(&fakeTokenStore{})
	m.SetClientID("client-1")
	if m.CatalogReady() {
		t.Fatal("neither secret nor account: the catalog is not ready")
	}
	if _, err := m.CatalogAccessToken(context.Background()); err == nil {
		t.Fatal("without secret and account there is no catalog token")
	}
	m.SetClientSecret("0123456789abcdef0123456789abcdef")
	if !m.CatalogReady() || !m.HasClientSecret() {
		t.Fatal("a client secret makes the catalog ready")
	}
	for i := 0; i < 2; i++ {
		token, err := m.CatalogAccessToken(context.Background())
		if err != nil || token != "APP1" {
			t.Fatalf("token %q %v", token, err)
		}
	}
	if calls != 1 || grant != "client_credentials" || user != "client-1" || pass != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("calls=%d grant=%q basic=%q:%q", calls, grant, user, pass)
	}
	m.SetClientSecret("")
	if m.HasClientSecret() || m.CatalogReady() {
		t.Fatal("removing the secret falls back to the account")
	}
}

// Parallel callers that find the token expired share one refresh (no
// refresh storm), and InvalidateToken drops only the rejected value.
func TestAccessTokenRefreshIsSerialized(t *testing.T) {
	var refreshes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		time.Sleep(50 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"AT2","token_type":"Bearer","expires_in":3600}`))
	}))
	defer srv.Close()
	patchTokenURL(t, srv.URL)
	m := NewAuthManager(&fakeTokenStore{})
	m.SetClientID("client")
	m.mu.Lock()
	m.refreshToken, m.accessToken, m.accessExpiry = "RT", "AT1", time.Now().Add(-time.Minute)
	m.mu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if token, err := m.AccessToken(context.Background()); err != nil || token != "AT2" {
				t.Errorf("token=%q err=%v", token, err)
			}
		}()
	}
	wg.Wait()
	if refreshes.Load() != 1 {
		t.Fatalf("%d refreshes for 8 parallel callers, want 1", refreshes.Load())
	}
	m.InvalidateToken("someone-else")
	if token, _ := m.AccessToken(context.Background()); token != "AT2" || refreshes.Load() != 1 {
		t.Fatalf("unrelated invalidation dropped the token")
	}
	m.InvalidateToken("AT2")
	if _, err := m.AccessToken(context.Background()); err != nil || refreshes.Load() != 2 {
		t.Fatalf("invalidated token was not refreshed: refreshes=%d err=%v", refreshes.Load(), err)
	}
}
