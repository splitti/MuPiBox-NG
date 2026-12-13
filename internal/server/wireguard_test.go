package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWireGuardValidationProtectionAndRedaction(t *testing.T) {
	db := systemPasswordTestStore(t)
	a := &API{Store: db}
	h := a.Handler()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	peer := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32)))
	conf := "[Interface]\nPrivateKey = " + key + "\nAddress = 10.77.0.2/32\n[Peer]\nPublicKey = " + peer + "\nAllowedIPs = 192.168.178.0/24\nEndpoint = example.net:51820\n"
	request := func(input string, cookie *http.Cookie) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"config": input})
		req := httptest.NewRequest(http.MethodPost, "https://mupibox.local/api/admin/network/wireguard/validate", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if w := request(conf, nil); w.Code != http.StatusConflict {
		t.Fatalf("unprotected: %d", w.Code)
	}
	hash, err := hashAdminPassword("admin-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	if w := request(conf, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	login := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(`{"password":"admin-password-123"}`))
	login.Header.Set("Content-Type", "application/json")
	lw := httptest.NewRecorder()
	h.ServeHTTP(lw, login)
	var cookie *http.Cookie
	for _, c := range lw.Result().Cookies() {
		if c.Name == adminSessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("login failed: %d", lw.Code)
	}
	insecure := httptest.NewRequest(http.MethodPut, "http://mupibox.local/api/admin/network/wireguard", strings.NewReader(`{"config":"secret"}`))
	insecure.Header.Set("Content-Type", "application/json")
	insecure.AddCookie(cookie)
	iw := httptest.NewRecorder()
	h.ServeHTTP(iw, insecure)
	if iw.Code != http.StatusForbidden || strings.Contains(iw.Body.String(), "secret") {
		t.Fatalf("insecure import not rejected: %d", iw.Code)
	}
	for _, test := range []struct {
		input string
		code  int
	}{{conf, 200}, {conf + "PostUp = " + key + "\n", 400}} {
		w := request(test.input, cookie)
		if w.Code != test.code {
			t.Fatalf("unexpected status: %d", w.Code)
		}
		if strings.Contains(w.Body.String(), key) || strings.Contains(w.Body.String(), peer) {
			t.Fatal("secret leaked")
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cache header missing")
		}
		if test.code == 200 && !strings.Contains(w.Body.String(), `"applied":false`) {
			t.Fatal("validation must not apply config")
		}
	}
}
