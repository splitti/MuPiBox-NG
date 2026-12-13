package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticsRedactsSensitiveValues(t *testing.T) {
	examples := map[string][]string{
		`ready, device_name="Example Box" device_id=private-device-123`:       {"Example Box", "private-device-123"},
		`ready, device_name=Example Living Room device_id=private-device-456`: {"Example Living Room", "private-device-456"},
		`logged in as example-user`:                                           {"example-user"},
		`ssid="DemoNet0 02De" user_name=Olli`:                                 {"DemoNet0 02De", "Olli"},
		`password="my secret" token=supersecret api_key=ABC`:                  {"my", "secret", "supersecret", "ABC"},
		`host 192.168.249.85 MAC aa:bb:cc:dd:ee:ff IPv6 fe80::1234`:             {"192.168.249.85", "aa:bb:cc:dd:ee:ff", "fe80::1234"},
		`email olli@example.com path /home/olli/mupibox/config`:               {"olli@example.com", "/home/olli"},
		`fetch https://service.example/path?token=private123`:                 {"service.example", "private123"},
	}
	for input, secrets := range examples {
		got := redactDiagnosticText(input)
		for _, secret := range secrets {
			if strings.Contains(got, secret) {
				t.Errorf("redaction missed %q in %q => %q", secret, input, got)
			}
		}
	}
}

func TestDiagnosticsJournalTimeWindowAndRedaction(t *testing.T) {
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	payload, _ := json.Marshal(diagnosticJournal{Persistent: true, Entries: []diagnosticJournalEntry{
		{Time: now.Add(-65 * time.Minute).UnixMilli(), Source: "player", Message: "old 192.168.1.7"},
		{Time: now.Add(-5 * time.Minute).UnixMilli(), Source: "player", Message: "token=PrivateSecret login 192.168.1.8"},
	}})
	output := diagnosticLogText(payload, now.Add(-60*time.Minute), now)
	if strings.Contains(output, "old ") || strings.Contains(output, "192.168.") || strings.Contains(output, "PrivateSecret") {
		t.Fatalf("unsafe log: %q", output)
	}
	if !strings.Contains(output, "login [IP]") {
		t.Fatalf("missing recent event: %q", output)
	}
}

func TestDiagnosticsRejectsInvalidJSON(t *testing.T) {
	output := diagnosticLogText([]byte("not json"), time.Now().Add(-time.Hour), time.Now())
	if !strings.Contains(output, "nicht gelesen") {
		t.Fatalf("unexpected: %q", output)
	}
}

func TestDiagnosticsExportRequiresAdminAndProducesZip(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Version: "0.2.0-alpha.12"}
	handler := api.Handler()
	call := func(method, url, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	path := "/api/admin/diagnostics/export?minutes=15"
	if rec := call(http.MethodGet, path, "", nil); rec.Code != http.StatusConflict {
		t.Fatalf("initial password check: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPut, "/api/admin/password", `{"current_password":"","new_password":"a-safe-admin-password1"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("set password: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, path, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized: %d", rec.Code)
	}
	login := call(http.MethodPost, "/api/admin/login", `{"password":"a-safe-admin-password1"}`, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("login: %d", login.Code)
	}
	var cookie *http.Cookie
	for _, c := range login.Result().Cookies() {
		if c.Name == adminSessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing session cookie")
	}
	if rec := call(http.MethodGet, "/api/admin/diagnostics/export?minutes=999", "", cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid range: %d", rec.Code)
	}
	rec := call(http.MethodGet, path, "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/zip" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("download headers: %v", rec.Header())
	}
	archive, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	for _, f := range archive.File {
		files[f.Name] = true
	}
	for _, name := range []string{"README.txt", "system-info.txt", "logs/player.log", "logs/network.log", "logs/kernel.log"} {
		if !files[name] {
			t.Errorf("missing %s", name)
		}
	}
}
