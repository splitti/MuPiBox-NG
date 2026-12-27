package spotify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// LoopbackRedirectURI is the fixed OAuth redirect URI the admin registers
// once in their own Spotify Developer Dashboard app. It is never actually
// reached by anything: it exists only to satisfy Spotify's redirect_uri
// validation rule (HTTPS required unless a literal loopback address --
// verified against developer.spotify.com/documentation/web-api/concepts/redirect_uri),
// which a box with no stable LAN address/certificate cannot otherwise
// satisfy. After login, Spotify redirects the ADMIN'S OWN browser here; the
// admin's machine has nothing listening on this port, so the page fails to
// load, but the browser's address bar still shows the full URL with
// ?code=...&state=... as query parameters. The admin copies that URL (or
// just the code) into the admin UI, which completes the exchange server
// side using PKCE -- the exact pattern github.com/devgianlu/go-librespot's
// own "interactive mode" already documents for headless setups.
const (
	// HostedRedirectURI is the normal MuPiBox OAuth return point. It is a
	// static page only: app.mupibox.de never exchanges or stores Spotify
	// tokens. The page posts the one-time callback back to the local admin
	// window and the box performs the PKCE exchange itself.
	HostedRedirectURI = "https://app.mupibox.de/oauth/spotify/callback/"

	// LoopbackRedirectURI remains supported by the parser/tests as a manual
	// recovery path for old installations, but new logins use HostedRedirectURI.
	LoopbackRedirectURI = "http://127.0.0.1:8888/callback"
)

// MuPiBox needs private/collaborative playlist reads plus Spotify's narrow
// playback-position read scope for Show/Episode catalog endpoints. The two
// playback-state scopes are deliberately limited to one recovery case: after a
// reboot go-librespot can be visible as a Connect device but have no active
// session until somebody selects it once. On the first local play request in
// that state MuPiBox lists its own Connect device and transfers playback to it,
// then immediately starts the title the user actually selected.
//
// Existing refresh tokens keep their original grants, so installations paired
// before these playback scopes were added need one Spotify reconnect to grant
// them; afterwards reboots recover without the phone workaround.
const spotifyScopes = "playlist-read-private playlist-read-collaborative user-read-playback-position user-read-playback-state user-modify-playback-state"
const authorizeURL = "https://accounts.spotify.com/authorize"

var tokenURL = "https://accounts.spotify.com/api/token"

// pendingAuthTTL bounds how long a generated state/verifier pair stays
// valid: the admin has this long to complete the Spotify login and paste
// the code back before having to start over.
const pendingAuthTTL = 10 * time.Minute

type pendingAuth struct {
	codeVerifier string
	redirectURI  string
	createdAt    time.Time
}

// TokenStore is the persistence the AuthManager needs -- satisfied by
// *store.Store, kept as an interface here so internal/providers/spotify
// does not import internal/store.
type TokenStore interface {
	LoadSpotifyRefreshToken() (string, bool, error)
	SaveSpotifyRefreshToken(string) error
}

// OAuthScopeStore is optional persistence for the non-secret list of scopes
// granted to the stored refresh token. Keeping it separate from TokenStore
// preserves compatibility with tests/embedders that only persist the token.
type OAuthScopeStore interface {
	LoadSpotifyOAuthScopes() (string, bool, error)
	SaveSpotifyOAuthScopes(string) error
}

// AuthManager implements the Authorization Code with PKCE flow against a
// per-family Spotify Developer app (client ID only, no client secret --
// PKCE does not need one, so none is ever stored or transmitted from the
// box). See LoopbackRedirectURI for the redirect-URI design.
type AuthManager struct {
	mu            sync.Mutex
	clientID      string
	store         TokenStore
	pending       map[string]pendingAuth
	refreshToken  string
	accessToken   string
	accessExpiry  time.Time
	grantedScopes string
	httpClient    *http.Client
	// clientSecret (optional) enables the client credentials flow for
	// catalog requests, see AppAccessToken.
	clientSecret string
	appToken     string
	appExpiry    time.Time
	// refreshMu serializes token refreshes: callers that find the token
	// expired at the same moment wait for one refresh instead of each
	// sending their own (no refresh storm after a 401 or at expiry).
	refreshMu sync.Mutex
}

func NewAuthManager(store TokenStore) *AuthManager {
	m := &AuthManager{store: store, pending: map[string]pendingAuth{}, httpClient: &http.Client{Timeout: 10 * time.Second}}
	m.loadLocked()
	return m
}

