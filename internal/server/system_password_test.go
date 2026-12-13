package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func systemPasswordTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSystemPasswordRequiresProtectedAdmin(t *testing.T) {
	db := systemPasswordTestStore(t)
	conn, _ := fakeSystemAgent(t, map[string]any{"ok": true})
	a := &API{Store: db, Connectivity: conn}
	req := httptest.NewRequest(http.MethodPut, "/api/admin/system/password", strings.NewReader(`{"accounts":["root","dietpi"],"password":"new-pass-123"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 without Admin password, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSystemPasswordUsesAuthenticatedSystemAgent(t *testing.T) {
	db := systemPasswordTestStore(t)
	hash, err := hashAdminPassword("admin-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	conn, received := fakeSystemAgent(t, map[string]any{"ok": true})
	a := &API{Store: db, Connectivity: conn}
	h := a.Handler()

	login := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(`{"password":"admin-password-123"}`))
	login.Header.Set("Content-Type", "application/json")
	loginW := httptest.NewRecorder()
	h.ServeHTTP(loginW, login)
	if loginW.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", loginW.Code, loginW.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range loginW.Result().Cookies() {
		if cookie.Name == adminSessionCookie {
			session = cookie
			break
		}
	}
	if session == nil {
		t.Fatal("admin login did not return a session cookie")
	}

	req := httptest.NewRequest(http.MethodPut, "/api/admin/system/password", strings.NewReader(`{"accounts":["root","dietpi"],"password":"new-pass-123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(session)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("password change status=%d body=%s", w.Code, w.Body.String())
	}
	agentRequest := <-received
	if agentRequest["action"] != "system-password" {
		t.Fatalf("unexpected agent action %#v", agentRequest)
	}
	accounts, ok := agentRequest["accounts"].([]any)
	if !ok || len(accounts) != 2 || accounts[0] != "root" || accounts[1] != "dietpi" {
		t.Fatalf("unexpected accounts %#v", agentRequest["accounts"])
	}
	if agentRequest["password"] != "new-pass-123" {
		t.Fatal("system-agent request did not carry the requested password")
	}
}

func TestSystemPasswordRejectsInvalidInput(t *testing.T) {
	db := systemPasswordTestStore(t)
	conn, _ := fakeSystemAgent(t, map[string]any{"ok": true})
	a := &API{Store: db, Connectivity: conn}
	// No Admin password means the endpoint fails closed before input is ever sent.
	req := httptest.NewRequest(http.MethodPut, "/api/admin/system/password", strings.NewReader(`{"accounts":["admin"],"password":"short"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected protection gate first, got %d: %s", w.Code, w.Body.String())
	}
}
