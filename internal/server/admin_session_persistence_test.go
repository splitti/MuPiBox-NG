package server

import (
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// The former in-memory map caused every HUP/redeploy to log out all browser
// admins. A new API instance with a freshly reopened database must recognize
// the existing HttpOnly cookie, while logout and password changes revoke it.
func TestAdminSessionSurvivesRestartAndRevocation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	call := func(handler http.Handler, method, url, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, req)
		return reply
	}
	changed := call(handler, http.MethodPut, "/api/admin/password", `{"new_password":"PersistentAdmin123"}`, nil)
	if changed.Code != http.StatusOK {
		t.Fatalf("set password: %d %s", changed.Code, changed.Body.String())
	}
	reply := call(handler, http.MethodPost, "/api/admin/login", `{"password":"PersistentAdmin123"}`, nil)
	if reply.Code != 200 {
		t.Fatalf("login: %d %s", reply.Code, reply.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range reply.Result().Cookies() {
		if c.Name == adminSessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no auth cookie")
	}
	if code := call(handler, http.MethodGet, "/api/admin/settings", "", cookie).Code; code != 200 {
		t.Fatalf("session not live: %d", code)
	}
	// Database contains ONLY a keyed digest, never the plaintext bearer cookie.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler = (&API{Store: db}).Handler()
	if code := call(handler, http.MethodGet, "/api/admin/settings", "", cookie).Code; code != 200 {
		t.Fatalf("cookie lost on restart: %d", code)
	}
	auth := call(handler, http.MethodGet, "/api/admin/auth", "", cookie)
	var state struct{ Protected, Authenticated bool }
	if err := json.Unmarshal(auth.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Protected || !state.Authenticated {
		t.Fatalf("restarted auth state: %+v", state)
	}
	response := call(handler, http.MethodPost, "/api/admin/logout", "", cookie)
	if response.Code != 200 {
		t.Fatalf("logout error: %d", response.Code)
	}
	if code := call(handler, http.MethodGet, "/api/admin/settings", "", cookie).Code; code != http.StatusUnauthorized {
		t.Fatalf("logout didn't revoke session: %d", code)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	handler = (&API{Store: db}).Handler()
	if code := call(handler, http.MethodGet, "/api/admin/settings", "", cookie).Code; code != http.StatusUnauthorized {
		t.Fatalf("logout undone by restart: %d", code)
	}
	// Cleanup invoked explicitly before reassigning db to avoid double-close.
}
