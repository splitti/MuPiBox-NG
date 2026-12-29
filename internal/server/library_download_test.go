//go:build linux

package server

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

func TestLibraryDownload(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	lib := scannedLibrary(t, "Alpha/1.mp3", "Alpha/disc/2.mp3")
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"Alpha/link.mp3": outside, "Linked": filepath.Dir(outside)} {
		if err := os.Symlink(target, filepath.Join(lib.Root, name)); err != nil {
			t.Fatal(err)
		}
	}
	a := &API{Store: db, Library: lib}
	mux := http.NewServeMux()
	a.registerLibraryDownloadRoutes(mux)
	get := func(p, extra string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/admin/library/download?path="+url.QueryEscape(p)+extra, nil))
		return w
	}
	if w := get("Alpha", ""); w.Code != http.StatusConflict {
		t.Fatalf("without an admin password: %d", w.Code)
	}
	if err := db.SaveAdminPasswordHash("synthetic-hash"); err != nil {
		t.Fatal(err)
	}
	w := get("Alpha", "")
	archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(w.Code, err)
	}
	var names []string
	for _, f := range archive.File {
		names = append(names, f.Name)
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if data, _ := io.ReadAll(in); string(data) != "x" {
			t.Errorf("%s: %q", f.Name, data)
		}
		in.Close()
	}
	if len(names) != 2 || names[0] != "Alpha/1.mp3" || names[1] != "Alpha/disc/2.mp3" {
		t.Fatalf("%v", names)
	}
	if w := get("Alpha/1.mp3", ""); w.Code != http.StatusOK || w.Body.String() != "x" {
		t.Fatalf("single: %d", w.Code)
	}
	for _, p := range []string{"", "..", "Alpha/../..", "/etc", "Linked", "Linked/secret", "Alpha/link.mp3", "gone"} {
		if w := get(p, ""); w.Code < 400 {
			t.Errorf("%q: %d", p, w.Code)
		}
	}
}
