package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHomeAssistantTestListsDevicesAndKeepsTheTokenToItsServer(t *testing.T) {
	var asked []string
	ha := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`[{"entity_id":"scene.night","state":"on","attributes":{"friendly_name":"Night"}},
			{"entity_id":"light.bed","state":"off","attributes":{"friendly_name":"Bed"}},
			{"entity_id":"lock.door","state":"locked","attributes":{}}]`))
	}))
	defer ha.Close()
	f := newBackupFixture(t)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(f.session)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, request)
		return rec
	}
	const test = "/api/admin/plugin-apps/homeassistant/test"
	rec := call("POST", test, `{"url":"`+ha.URL+`","token":"good"}`)
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, "lock.door") || strings.Index(body, "light.bed") > strings.Index(body, "scene.night") || !strings.Contains(body, `"name":"Bed"`) {
		t.Fatalf("list: %d %s", rec.Code, body)
	}
	for want, payload := range map[string]string{
		"homeassistant:token\"":      `{"url":"` + ha.URL + `","token":"bad"}`,
		"homeassistant:address":      `{"url":"http://example.com","token":"good"}`,
		"homeassistant:token_needed": `{"url":"` + ha.URL + `"}`,
		"homeassistant:unreachable":  `{"url":"http://127.0.0.1:1","token":"good"}`,
	} {
		if rec := call("POST", test, payload); !strings.Contains(rec.Body.String(), want) {
			t.Errorf("want %s: %d %s", want, rec.Code, rec.Body.String())
		}
	}
	const save = "/api/admin/plugin-apps/homeassistant"
	if rec := call("PUT", save, `{"enabled":true,"url":"`+ha.URL+`","token":"good","entities":[]}`); rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	// The stored token is used for its own server only; a final slash is the same one.
	if rec := call("PUT", save, `{"enabled":false,"url":" `+ha.URL+`/","entities":[]}`); rec.Code != 200 {
		t.Fatalf("slash: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("PUT", save, `{"enabled":true,"url":"http://example.com","entities":[]}`); !strings.Contains(rec.Body.String(), "homeassistant:address") {
		t.Errorf("address: %s", rec.Body.String())
	}
	if rec := call("POST", test, `{"url":"`+ha.URL+`/"}`); rec.Code != 200 {
		t.Fatalf("stored token: %d %s", rec.Code, rec.Body.String())
	}
	before := len(asked)
	for _, path := range []string{test, save} {
		method, payload := "POST", `{"url":"http://127.0.0.1:1"}`
		if path == save {
			method, payload = "PUT", `{"enabled":true,"url":"http://127.0.0.1:1","entities":[]}`
		}
		if rec := call(method, path, payload); !strings.Contains(rec.Body.String(), "token_needed") {
			t.Errorf("another server: %d %s", rec.Code, rec.Body.String())
		}
	}
	if cfg, err := loadChildHAConfig(); err != nil || cfg.URL != ha.URL || cfg.Token != "good" || len(asked) != before {
		t.Errorf("settings changed: %+v %v", cfg.URL, err)
	}
	// Changed while switched off: the old token does not move along.
	if rec := call("PUT", save, `{"enabled":false,"url":"http://127.0.0.1:1","entities":[]}`); rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	if cfg, err := loadChildHAConfig(); err != nil || cfg.Token != "" {
		t.Errorf("the token moved to another server: %v", err)
	}
}
