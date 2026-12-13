package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func libraryManageFixture(t *testing.T) (*API, string, string) {
	t.Helper()
	root := t.TempDir()
	album := filepath.Join(root, "Musik", "Mein Album")
	if err := os.MkdirAll(album, 0755); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{"01 Lied.mp3", "cover.jpg"} {
		if err := os.WriteFile(filepath.Join(album, filename), []byte("audio"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Folders) != 1 {
		t.Fatalf("folders=%v", lib.Folders)
	}
	return &API{Library: lib, MusicDir: root}, lib.Folders[0].ID, album
}

func TestLocalLibrarySafeFolderDelete(t *testing.T) {
	api, id, album := libraryManageFixture(t)
	physical, path, err := localDeleteFolder(api.Library, id)
	if err != nil || physical.ID != id || path != album {
		t.Fatalf("folder=%+v path=%q err=%v", physical, path, err)
	}
	v := physical
	v.Kind = "metadata-album"
	v.Relative = "@metadata/album/example"
	v.ID = "virtual-album"
	api.Library.Metadata.Playable = map[string]library.Folder{v.ID: v}
	mapped, path, err := localDeleteFolder(api.Library, v.ID)
	if err != nil || mapped.ID != id || path != album {
		t.Fatalf("virtual folder=%+v path=%q err=%v", mapped, path, err)
	}
	// A virtual collection cannot delete a larger folder with other tracks.
	v.Tracks = nil
	api.Library.Metadata.Playable[v.ID] = v
	if _, _, err = localDeleteFolder(api.Library, v.ID); err == nil {
		t.Fatal("partial virtual album was deletable")
	}
}

func TestLocalLibraryRefusesUnsafeDelete(t *testing.T) {
	cases := []struct {
		name, filename string
		directory      bool
	}{
		{"unrelated document", "secrets.pdf", false},
		{"nested folder", "Unteralbum", true},
		{"symlink", "link", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, id, album := libraryManageFixture(t)
			path := filepath.Join(album, tc.filename)
			var err error
			switch {
			case tc.directory:
				err = os.Mkdir(path, 0755)
			case tc.name == "symlink":
				err = os.Symlink(t.TempDir(), path)
			default:
				err = os.WriteFile(path, []byte("private"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = localDeleteFolder(api.Library, id); err == nil {
				t.Fatal("unsafe folder accepted")
			}
		})
	}
	api, id, _ := libraryManageFixture(t)
	f := api.Library.Folders[0]
	f.Relative = "."
	api.Library.Folders = []library.Folder{f}
	if _, _, err := localDeleteFolder(api.Library, id); err == nil {
		t.Fatal("root accepted")
	}
}

func TestLocalLibrarySearchIsLocalOnly(t *testing.T) {
	api, _, _ := libraryManageFixture(t)
	api.Library.Folders = append(api.Library.Folders, library.Folder{ID: "remote", Name: "NAS Treffer", Source: "nas"})
	found := localLibrarySearch(api.Library, "Album", 100)
	if len(found) != 1 || found[0].PlaybackTarget == nil || found[0].PlaybackTarget.Provider != "local-library" {
		t.Fatalf("search=%#v", found)
	}
	if found = localLibrarySearch(api.Library, "NAS Treffer", 100); len(found) != 0 {
		t.Fatalf("NAS shown in local search: %#v", found)
	}
}

func TestLocalLibraryDeleteRequiresPasswordAndSession(t *testing.T) {
	api, id, album := libraryManageFixture(t)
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
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	endpoint := "/api/admin/library/folders/" + id
	if w := send("DELETE", endpoint, `{"confirm":"DELETE"}`, nil); w.Code != http.StatusConflict {
		t.Fatalf("no password: %d %s", w.Code, w.Body.String())
	}
	if _, err = os.Stat(album); err != nil {
		t.Fatal(err)
	}
	hash, err := hashAdminPassword("GoodPassword123")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	if w := send("DELETE", endpoint, `{"confirm":"DELETE"}`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d %s", w.Code, w.Body.String())
	}
	login := send("POST", "/api/admin/login", `{"password":"GoodPassword123"}`, nil)
	if login.Code != 200 {
		t.Fatalf("login=%d %s", login.Code, login.Body.String())
	}
	var cookie *http.Cookie
	for _, v := range login.Result().Cookies() {
		if v.Name == adminSessionCookie {
			cookie = v
			break
		}
	}
	if cookie == nil {
		t.Fatal("no session")
	}
	if w := send("DELETE", endpoint, `{"confirm":"wrong"}`, cookie); w.Code != http.StatusBadRequest {
		t.Fatalf("missing confirmation: %d %s", w.Code, w.Body.String())
	}
	if w := send("DELETE", endpoint, `{"confirm":"DELETE"}`, cookie); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if _, err = os.Stat(album); !os.IsNotExist(err) {
		t.Fatalf("album still exists, err=%v", err)
	}
	if len(api.librarySnapshot().Folders) != 0 {
		t.Fatalf("rescan still shows removed folder")
	}
}

func TestLocalizedLocalLibraryPresentation(t *testing.T) {
	api, _, _ := libraryManageFixture(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api.Store = db
	for _, c := range []struct{ lang, track, search string }{
		{"de", "1 Titel", "1 Titel · Ordner"},
		{"en", "1 track", "1 track · Folder"},
		{"fr", "1 titre", "1 titre · Dossier"},
		{"es", "1 pista", "1 pista · Carpeta"},
		{"it", "1 brano", "1 brano · Cartella"},
		{"nl", "1 nummer", "1 nummer · Map"},
		{"sv", "1 spår", "1 spår · Mapp"},
	} {
		settings := store.BoxSettings{Language: c.lang, AdminLanguage: c.lang, Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		item, ok := api.selectedLocalPathItem("Musik/Mein Album")
		if !ok || item.Subtitle != c.track {
			t.Errorf("%s: selected media got %q; want %q", c.lang, item.Subtitle, c.track)
		}
		found := localLibrarySearch(api.Library, "Album", 100, c.lang)
		if len(found) != 1 || found[0].Subtitle != c.search {
			t.Errorf("%s: localized search mismatch", c.lang)
		}
	}
}
