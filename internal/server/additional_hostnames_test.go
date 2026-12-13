package server

import (
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdditionalHostnameAdministration(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"})
	if err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	var session *http.Cookie
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	path := "/api/admin/system/additional-hostnames"
	put := func(body string, want int) {
		t.Helper()
		w := call("PUT", path, body)
		if w.Code != want {
			t.Fatalf("got %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	put(`{"additional_hostnames":"box.example"}`, 409)
	if w := call("PUT", "/api/admin/password", `{"current_password":"","new_password":"a-safe-admin-password1"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	put(`{"additional_hostnames":"box.example"}`, 401)
	w := call("POST", "/api/admin/login", `{"password":"a-safe-admin-password1"}`)
	for _, c := range w.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			session = c
		}
	}
	if session == nil {
		t.Fatal("no session", w.Code, w.Body.String())
	}
	put(`{"additional_hostnames":"*.example"}`, 400)
	put(`{}`, 400)
	put(`{"additional_hostnames":" Box.Example.,box.example "}`, 200)
	v, err := db.LoadAdditionalHostnames()
	if err != nil || strings.Join(v, ", ") != "box.example" {
		t.Fatal(v, err)
	}
	put(`{"additional_hostnames":""}`, 200)
	v, err = db.LoadAdditionalHostnames()
	if err != nil || len(v) != 0 {
		t.Fatal(v, err)
	}
}
