package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestAdminPasswordProtectsAdminAPI(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	if _, err = db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	if response := call(http.MethodGet, "/api/admin/settings", "", nil); response.Code != 200 {
		t.Fatalf("unprotected setup status=%d", response.Code)
	}
	response := call(http.MethodPut, "/api/admin/password", `{"current_password":"","new_password":"a-safe-admin-password1"}`, nil)
	if response.Code != 200 {
		t.Fatalf("set password status=%d body=%s", response.Code, response.Body.String())
	}
	encoded, ok, err := db.LoadAdminPasswordHash()
	if err != nil || !ok || strings.Contains(encoded, "a-safe-admin-password1") || !verifyAdminPassword(encoded, "a-safe-admin-password1") {
		t.Fatalf("password was not securely persisted: ok=%v err=%v value=%q", ok, err, encoded)
	}
	if response = call(http.MethodGet, "/api/admin/settings", "", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("admin without session status=%d", response.Code)
	}
	if response = call(http.MethodPost, "/api/admin/login", `{"password":"wrong-password"}`, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("wrong login status=%d", response.Code)
	}
	response = call(http.MethodPost, "/api/admin/login", `{"password":"a-safe-admin-password1"}`, nil)
	if response.Code != 200 {
		t.Fatalf("login status=%d body=%s", response.Code, response.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == adminSessionCookie && cookie.MaxAge > 0 {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("login did not return an admin session cookie")
	}
	if response = call(http.MethodGet, "/api/admin/settings", "", session); response.Code != 200 {
		t.Fatalf("authenticated admin status=%d", response.Code)
	}
	if response = call(http.MethodDelete, "/api/admin/password", `{"current_password":"wrong-password"}`, session); response.Code != http.StatusForbidden {
		t.Fatalf("disable with wrong current password status=%d body=%s", response.Code, response.Body.String())
	}
	response = call(http.MethodDelete, "/api/admin/password", `{"current_password":"a-safe-admin-password1"}`, session)
	if response.Code != 200 {
		t.Fatalf("disable password status=%d body=%s", response.Code, response.Body.String())
	}
	if _, ok, err = db.LoadAdminPasswordHash(); err != nil || ok {
		t.Fatalf("password hash still present after disabling protection: ok=%v err=%v", ok, err)
	}
	if response = call(http.MethodGet, "/api/admin/settings", "", nil); response.Code != 200 {
		t.Fatalf("admin should be open after disabling password protection, status=%d", response.Code)
	}
}

// TestUnprotectedAdminAPIRejectsCredentialWrites is the regression test for
// MuPiBox-NG review finding SEC-001: while no Admin password is configured
// (protected=false), authorizeRequest lets every /api/admin/* request
// through, since there is no session to check against yet. That is fine for
// ordinary settings (needed for normal first-run setup before a password is
// even chosen), but must not extend to endpoints that write a Linux system
// account password, NAS/Samba credentials or a provider secret/client id --
// those must refuse to run at all until an Admin password exists, exactly
// like PUT /api/admin/system/password already does.
func TestUnprotectedAdminAPIRejectsCredentialWrites(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	if _, err = db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		// httptest.NewRequest defaults RemoteAddr to "192.0.2.1:1234" (a
		// TEST-NET-1 documentation address) -- already a non-loopback
		// address, matching "request from a non-loopback address" below
		// without needing to override it.
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	credentialWrites := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"samba", http.MethodPut, "/api/admin/samba", `{"enabled":true,"mode":"share","share_name":"Musik","workgroup":"WORKGROUP","password":"attacker-set"}`},
		{"nas create", http.MethodPost, "/api/admin/nas", `{"name":"Attacker NAS","server":"192.168.1.50","share":"music","auth_mode":"password","username":"attacker","password":"attacker-set"}`},
		{"spotify soloist key", http.MethodPut, "/api/admin/spotify/soloist-key", `{"api_key":"attacker-set"}`},
		{"spotify client id", http.MethodPut, "/api/admin/spotify/client-id", `{"client_id":"attacker-set"}`},
		{"spotify client secret", http.MethodPut, "/api/admin/spotify/client-secret", `{"client_secret":"00000000000000000000000000000001"}`},
		{"external token", http.MethodPut, "/api/admin/external/jellyfin/token", `{"token":"attacker-set"}`},
	}

	// Unprotected (no Admin password configured yet): every credential
	// write must be refused outright, and nothing must be persisted.
	for _, tc := range credentialWrites {
		if response := call(tc.method, tc.path, tc.body, nil); response.Code != http.StatusConflict {
			t.Fatalf("%s unprotected: status=%d body=%s, want 409", tc.name, response.Code, response.Body.String())
		}
	}
	if mounts, err := db.LoadNASMounts(); err != nil || len(mounts) != 0 {
		t.Fatalf("NAS mount was persisted despite unprotected rejection: %#v err=%v", mounts, err)
	}
	if _, ok, err := db.LoadSpotifySoloistAPIKey(); err != nil || ok {
		t.Fatalf("soloist key was persisted despite unprotected rejection: ok=%v err=%v", ok, err)
	}
	if _, ok, err := db.LoadSpotifyClientSecret(); err != nil || ok {
		t.Fatalf("spotify client secret was persisted despite unprotected rejection: ok=%v err=%v", ok, err)
	}
	if _, ok, err := db.LoadExternalProviderToken("jellyfin"); err != nil || ok {
		t.Fatalf("external token was persisted despite unprotected rejection: ok=%v err=%v", ok, err)
	}
	if settings, ok, err := db.LoadBoxSettings(); err != nil || !ok || settings.Providers.Spotify.ClientID != "" {
		t.Fatalf("spotify client id was persisted despite unprotected rejection: %#v ok=%v err=%v", settings, ok, err)
	}

	// Ordinary, non-credential settings must remain reachable without a
	// password (existing first-run setup -- theme/volume/display etc. --
	// must stay exactly as compatible as before this fix).
	if response := call(http.MethodGet, "/api/admin/settings", "", nil); response.Code != 200 {
		t.Fatalf("unprotected plain settings read status=%d", response.Code)
	}

	// Now configure an Admin password and authenticate, matching an
	// existing protected installation.
	if response := call(http.MethodPut, "/api/admin/password", `{"current_password":"","new_password":"a-safe-admin-password1"}`, nil); response.Code != 200 {
		t.Fatalf("set password status=%d body=%s", response.Code, response.Body.String())
	}
	response := call(http.MethodPost, "/api/admin/login", `{"password":"a-safe-admin-password1"}`, nil)
	if response.Code != 200 {
		t.Fatalf("login status=%d body=%s", response.Code, response.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == adminSessionCookie && cookie.MaxAge > 0 {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("login did not return an admin session cookie")
	}

	// Protected + authenticated: the new gate must never block an
	// authenticated admin -- any remaining failure must come from further
	// down the handler (e.g. a missing Connectivity/SpotifyAuth dependency
	// in this minimal test setup), never a 409 from the new check.
	for _, tc := range credentialWrites {
		if response := call(tc.method, tc.path, tc.body, session); response.Code == http.StatusConflict {
			t.Fatalf("%s authenticated: unexpectedly still rejected with 409 body=%s", tc.name, response.Body.String())
		}
	}
	if _, ok, err := db.LoadSpotifySoloistAPIKey(); err != nil || !ok {
		t.Fatalf("soloist key was not saved for an authenticated admin: ok=%v err=%v", ok, err)
	}
	if _, ok, err := db.LoadExternalProviderToken("jellyfin"); err != nil || !ok {
		t.Fatalf("external token was not saved for an authenticated admin: ok=%v err=%v", ok, err)
	}
}

func TestPasswordHashRejectsInvalidPassword(t *testing.T) {
	encoded, err := hashAdminPassword("abc123")
	if err != nil {
		t.Fatal(err)
	}
	if verifyAdminPassword(encoded, "abc124") {
		t.Fatal("wrong password accepted")
	}
	for _, invalid := range []string{"ab12", "abcdefgh", "12345678", "", "a1" + strings.Repeat("x", 127)} {
		if _, err = hashAdminPassword(invalid); err == nil {
			t.Fatalf("invalid password %q accepted", invalid)
		}
	}
	if _, err = hashAdminPassword("Pässwort9"); err != nil {
		t.Fatalf("unicode letters with digit rejected: %v", err)
	}
}

func TestGalleryNeedsAdminLoginFromTheLANButNotOnTheBox(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	if _, err = db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	hash, err := hashAdminPassword("a-safe-admin-password1")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	call := func(remote string) int {
		request := httptest.NewRequest(http.MethodGet, "/api/gallery/albums", nil)
		request.RemoteAddr = remote
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	if code := call("192.168.249.50:41000"); code != http.StatusUnauthorized {
		t.Fatalf("family photos must not be listed to the LAN without login, got %d", code)
	}
	if code := call("127.0.0.1:41000"); code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("the touch display (loopback) must keep gallery access, got %d", code)
	}
}

// FINDING-011: with RequireAdminPassword (the backend binary's setting) a
// box without Admin password answers nothing but the first-run setup; after
// the password is set everything behaves as before, and it cannot be
// removed again.
func TestFirstRunRequiresAdminPassword(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	if _, err = db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db, RequireAdminPassword: true}).Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.RemoteAddr = "192.0.2.20:4000" // a phone in the LAN
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	auth := call(http.MethodGet, "/api/admin/auth", "", nil)
	if auth.Code != 200 || !strings.Contains(auth.Body.String(), `"setup_required":true`) || !strings.Contains(auth.Body.String(), `"authenticated":false`) {
		t.Fatalf("auth status before setup: %d %s", auth.Code, auth.Body.String())
	}
	for _, path := range []string{"/api/admin/settings", "/api/admin/navigation", "/api/connectivity/status", "/api/gallery/settings"} {
		if response := call(http.MethodGet, path, "", nil); response.Code != http.StatusPreconditionRequired {
			t.Fatalf("%s before setup: %d %s", path, response.Code, response.Body.String())
		}
	}
	if response := call(http.MethodPost, "/api/admin/system/power", `{"action":"reboot"}`, nil); response.Code != http.StatusPreconditionRequired {
		t.Fatalf("reboot before setup: %d", response.Code)
	}
	response := call(http.MethodPut, "/api/admin/password", `{"current_password":"","new_password":"first-password1"}`, nil)
	if response.Code != 200 {
		t.Fatalf("first password: %d %s", response.Code, response.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == adminSessionCookie && cookie.MaxAge > 0 {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("setting the first password must sign the setter in")
	}
	if response = call(http.MethodGet, "/api/admin/settings", "", session); response.Code != 200 {
		t.Fatalf("admin after setup: %d", response.Code)
	}
	if response = call(http.MethodGet, "/api/admin/settings", "", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("other devices after setup: %d", response.Code)
	}
	// A second device cannot "set up" the box again.
	if response = call(http.MethodPut, "/api/admin/password", `{"current_password":"","new_password":"takeover-password1"}`, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("takeover attempt: %d", response.Code)
	}
	if response = call(http.MethodDelete, "/api/admin/password", `{"current_password":"first-password1"}`, session); response.Code != http.StatusConflict {
		t.Fatalf("removing the required password: %d %s", response.Code, response.Body.String())
	}
	if response = call(http.MethodPut, "/api/admin/password", `{"current_password":"first-password1","new_password":"second-password2"}`, session); response.Code != 200 {
		t.Fatalf("changing the password: %d %s", response.Code, response.Body.String())
	}
}

// The local recovery path: the reset file removes password and sessions
// once, and the box is back in first-run setup.
func TestAdminPasswordResetFile(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	if reset, err := ApplyAdminPasswordReset(db, dir); err != nil || reset {
		t.Fatalf("no reset requested: reset=%t err=%v", reset, err)
	}
	encoded, err := hashAdminPassword("lost-password1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(encoded); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, AdminPasswordResetFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if reset, err := ApplyAdminPasswordReset(db, dir); err != nil || !reset {
		t.Fatalf("requested reset: reset=%t err=%v", reset, err)
	}
	if _, protected, _ := db.LoadAdminPasswordHash(); protected {
		t.Fatal("password survived the reset")
	}
	if _, err := os.Stat(filepath.Join(dir, AdminPasswordResetFile)); !os.IsNotExist(err) {
		t.Fatalf("reset file must be consumed: %v", err)
	}
}

func TestLoginAttemptsAreForgottenAfterTTL(t *testing.T) {
	a := &API{}
	sessions := a.sessionStore()
	sessions.mu.Lock()
	for i := 0; i < 100; i++ {
		sessions.attempts[fmt.Sprintf("192.0.2.%d", i)] = adminLoginAttempt{Failures: 1, LastFailure: time.Now().Add(-time.Hour)}
	}
	sessions.mu.Unlock()
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", nil)
	request.RemoteAddr = "198.51.100.1:1234"
	a.recordLogin(request, false)
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if len(sessions.attempts) != 1 {
		t.Fatalf("stale login attempts kept: %d", len(sessions.attempts))
	}
}