func (m *AuthManager) loadLocked() {
	m.refreshToken, m.grantedScopes = "", ""
	m.accessToken, m.accessExpiry = "", time.Time{}
	if m.store == nil {
		return
	}
	if token, ok, err := m.store.LoadSpotifyRefreshToken(); err == nil && ok {
		m.refreshToken = token
	}
	if scopeStore, ok := m.store.(OAuthScopeStore); ok {
		if scopes, found, err := scopeStore.LoadSpotifyOAuthScopes(); err == nil && found {
			m.grantedScopes = strings.TrimSpace(scopes)
		}
	}
}

// ReplaceStored runs swap, which exchanges the stored account, and then uses
// the new one. No refresh can write the previous account back in between.
func (m *AuthManager) ReplaceStored(swap func() error) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	err := swap()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending = map[string]pendingAuth{}
	m.loadLocked()
	return err
}

func (m *AuthManager) SetClientID(id string) {
	m.mu.Lock()
	if id = strings.TrimSpace(id); id != m.clientID {
		m.clientID, m.appToken, m.appExpiry = id, "", time.Time{}
	}
	m.mu.Unlock()
}

func (m *AuthManager) ClientID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clientID
}

// Connected reports whether a Spotify account has completed pairing (a
// refresh token is on file), independent of whether the current in-memory
// access token happens to be valid right now.
func (m *AuthManager) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refreshToken != ""
}

func hasSpotifyScopes(granted string, required ...string) bool {
	set := map[string]bool{}
	for _, scope := range strings.Fields(granted) {
		set[scope] = true
	}
	for _, scope := range required {
		if !set[scope] {
			return false
		}
	}
	return true
}

// PlaybackControlScopesGranted reports whether the stored authorization is
// known to contain the two scopes needed for automatic Connect activation.
// A connected legacy token with no persisted scope metadata intentionally
// returns false: it predates this migration and should be renewed once.
func (m *AuthManager) PlaybackControlScopesGranted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refreshToken != "" && hasSpotifyScopes(m.grantedScopes, "user-read-playback-state", "user-modify-playback-state")
}

func (m *AuthManager) NeedsPlaybackReauthorization() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refreshToken != "" && !hasSpotifyScopes(m.grantedScopes, "user-read-playback-state", "user-modify-playback-state")
}

func (m *AuthManager) Disconnect() error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	m.mu.Lock()
	m.refreshToken = ""
	m.accessToken = ""
	m.accessExpiry = time.Time{}
	m.grantedScopes = ""
	m.pending = map[string]pendingAuth{}
	m.mu.Unlock()
	if m.store == nil {
		return nil
	}
	tokenErr := m.store.SaveSpotifyRefreshToken("")
	var scopeErr error
	if scopeStore, ok := m.store.(OAuthScopeStore); ok {
		scopeErr = scopeStore.SaveSpotifyOAuthScopes("")
	}
	return errors.Join(tokenErr, scopeErr)
}

func randomURLSafeString(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// StartAuth generates a fresh state/PKCE verifier pair and returns the
// Spotify authorize URL the admin should open in their own browser. New
// sessions use the HTTPS relay page on app.mupibox.de; that page never sees
// the verifier or any refresh token.
func (m *AuthManager) StartAuth() (authorizeURLOut string, state string, err error) {
	return m.startAuthWithRedirect(HostedRedirectURI)
}

func (m *AuthManager) startAuthWithRedirect(redirectURI string) (authorizeURLOut string, state string, err error) {
	redirectURI = strings.TrimSpace(redirectURI)
	if redirectURI == "" {
		return "", "", errors.New("spotify redirect URI is empty")
	}
	m.mu.Lock()
	clientID := m.clientID
	m.mu.Unlock()
	if clientID == "" {
		return "", "", errors.New("spotify client_id is not configured")
	}
	state, err = randomURLSafeString(24)
	if err != nil {
		return "", "", err
	}
	verifier, err := randomURLSafeString(48)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	m.mu.Lock()
	for existingState, pending := range m.pending {
		if time.Since(pending.createdAt) > pendingAuthTTL {
			delete(m.pending, existingState)
		}
	}
	m.pending[state] = pendingAuth{codeVerifier: verifier, redirectURI: redirectURI, createdAt: time.Now()}
	m.mu.Unlock()

	values := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirectURI},
		"scope":                 {spotifyScopes},
		"code_challenge_method": {"S256"},
		"code_challenge":        {challenge},
		"state":                 {state},
	}
	return authorizeURL + "?" + values.Encode(), state, nil
}

