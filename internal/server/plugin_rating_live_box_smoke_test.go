package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

// Only invoked explicitly via MUPIBOX_LIVE_RATINGS_SMOKE=1 on isolated
// temp DBs, NOT against a running box process/database.
func TestRatingLiveBoxStagedEndToEnd(t *testing.T) {
	if os.Getenv("MUPIBOX_LIVE_RATINGS_SMOKE") != "1" {
		t.Skip("live smoke disabled")
	}
	hostname, _ := os.Hostname()
	t.Logf("isolated test on %s (%s); no live box service/database touched", hostname, time.Now().Format(time.RFC3339))
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	appID := "community.smoke-" + hex.EncodeToString(nonce[:5])
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	db, err := store.Open(filepath.Join(t.TempDir(), "ratings-smoke.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark"})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, RequireAdminPassword: true}
	entry := pluginapps.CatalogEntry{ID: appID, Name: "Ratings smoke test", Description: "temporary", Category: "games", Author: "MuPiBox", Version: "0.1.0", ReleaseTag: "v0.1.0-preview.3", Asset: "test.mupiapp", SHA256: strings.Repeat("a", 64), Permissions: []string{"storage"}}
	catalogJSON, _ := json.Marshal(pluginapps.Catalog{Schema: 1, Apps: []pluginapps.CatalogEntry{entry}})
	oldCatalog := newPluginAppCatalogService
	newPluginAppCatalogService = func() *pluginapps.CatalogService {
		svc := pluginapps.NewCatalogService()
		svc.Client.Transport = catalogTestTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() != "raw.githubusercontent.com" {
				return nil, fmt.Errorf("unexpected catalog host %s", req.URL.Hostname())
			}
			bytes := catalogJSON
			if strings.HasSuffix(req.URL.Path, "app-dates.json") {
				bytes = []byte(`{"schema":1,"apps":{}}`)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytesNewReader(bytes)), Header: make(http.Header)}, nil
		})
		return svc
	}
	defer func() { newPluginAppCatalogService = oldCatalog }()
	handler := api.Handler()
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
	path := "/api/admin/plugin-apps/catalog/" + appID + "/rating"
	if r := call("GET", "/api/admin/plugin-apps/catalog/ratings", "", nil); r.Code == 200 {
		t.Fatalf("anonymous access allowed")
	}
	if token, exists, err := db.GetGlobalRatingToken(); err != nil || exists || token != "" {
		t.Fatalf("token created before consent: exists=%v err=%v", exists, err)
	}
	password := "ratings-only-smoke-7"
	if r := call("PUT", "/api/admin/password", fmt.Sprintf(`{"current_password":"","new_password":"%s"}`, password), nil); r.Code != 200 {
		t.Fatalf("admin setup: %d %s", r.Code, r.Body.String())
	}
	r := call("POST", "/api/admin/login", fmt.Sprintf(`{"password":"%s"}`, password), nil)
	if r.Code != 200 {
		t.Fatalf("login: %d %s", r.Code, r.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == adminSessionCookie && c.MaxAge > 0 {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("admin cookie absent")
	}
	r = call("GET", "/api/admin/plugin-apps/catalog/ratings", "", cookie)
	if r.Code != 200 {
		t.Fatalf("global GET route: %d %s", r.Code, r.Body.String())
	}
	if token, exists, err := db.GetGlobalRatingToken(); err != nil || exists || token != "" {
		t.Fatalf("GET created token: exists=%v err=%v", exists, err)
	}
	if r = call("POST", path, `{"liked":true}`, cookie); r.Code != 400 {
		t.Fatalf("missing consent was accepted: %d", r.Code)
	}
	if token, exists, err := db.GetGlobalRatingToken(); err != nil || exists || token != "" {
		t.Fatalf("invalid click created token: exists=%v err=%v", exists, err)
	}
	t.Log("Admin authentication, public totals and consent gating PASS")
	// A failed test must not leave synthetic votes on the central server.
	var cleanupToken string
	defer func() {
		if cleanupToken == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if e := ratingRemote(ctx, "POST", communityRatingsEraseURL, map[string]any{"token": cleanupToken, "confirm_delete": true}, nil); e != nil {
			t.Errorf("cleanup on ratings server: %v", e)
		}
	}()
	doVote := func(liked bool, expected int) {
		t.Helper()
		body := fmt.Sprintf(`{"liked":%t,"accept_processing":true}`, liked)
		response := call("POST", path, body, cookie)
		if response.Code != 200 {
			t.Fatalf("vote liked=%v: %d %s", liked, response.Code, response.Body.String())
		}
		var data ratingResult
		if err := json.NewDecoder(bytes.NewReader(response.Body.Bytes())).Decode(&data); err != nil {
			t.Fatal(err)
		}
		if data.Count != expected || data.Liked != liked || data.AppID != appID {
			t.Fatalf("vote liked=%v unexpected %+v", liked, data)
		}
		token, exists, err := db.GetGlobalRatingToken()
		if err != nil || !exists || len(token) != 64 {
			t.Fatalf("local identity missing: %v %v", exists, err)
		}
		cleanupToken = token
	}
	doVote(true, 1)
	doVote(true, 1)
	r = call("GET", "/api/admin/plugin-apps/catalog/ratings", "", cookie)
	if r.Code != 200 || !strings.Contains(r.Body.String(), appID) {
		t.Fatalf("global sum not exposed: %d %s", r.Code, r.Body.String())
	}
	doVote(false, 0)
	doVote(true, 1)
	r = call("POST", "/api/admin/plugin-apps/catalog/ratings/erase", `{"confirm_delete":true}`, cookie)
	if r.Code != 200 {
		t.Fatalf("erase failed: %d %s", r.Code, r.Body.String())
	}
	if token, exists, err := db.GetGlobalRatingToken(); err != nil || exists || token != "" {
		t.Fatalf("token not cleared by erase: %v %v", exists, err)
	}
	r = call("GET", "/api/admin/plugin-apps/catalog/ratings", "", cookie)
	if r.Code != 200 {
		t.Fatalf("post-erase GET: %d %s", r.Code, r.Body.String())
	}
	var sums struct {
		Counts map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &sums); err != nil || sums.Counts[appID] != 0 {
		t.Fatalf("vote still present after erase: %v %s", err, r.Body.String())
	}
	t.Log("Real HTTPS like/duplicate/unlike/erase; temporary DB; final cleanup PASS")
}
