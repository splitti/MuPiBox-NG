package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Signing in to Jellyfin instead of copying an access token: with a code that
// is confirmed in a Jellyfin app (Quick Connect), or with name and password.
// The box keeps only the token it gets; the password is used once, and the
// secret behind a code never leaves the box.

const jellyfinCodeFor = 10 * time.Minute // Jellyfin forgets a code after that

type jellyfinQuickConnect struct {
	mu     sync.Mutex
	server string
	secret string
	until  time.Time
}

// jellyfinDeviceID differs from box to box: Jellyfin ends the older sign-in
// of an account when the same device signs in again.
func (a *API) jellyfinDeviceID() (string, error) {
	if a.Store == nil {
		return "", errors.New("persistent store unavailable")
	}
	id, err := a.Store.GetOrCreateBoxID()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte("jellyfin\x00" + id))
	return "mupibox-" + hex.EncodeToString(sum[:12]), nil
}

// jellyfinSignIn asks without a token; status is 0 when Jellyfin gave no answer.
func (a *API) jellyfinSignIn(ctx context.Context, server, method, path string, body, out any) (status int, err error) {
	device, err := a.jellyfinDeviceID()
	if err != nil {
		return 0, err
	}
	content := []byte{}
	if body != nil {
		if content, err = json.Marshal(body); err != nil {
			return 0, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(server, "/")+path, bytes.NewReader(content))
	if err != nil {
		return 0, errors.New("the Jellyfin server address cannot be used")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", `MediaBrowser Client="MuPiBox", Device="MuPiBox", DeviceId="`+device+`", Version="0.1"`)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := providerHTTPClient().Do(req)
	if err != nil {
		return 0, errors.New("the Jellyfin server does not answer")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, fmt.Errorf("Jellyfin HTTP %d", response.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out) != nil {
		return response.StatusCode, errors.New("this is not a Jellyfin server")
	}
	return response.StatusCode, nil
}

type jellyfinSession struct {
	AccessToken string       `json:"AccessToken"`
	User        jellyfinUser `json:"User"`
}

func (a *API) keepJellyfinSession(session jellyfinSession) error {
	if session.AccessToken == "" || session.User.ID == "" {
		return errors.New("this is not a Jellyfin server")
	}
	return a.Store.SaveExternalProviderToken("jellyfin", session.AccessToken)
}

func (a *API) registerJellyfinLoginRoutes(mux *http.ServeMux) {
	server := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		if !a.requireAdminProtected(w, r) {
			return "", false
		}
		cfg, _, err := a.externalProviderConfig("jellyfin")
		if err == nil && strings.TrimSpace(cfg.ServerURL) == "" {
			err = errors.New("Jellyfin server URL is not configured")
		}
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return "", false
		}
		return cfg.ServerURL, true
	}
	refused := func(w http.ResponseWriter, code, message string) {
		jsonResponse(w, http.StatusBadRequest, map[string]string{"error": message, "code": code})
	}

	mux.HandleFunc("POST /api/admin/external/jellyfin/login", func(w http.ResponseWriter, r *http.Request) {
		address, ok := server(w, r)
		if !ok {
			return
		}
		var body struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := decode(w, r, &body); err != nil || strings.TrimSpace(body.Username) == "" {
			problem(w, http.StatusBadRequest, errors.New("a user name is needed"))
			return
		}
		var session jellyfinSession
		status, err := a.jellyfinSignIn(r.Context(), address, http.MethodPost, "/Users/AuthenticateByName",
			map[string]string{"Username": strings.TrimSpace(body.Username), "Pw": body.Password}, &session)
		if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusBadRequest {
			refused(w, "jellyfin_login_refused", "Jellyfin does not accept this name and password")
			return
		}
		if err == nil {
			err = a.keepJellyfinSession(session)
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{"state": "signed_in", "user": session.User.Name})
	})

	mux.HandleFunc("POST /api/admin/external/jellyfin/quick-connect", func(w http.ResponseWriter, r *http.Request) {
		address, ok := server(w, r)
		if !ok {
			return
		}
		var started struct {
			Code   string `json:"Code"`
			Secret string `json:"Secret"`
		}
		status, err := a.jellyfinSignIn(r.Context(), address, http.MethodPost, "/QuickConnect/Initiate", nil, &started)
		if status >= 400 && status < 500 {
			refused(w, "jellyfin_code_off", "Quick Connect is switched off on this Jellyfin server")
			return
		}
		if err == nil && (started.Code == "" || started.Secret == "") {
			err = errors.New("this is not a Jellyfin server")
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		a.jellyfinCode.mu.Lock()
		a.jellyfinCode.server, a.jellyfinCode.secret, a.jellyfinCode.until = address, started.Secret, time.Now().Add(jellyfinCodeFor)
		a.jellyfinCode.mu.Unlock()
		jsonResponse(w, http.StatusOK, map[string]string{"state": "waiting", "code": started.Code})
	})

	mux.HandleFunc("GET /api/admin/external/jellyfin/quick-connect", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		// Two pages asking at once must not use the secret twice.
		a.jellyfinCode.mu.Lock()
		defer a.jellyfinCode.mu.Unlock()
		pending := &a.jellyfinCode
		if pending.secret == "" || time.Now().After(pending.until) {
			pending.secret = ""
			jsonResponse(w, http.StatusOK, map[string]string{"state": "expired"})
			return
		}
		var asked struct {
			Authenticated bool `json:"Authenticated"`
		}
		status, err := a.jellyfinSignIn(r.Context(), pending.server, http.MethodGet, "/QuickConnect/Connect?secret="+url.QueryEscape(pending.secret), nil, &asked)
		if status >= 400 && status < 500 {
			pending.secret = ""
			jsonResponse(w, http.StatusOK, map[string]string{"state": "expired"})
			return
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if !asked.Authenticated {
			jsonResponse(w, http.StatusOK, map[string]string{"state": "waiting"})
			return
		}
		secret := pending.secret
		pending.secret = ""
		var session jellyfinSession
		_, err = a.jellyfinSignIn(r.Context(), pending.server, http.MethodPost, "/Users/AuthenticateWithQuickConnect", map[string]string{"Secret": secret}, &session)
		if err == nil {
			err = a.keepJellyfinSession(session)
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{"state": "signed_in", "user": session.User.Name})
	})
}