// ParseCallback extracts code+state from either a bare authorization code
// or the full (unreachable) redirect URL the admin copies out of their
// browser's address bar after the failed loopback redirect.
func ParseCallback(pasted string) (code string, state string, err error) {
	pasted = strings.TrimSpace(pasted)
	if pasted == "" {
		return "", "", errors.New("nothing was pasted")
	}
	if strings.Contains(pasted, "://") || strings.HasPrefix(pasted, "?") {
		raw := pasted
		if !strings.Contains(raw, "?") {
			return "", "", errors.New("the pasted URL has no query parameters")
		}
		query := raw[strings.Index(raw, "?")+1:]
		values, parseErr := url.ParseQuery(query)
		if parseErr != nil {
			return "", "", fmt.Errorf("could not parse the pasted URL: %w", parseErr)
		}
		if errMsg := values.Get("error"); errMsg != "" {
			return "", "", fmt.Errorf("spotify returned an error: %s", errMsg)
		}
		code, state = values.Get("code"), values.Get("state")
	} else {
		// A bare code, no state available -- CompleteAuth still requires a
		// matching pending state, so this path only works if exactly one
		// authorization attempt is currently pending.
		code = pasted
	}
	if code == "" {
		return "", "", errors.New("no authorization code found in the pasted value")
	}
	return code, state, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// CompleteAuth exchanges the pasted code for tokens. If state is empty
// (bare-code paste) and exactly one authorization attempt is pending, that
// one is used; otherwise state must match a pending attempt exactly --
// this is the flow's CSRF protection.
func (m *AuthManager) CompleteAuth(ctx context.Context, code, state string) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	m.mu.Lock()
	if state == "" {
		if len(m.pending) != 1 {
			m.mu.Unlock()
			return errors.New("multiple or no pending Spotify logins -- please paste the full callback URL including state, or start over")
		}
		for s := range m.pending {
			state = s
		}
	}
	pending, ok := m.pending[state]
	if !ok {
		m.mu.Unlock()
		return errors.New("no matching pending Spotify login (it may have expired) -- please start over")
	}
	delete(m.pending, state)
	clientID := m.clientID
	m.mu.Unlock()
	if clientID == "" {
		return errors.New("spotify client_id is not configured")
	}
	if time.Since(pending.createdAt) > pendingAuthTTL {
		return errors.New("this Spotify login attempt has expired -- please start over")
	}

	redirectURI := strings.TrimSpace(pending.redirectURI)
	if redirectURI == "" {
		redirectURI = LoopbackRedirectURI
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {pending.codeVerifier},
	}
	tok, err := m.postToken(ctx, form)
	if err != nil {
		return err
	}
	if tok.RefreshToken == "" {
		return errors.New("spotify did not return a refresh token")
	}
	grantedScopes := strings.TrimSpace(tok.Scope)
	if grantedScopes == "" {
		// Spotify normally echoes the granted scopes. If it omits the field,
		// this authorization still came from StartAuth(), which requested the
		// exact current scope set and Spotify does not offer partial consent.
		grantedScopes = spotifyScopes
	}
	m.mu.Lock()
	m.refreshToken = tok.RefreshToken
	m.accessToken = tok.AccessToken
	m.accessExpiry = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	m.grantedScopes = grantedScopes
	m.mu.Unlock()
	if m.store == nil {
		return nil
	}
	if err := m.store.SaveSpotifyRefreshToken(tok.RefreshToken); err != nil {
		return err
	}
	if scopeStore, ok := m.store.(OAuthScopeStore); ok {
		return scopeStore.SaveSpotifyOAuthScopes(grantedScopes)
	}
	return nil
}

// AccessToken returns a currently-valid access token, refreshing it first
// if it is missing or close to expiry. Spotify may rotate the refresh
// token on any refresh call; the new one (if present) is persisted
// immediately so the next restart still has a working credential.
func (m *AuthManager) AccessToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	token, expiry, refreshToken := m.accessToken, m.accessExpiry, m.refreshToken
	m.mu.Unlock()
	if refreshToken == "" {
		return "", errors.New("spotify account is not connected")
	}
	if token != "" && time.Now().Add(30*time.Second).Before(expiry) {
		return token, nil
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	// Another caller may have refreshed while this one waited.
	m.mu.Lock()
	token, expiry, refreshToken, clientID := m.accessToken, m.accessExpiry, m.refreshToken, m.clientID
	m.mu.Unlock()
	if token != "" && time.Now().Add(30*time.Second).Before(expiry) {
		return token, nil
	}
	if clientID == "" {
		return "", errors.New("spotify client_id is not configured")
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "client_id": {clientID}}
	tok, err := m.postToken(ctx, form)
	if err != nil {
		return "", fmt.Errorf("refresh spotify token: %w", err)
	}
	m.mu.Lock()
	m.accessToken = tok.AccessToken
	m.accessExpiry = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	if tok.RefreshToken != "" {
		m.refreshToken = tok.RefreshToken
	}
	if strings.TrimSpace(tok.Scope) != "" {
		m.grantedScopes = strings.TrimSpace(tok.Scope)
	}
	newRefresh := m.refreshToken
	newScopes := m.grantedScopes
	m.mu.Unlock()
	if m.store != nil && tok.RefreshToken != "" {
		if err := m.store.SaveSpotifyRefreshToken(newRefresh); err != nil {
			return "", fmt.Errorf("persist rotated refresh token: %w", err)
		}
	}
	if strings.TrimSpace(tok.Scope) != "" {
		if scopeStore, ok := m.store.(OAuthScopeStore); ok {
			if err := scopeStore.SaveSpotifyOAuthScopes(newScopes); err != nil {
				return "", fmt.Errorf("persist spotify scopes: %w", err)
			}
		}
	}
	return tok.AccessToken, nil
}

