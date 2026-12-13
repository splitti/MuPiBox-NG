package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestLocalMediaPathTraversalAndSymlinks(t *testing.T) {
	for _, candidate := range []string{"", ".", "..", "../private", "Musik/../private", "/etc/passwd", "Musik//Album", "Musik/.hidden", "Musik\\Album"} {
		if _, err := localMediaSafeRelative(candidate, false); err == nil {
			t.Errorf("unsafe path %q accepted", candidate)
		}
	}
	api, _, album := libraryManageFixture(t)
	root, _, err := api.openLocalMediaRoot("Musik/Mein Album", false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	folder, err := openLocalMediaDirectory(root, "Musik/Mein Album")
	if err != nil {
		t.Fatal(err)
	}
	folder.Close()
	external := t.TempDir()
	if err := os.Symlink(external, filepath.Join(album, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := openLocalMediaDirectory(root, "Musik/Mein Album/link"); err == nil {
		t.Fatal("symlink traversable")
	}
	if removed, err := removeLocalMedia(root, "Musik/Mein Album", func() error { return nil }); err == nil || removed != 0 {
		t.Fatal("recursive deletion accepted symlink")
	}

}

func TestLocalMediaCopyProtection(t *testing.T) {
	api, _, _ := libraryManageFixture(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api.Store = db
	mount := store.NASMount{ID: "nas-test", Name: "Familien NAS", Server: "nas.home", Share: "Music", AuthMode: "guest", Enabled: true,
		LocalCopies: []store.NASLocalCopy{{Path: "Audiobooks", Target: "Musik/Mein Album", Mode: "sync"}}}
	if err = db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"Musik", "Musik/Mein Album", "Musik/Mein Album/01 Lied.mp3", "musik/mein album/01 lied.mp3"} {
		protected, _, _, err := api.localMediaCopyProtection(path)
		if err != nil || !protected {
			t.Errorf("%q: protected=%t error=%v", path, protected, err)
		}
	}
	mount.LocalCopies[0].Mode = "once"
	if err = db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	if protected, _, copied, err := api.localMediaCopyProtection("Musik/Mein Album/01 Lied.mp3"); err != nil || protected || !copied {
		t.Fatalf("one-time copy media should be removable: protected=%v copied=%v error=%v", protected, copied, err)
	}
	if protected, _, _, _ := api.localMediaCopyProtection("Musik/Mein Album"); !protected {
		t.Fatal("configured one-time copy root must stay protected")
	}
}

func TestLocalMediaFileManagerRoutes(t *testing.T) {
	api, _, album := libraryManageFixture(t)
	child := filepath.Join(album, "Bonus")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "02 Lied.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	api.Store = db
	h := api.Handler()
	send := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		return response
	}
	prefix := "/api/admin/library/local-files"
	if w := send("GET", prefix+"?path=Musik", "", nil); w.Code != http.StatusConflict {
		t.Fatalf("unprotected GET=%d %s", w.Code, w.Body.String())
	}
	hash, err := hashAdminPassword("GoodPassword123")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	if w := send("DELETE", prefix+"?path=Musik%2FMein%20Album", `{"confirm":"DELETE"}`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated DELETE=%d", w.Code)
	}
	login := send("POST", "/api/admin/login", `{"password":"GoodPassword123"}`, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("login=%s", login.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range login.Result().Cookies() {
		if c.Name == adminSessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("admin cookie missing")
	}
	if w := send("GET", prefix+"?path=Musik%2FMein%20Album", "", cookie); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Bonus") {
		t.Fatalf("list=%d %s", w.Code, w.Body.String())
	}
	api.nasMediaWrites.RLock()
	response := send("DELETE", prefix+"?path=Musik%2FMein%20Album%2FBonus", `{"confirm":"DELETE"}`, cookie)
	api.nasMediaWrites.RUnlock()
	if response.Code != http.StatusConflict {
		t.Fatalf("active NAS copy status=%d", response.Code)
	}

	mount := store.NASMount{ID: "nas-test", Name: "NAS", Server: "nas.home", Share: "Music", AuthMode: "guest", Enabled: true,
		LocalCopies: []store.NASLocalCopy{{Path: "Audiobooks", Target: "Musik/Mein Album/Bonus", Mode: "sync"}}}
	if err = db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	if w := send("DELETE", prefix+"?path=Musik%2FMein%20Album%2FBonus", `{"confirm":"DELETE"}`, cookie); w.Code != http.StatusConflict {
		t.Fatalf("synced folder deletion should fail: %d %s", w.Code, w.Body.String())
	}
	if err = os.WriteFile(filepath.Join(child, nasLocalCopyManifestName), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Unconfiguring sync must make the folder removable even when a completed
	// copy left its private manifest in the directory.
	if err = db.SaveNASMounts([]store.NASMount{}); err != nil {
		t.Fatal(err)
	}
	if w := send("DELETE", prefix+"?path=Musik%2FMein%20Album%2FBonus", `{"confirm":"DELETE"}`, cookie); w.Code != http.StatusOK {
		t.Fatalf("nested delete=%d %s", w.Code, w.Body.String())
	}
	if _, err = os.Stat(child); !os.IsNotExist(err) {
		t.Fatalf("nested folder not removed: %v", err)
	}
	if w := send("DELETE", prefix+"?path=Musik%2FMein%20Album%2F01%20Lied.mp3", `{"confirm":"DELETE"}`, cookie); w.Code != http.StatusOK {
		t.Fatalf("file delete=%d %s", w.Code, w.Body.String())
	}
	if _, err = os.Stat(filepath.Join(album, "01 Lied.mp3")); !os.IsNotExist(err) {
		t.Fatalf("file still present: %v", err)
	}
	if w := send("DELETE", prefix+"?path=..%2Fsecrets", `{"confirm":"DELETE"}`, cookie); w.Code != http.StatusBadRequest {
		t.Fatalf("traversal status=%d", w.Code)
	}
}
