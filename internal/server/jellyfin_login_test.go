package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJellyfinSignIn(t *testing.T) {
	var confirmed, codeOff atomic.Bool
	var device atomic.Value
	jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		id := regexp.MustCompile(`^MediaBrowser .*DeviceId="(mupibox-[0-9a-f]{24})"`).FindStringSubmatch(header)
		if id == nil || strings.Contains(header, "Token=") || r.Header.Get("X-Emby-Token") != "" {
			t.Errorf("%s: header %q", r.URL.Path, header)
		} else if known := device.Swap(id[1]); known != nil && known != id[1] {
			t.Errorf("the device id changed from %v to %s", known, id[1])
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]string
		_ = json.Unmarshal(raw, &body)
		switch r.Method + " " + r.URL.Path {
		case "POST /Users/AuthenticateByName":
			if body["Username"] != "Kind" || body["Pw"] != "geheim" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"AccessToken":"token-a","User":{"Id":"u1","Name":"Kind"}}`)
		case "POST /QuickConnect/Initiate":
			if codeOff.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"Code":"123456","Secret":"s&cret"}`)
		case "GET /QuickConnect/Connect":
			if r.URL.Query().Get("secret") != "s&cret" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]bool{"Authenticated": confirmed.Load()})
		case "POST /Users/AuthenticateWithQuickConnect":
			if body["Secret"] != "s&cret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"AccessToken":"token-b","User":{"Id":"u2","Name":"Eltern"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer jelly.Close()

	a, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "jellyfin", jelly.URL, "")
	mux := http.NewServeMux()
	a.registerExternalMediaRoutes(mux)
	a.registerJellyfinLoginRoutes(mux)
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/admin/external/jellyfin/"+path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(w, request)
		return w.Code, w.Body.String()
	}
	token := func(want string) {
		t.Helper()
		if got, _, err := db.LoadExternalProviderToken("jellyfin"); err != nil || got != want {
			t.Fatalf("token %q (%v), want %q", got, err, want)
		}
	}
	if code, _ := call("POST", "login", `{"username":"Kind","password":"geheim"}`); code != http.StatusConflict {
		t.Fatalf("without an admin password: %d", code)
	}
	hash, err := hashAdminPassword("a-long-test-password-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}

	if code, body := call("POST", "login", `{"username":"Kind","password":"falsch"}`); code != 400 || !strings.Contains(body, "jellyfin_login_refused") {
		t.Fatalf("wrong password: %d %s", code, body)
	}
	token("")
	code, body := call("POST", "login", `{"username":" Kind ","password":"geheim"}`)
	if code != 200 || !strings.Contains(body, `"user":"Kind"`) || strings.Contains(body, "token-a") {
		t.Fatalf("login: %d %s", code, body)
	}
	token("token-a")

	if _, body := call("GET", "quick-connect", ""); !strings.Contains(body, "expired") {
		t.Fatalf("no code yet: %s", body)
	}
	if code, body := call("POST", "quick-connect", ""); code != 200 || !strings.Contains(body, "123456") || strings.Contains(body, "cret") {
		t.Fatalf("code: %d %s", code, body)
	}
	if _, body := call("GET", "quick-connect", ""); !strings.Contains(body, "waiting") {
		t.Fatalf("not confirmed: %s", body)
	}
	token("token-a")
	confirmed.Store(true)
	if _, body := call("GET", "quick-connect", ""); !strings.Contains(body, "signed_in") || !strings.Contains(body, "Eltern") || strings.Contains(body, "token-b") {
		t.Fatalf("confirmed: %s", body)
	}
	token("token-b")
	if _, body := call("GET", "quick-connect", ""); !strings.Contains(body, "expired") {
		t.Fatalf("a code works once: %s", body)
	}
	call("POST", "quick-connect", "")
	a.jellyfinCode.until = time.Now().Add(-time.Second)
	if _, body := call("GET", "quick-connect", ""); !strings.Contains(body, "expired") {
		t.Fatalf("old code: %s", body)
	}
	codeOff.Store(true)
	if code, body := call("POST", "quick-connect", ""); code != 400 || !strings.Contains(body, "jellyfin_code_off") {
		t.Fatalf("switched off: %d %s", code, body)
	}
	jelly.Close()
	if code, _ := call("POST", "login", `{"username":"Kind","password":"geheim"}`); code != http.StatusBadGateway {
		t.Fatalf("server gone: %d", code)
	}
	token("token-b")
}
