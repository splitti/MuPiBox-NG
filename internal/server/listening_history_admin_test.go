package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestAdminListeningHistoryResetRequiresLoginAndConfirmation(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80},
	}); err != nil {
		t.Fatal(err)
	}
	one := store.Progress{Provider: "spotify", AccountID: "user1", MediaID: "spotify:track:1", ContextID: "spotify:album:one",
		DurationMS: 100000, PositionMS: 100000, Completed: true, ContextTitle: "One"}
	two := store.Progress{Provider: "spotify", AccountID: "user2", MediaID: "spotify:track:2", ContextID: "spotify:album:two",
		DurationMS: 100000, PositionMS: 50000, ContextTitle: "Two"}
	for _, p := range []store.Progress{one, two} {
		if err := db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	a := &API{Store: db}
	h := a.Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		reply := httptest.NewRecorder()
		h.ServeHTTP(reply, req)
		return reply
	}
	if r := call("PUT", "/api/admin/password", `{"new_password":"TestAdminPassword123"}`, nil); r.Code != 200 {
		t.Fatalf("password setup: %d %s", r.Code, r.Body.String())
	}
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		path := "/api/admin/listening-history"
		if m == http.MethodPost {
			path += "/reset"
		}
		if r := call(m, path, `{"scope":"all","confirm":"RESET_LISTENING_HISTORY"}`, nil); r.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s must fail: %d %s", m, r.Code, r.Body.String())
		}
	}
	login := call("POST", "/api/admin/login", `{"password":"TestAdminPassword123"}`, nil)
	if login.Code != 200 {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range login.Result().Cookies() {
		if c.Name == adminSessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no admin cookie")
	}
	list := call("GET", "/api/admin/listening-history", "", cookie)
	if list.Code != 200 {
		t.Fatalf("list: %d %s", list.Code, list.Body.String())
	}
	var payload struct {
		Contexts []store.ListeningContext `json:"contexts"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Contexts) != 2 {
		t.Fatalf("missing contexts: %+v", payload.Contexts)
	}
	if r := call("POST", "/api/admin/listening-history/reset", `{"scope":"all"}`, cookie); r.Code != 400 {
		t.Fatalf("reset without explicit confirmation: %d", r.Code)
	}
	if r := call("POST", "/api/admin/listening-history/reset", `{"scope":"item","provider":"spotify","context_id":"spotify:album:one","confirm":"RESET_LISTENING_HISTORY"}`, cookie); r.Code != 200 {
		t.Fatalf("individual reset: %d %s", r.Code, r.Body.String())
	}
	history, err := db.ListListeningHistory()
	if err != nil || len(history) != 1 || history[0].ContextID != "spotify:album:two" {
		t.Fatalf("reset damaged unrelated listening history: %+v %v", history, err)
	}
	p, found, err := db.LoadProgress("spotify", "user1", "spotify:track:1")
	if err != nil || !found || p.PositionMS != one.PositionMS {
		t.Fatalf("resume lost: %+v %v %v", p, found, err)
	}
	if r := call("POST", "/api/admin/listening-history/reset", `{"scope":"all","provider":"spotify","confirm":"RESET_LISTENING_HISTORY"}`, cookie); r.Code != 400 {
		t.Fatalf("invalid all scope should reject provider: %d", r.Code)
	}
	if r := call("POST", "/api/admin/listening-history/reset", `{"scope":"all","confirm":"RESET_LISTENING_HISTORY"}`, cookie); r.Code != 200 {
		t.Fatalf("full reset: %d %s", r.Code, r.Body.String())
	}
	history, err = db.ListListeningHistory()
	if err != nil || len(history) != 0 {
		t.Fatalf("all reset not complete: %+v %v", history, err)
	}
	for _, p := range []store.Progress{one, two} {
		_, found, err = db.LoadProgress(p.Provider, p.AccountID, p.MediaID)
		if err != nil || !found {
			t.Fatalf("all reset erased resume for %s: %v", p.MediaID, err)
		}
	}
}
