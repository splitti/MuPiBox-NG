package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func localUploadFixture(t *testing.T) (*API, http.Handler, *http.Cookie, string) {
	t.Helper()
	api, _, _ := libraryManageFixture(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100, UISize: "normal"},
		Theme:   "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	api.Store = db
	handler := api.Handler()
	noPassword := httptest.NewRecorder()
	handler.ServeHTTP(noPassword, httptest.NewRequest(http.MethodPost, "/api/admin/library/upload/folders", strings.NewReader("{}")))
	if noPassword.Code != http.StatusConflict {
		t.Fatalf("no password: %d %s", noPassword.Code, noPassword.Body.String())
	}
	hash, err := hashAdminPassword("GoodPassword123")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRecorder()
	loginRequest := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(`{"password":"GoodPassword123"}`))
	loginRequest.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(login, loginRequest)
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
		t.Fatal("no admin session")
	}
	return api, handler, cookie, api.Library.Root
}

func uploadTestRequest(t *testing.T, handler http.Handler, cookie *http.Cookie, method, url string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, url, bytes.NewReader(body))
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	return out
}

func TestLocalUploadWithFoldersAndRescan(t *testing.T) {
	api, handler, cookie, root := localUploadFixture(t)
	dirURL := "/api/admin/library/upload/folders"
	create := uploadTestRequest(t, handler, cookie, http.MethodPost, dirURL, []byte(`{"path":"","name":"Neue Hörspiele"}`))
	if create.Code != http.StatusCreated {
		t.Fatalf("mkdir: %d %s", create.Code, create.Body.String())
	}
	again := uploadTestRequest(t, handler, cookie, http.MethodPost, dirURL, []byte(`{"path":"","name":"Neue Hörspiele"}`))
	if again.Code != http.StatusConflict {
		t.Fatalf("duplicate folder: %d", again.Code)
	}
	child := uploadTestRequest(t, handler, cookie, http.MethodPost, dirURL, []byte(`{"path":"Neue Hörspiele","name":"Album 01"}`))
	if child.Code != http.StatusCreated {
		t.Fatalf("nested folder: %d %s", child.Code, child.Body.String())
	}
	list := uploadTestRequest(t, handler, cookie, http.MethodGet, dirURL+"?path=Neue+H%C3%B6rspiele", nil)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "Album 01") {
		t.Fatalf("list: %d %s", list.Code, list.Body.String())
	}
	url := "/api/admin/library/upload/file?path=Neue+H%C3%B6rspiele%2FAlbum+01&name=01+Folge.mp3"
	unauthed := uploadTestRequest(t, handler, nil, http.MethodPut, url, []byte("test audio"))
	if unauthed.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized: %d", unauthed.Code)
	}
	out := uploadTestRequest(t, handler, cookie, http.MethodPut, url, []byte("test audio"))
	if out.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", out.Code, out.Body.String())
	}
	saved, err := os.ReadFile(filepath.Join(root, "Neue Hörspiele", "Album 01", "01 Folge.mp3"))
	if err != nil || string(saved) != "test audio" {
		t.Fatalf("content: %q %v", saved, err)
	}
	againFile := uploadTestRequest(t, handler, cookie, http.MethodPut, url, []byte("second audio"))
	if againFile.Code != http.StatusConflict {
		t.Fatalf("overwrite accepted: %d", againFile.Code)
	}
	saved, _ = os.ReadFile(filepath.Join(root, "Neue Hörspiele", "Album 01", "01 Folge.mp3"))
	if string(saved) != "test audio" {
		t.Fatal("original overwritten")
	}
	found := false
	for _, f := range api.librarySnapshot().Folders {
		if strings.Contains(f.Relative, "Album 01") {
			found = true
		}
	}
	if !found {
		t.Fatal("upload not visible after automatic rescan")
	}
}

func TestLocalUploadRejectsUnsafeNamesAndSymlinks(t *testing.T) {
	_, handler, cookie, root := localUploadFixture(t)
	file := "/api/admin/library/upload/file?"
	for _, tc := range []struct {
		url  string
		body string
		code int
	}{
		{file + "name=..%2Fbad.mp3", "audio", 400},
		{file + "name=.secret.mp3", "audio", 400},
		{file + "name=foo.txt", "audio", 415},
		{file + "name=%5Cpath.mp3", "audio", 400},
		{file + "path=..%2Fsomewhere&name=good.mp3", "audio", 400},
		{file + "path=%2Ftmp&name=good.mp3", "audio", 400},
		{file + "name=empty.mp3", "", 400},
	} {
		w := uploadTestRequest(t, handler, cookie, http.MethodPut, tc.url, []byte(tc.body))
		if w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.url, w.Code, w.Body.String(), tc.code)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("Musik", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"outside", "alias"} {
		w := uploadTestRequest(t, handler, cookie, http.MethodPut, file+"path="+path+"&name=evil.mp3", []byte("audio"))
		if w.Code != http.StatusBadRequest {
			t.Errorf("symlink %s accepted: %d %s", path, w.Code, w.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.mp3")); !os.IsNotExist(err) {
		t.Fatalf("escaped library: %v", err)
	}
	list := uploadTestRequest(t, handler, cookie, http.MethodGet, "/api/admin/library/upload/folders", nil)
	if list.Code != 200 || strings.Contains(list.Body.String(), "outside") || strings.Contains(list.Body.String(), "alias") {
		t.Fatalf("unsafe list: %d %s", list.Code, list.Body.String())
	}
	w := uploadTestRequest(t, handler, cookie, http.MethodPost, "/api/admin/library/upload/folders", []byte(`{"path":"..","name":"Oops"}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("traversal mkdir: %d", w.Code)
	}
	w = uploadTestRequest(t, handler, cookie, http.MethodPost, "/api/admin/library/upload/folders", []byte(`{"name":"../Oops"}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("separator mkdir: %d", w.Code)
	}
}

func TestLocalUploadLimitAndDeferredScan(t *testing.T) {
	api, handler, cookie, root := localUploadFixture(t)
	u := "/api/admin/library/upload/file?name=Late.mp3&defer_scan=1"
	request := httptest.NewRequest(http.MethodPut, u, strings.NewReader("audio"))
	request.AddCookie(cookie)
	request.ContentLength = localUploadLimit + 1
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("large file: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(root, "Late.mp3")); !os.IsNotExist(err) {
		t.Fatal("oversized file created")
	}
	w = uploadTestRequest(t, handler, cookie, http.MethodPut, u, []byte("audio"))
	if w.Code != http.StatusCreated {
		t.Fatalf("deferred upload: %d %s", w.Code, w.Body.String())
	}
	for _, f := range api.librarySnapshot().Folders {
		if f.Relative == "." {
			t.Fatal("indexed before requested rescan")
		}
	}
	w = uploadTestRequest(t, handler, cookie, http.MethodPost, "/api/admin/library/rescan", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("rescan: %d %s", w.Code, w.Body.String())
	}
}
