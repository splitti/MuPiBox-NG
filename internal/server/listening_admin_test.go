package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestAdminMarksAlbums(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	a := &API{Store: db, Library: scannedLibrary(t, "Alpha/1.mp3", "Beta/1.mp3")}
	mux := http.NewServeMux()
	a.registerListeningAdminRoutes(mux)
	call := func(method, url, body string) (int, []listeningAlbum) {
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out struct{ Albums []listeningAlbum }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.Albums
	}
	_, albums := call("GET", "/api/admin/listening/albums?q=alph", "")
	if len(albums) != 1 || albums[0].Name != "Alpha" || albums[0].Status != "" {
		t.Fatalf("%+v", albums)
	}
	code, albums := call("PUT", "/api/admin/listening/albums", `{"q":"alph","ids":["`+albums[0].ID+`"],"status":"completed"}`)
	if code != http.StatusOK || albums[0].Status != "completed" {
		t.Fatalf("%d %+v", code, albums)
	}
	overrides, err := db.ListeningOverridesForProfile("")
	if err != nil || overrides["local-library|local-folder|"+albums[0].ID] != "completed" {
		t.Fatalf("%v %v", overrides, err)
	}
	for name, body := range map[string]string{
		"unknown profile": `{"profile":"nobody","ids":["` + albums[0].ID + `"],"status":"completed"}`,
		"unknown album":   `{"ids":["gone"],"status":"completed"}`,
		"no album":        `{"ids":[],"status":"completed"}`,
		"bad status":      `{"ids":["` + albums[0].ID + `"],"status":"loud"}`,
	} {
		if code, _ := call("PUT", "/api/admin/listening/albums", body); code < 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
}