// InvalidateToken drops a cached access or app token that Spotify rejected
// with HTTP 401 (revoked early, e.g. password change), so the next request
// fetches a fresh one instead of failing until the regular expiry. Only the
// exact rejected value is dropped: parallel 401s for the same token lead to
// a single refresh.
func (m *AuthManager) InvalidateToken(token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accessToken == token {
		m.accessToken, m.accessExpiry = "", time.Time{}
	}
	if m.appToken == token {
		m.appToken, m.appExpiry = "", time.Time{}
	}
}

// SetClientSecret stores the app's client secret (empty: none). With it the
// catalog uses app tokens (client credentials) instead of the account's
// authorization, which Spotify ends six months after it was given (since
// 2026-07-20; refreshing does not extend it). App tokens do not expire that
// way. Account-bound requests (/me/..., private playlists) keep the account.
func (m *AuthManager) SetClientSecret(secret string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if secret = strings.TrimSpace(secret); secret != m.clientSecret {
		m.clientSecret, m.appToken, m.appExpiry = secret, "", time.Time{}
	}
}

// HasClientSecret reports whether a client secret is configured.
func (m *AuthManager) HasClientSecret() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clientSecret != ""
}

// CatalogReady: catalog requests can be made -- with the client secret, or
// with a connected account.
func (m *AuthManager) CatalogReady() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clientID != "" && (m.clientSecret != "" || m.refreshToken != "")
}

// CatalogAccessToken is the token for catalog requests: an app token when a
// client secret is configured, else the account's.
func (m *AuthManager) CatalogAccessToken(ctx context.Context) (string, error) {
	if m.HasClientSecret() {
		return m.AppAccessToken(ctx)
	}
	return m.AccessToken(ctx)
}

// AppAccessToken returns an app token from the client credentials flow,
// fetching a new one shortly before the current one expires (1 h).
func (m *AuthManager) AppAccessToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	token, expiry, clientID, secret := m.appToken, m.appExpiry, m.clientID, m.clientSecret
	m.mu.Unlock()
	if clientID == "" || secret == "" {
		return "", errors.New("spotify client_id or client secret is not configured")
	}
	if token != "" && time.Now().Add(30*time.Second).Before(expiry) {
		return token, nil
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	m.mu.Lock()
	token, expiry, clientID, secret = m.appToken, m.appExpiry, m.clientID, m.clientSecret
	m.mu.Unlock()
	if token != "" && time.Now().Add(30*time.Second).Before(expiry) {
		return token, nil
	}
	req, err := newFormRequest(ctx, tokenURL, url.Values{"grant_type": {"client_credentials"}})
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(clientID, secret)
	tok, err := m.doToken(req)
	if err != nil {
		return "", fmt.Errorf("spotify app token: %w", err)
	}
	m.mu.Lock()
	if m.clientID == clientID && m.clientSecret == secret {
		m.appToken, m.appExpiry = tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second)
	}
	m.mu.Unlock()
	return tok.AccessToken, nil
}

func newFormRequest(ctx context.Context, target string, form url.Values) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req, nil
}

func (m *AuthManager) postToken(ctx context.Context, form url.Values) (tokenResponse, error) {
	req, err := newFormRequest(ctx, tokenURL, form)
	if err != nil {
		return tokenResponse{}, err
	}
	return m.doToken(req)
}

func (m *AuthManager) doToken(req *http.Request) (tokenResponse, error) {
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return tokenResponse{}, err
	}
	defer resp.Body.Close()
	data, err := readSpotifyBody(resp.Body)
	if err != nil {
		return tokenResponse{}, err
	}
	var tok tokenResponse
	if err := json.Unmarshal(data, &tok); err != nil {
		return tokenResponse{}, fmt.Errorf("decode token response: %w", err)
	}
	if resp.StatusCode >= 300 {
		if tok.Error != "" {
			return tokenResponse{}, fmt.Errorf("spotify token error: %s (%s)", tok.Error, tok.ErrorDesc)
		}
		return tokenResponse{}, fmt.Errorf("spotify token endpoint returned %s", resp.Status)
	}
	return tok, nil
}
