package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestLocalRequestHost(t *testing.T) {
	allowed := []string{
		"", "192.168.249.85", "192.168.249.85:8090", "[::1]:8090", "[fe80::1%25eth0]:8090", "::1",
		"localhost:8090", "mupibox", "mupibox-test:8090", "MuPiBox-Test.local.", "mupibox.local:8090",
		"mupibox.fritz.box", "box.home.arpa", "box.lan:8090", "box.internal", "app.localhost",
	}
	for _, host := range allowed {
		if !localRequestHost(host) {
			t.Errorf("LAN host %q was rejected", host)
		}
	}
	rejected := []string{
		"attacker.example", "attacker.example:8090", "ATTACKER.EXAMPLE.", "192.168.249.85.nip.io",
		"local.attacker.example", "mupibox.local.attacker.example", "fritz.box.attacker.example", ":8090",
	}
	for _, host := range rejected {
		if localRequestHost(host) {
			t.Errorf("public host %q was accepted", host)
		}
	}
}

// A DNS-rebinding page is same-origin with its own public hostname, so the
// Origin==Host check passes. Without an Admin password it could otherwise
// read the configuration backup or claim the box by setting a password.
func TestRejectForeignHostsBlocksDNSRebinding(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
	if _, err = db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	handler := RejectForeignHosts((&API{Store: db}).Handler())
	call := func(method, host, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	const rebound = "rebind.attacker.example:8090"
	if w := call(http.MethodGet, rebound, "/api/admin/backup", ""); w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("rebinding page read the backup: status=%d", w.Code)
	}
	if w := call(http.MethodPut, rebound, "/api/admin/password", `{"current_password":"","new_password":"attacker-chosen-1"}`); w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("rebinding page reached the password route: status=%d body=%s", w.Code, w.Body.String())
	}
	if _, protected, _ := db.LoadAdminPasswordHash(); protected {
		t.Fatal("rebinding page set the Admin password")
	}

	for _, host := range []string{"192.168.249.85:8090", "mupibox-test.local:8090", "127.0.0.1:8090"} {
		if w := call(http.MethodGet, host, "/api/admin/auth", ""); w.Code != http.StatusOK {
			t.Fatalf("LAN host %q blocked: status=%d body=%s", host, w.Code, w.Body.String())
		}
	}
}

func TestAdditionalHostnamesExactAllowlist(t *testing.T) {
	handler := RejectForeignHosts(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), "box.heim.example", "music.example")
	for _, host := range []string{"box.heim.example", "BOX.HEIM.EXAMPLE.:8090", "music.example:80", "127.0.0.1", "box.local"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 204 {
			t.Errorf("blocked %s: %d", host, w.Code)
		}
	}
	for _, host := range []string{"other.heim.example", "sub.box.heim.example", "box.heim.example.attacker.example", "box.heim.example%bad", "[box.heim.example]", "attacker.example"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 421 {
			t.Errorf("allowed %s: %d", host, w.Code)
		}
	}
}
