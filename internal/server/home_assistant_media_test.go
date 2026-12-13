package server

import (
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHAMediaScopesAndConfiguredFolders(t *testing.T) {
	a, _ := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a.Store = db
	cfg := testBoxSettings()
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	a.HAV1, err = NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	token := func(id string, scopes []string) string {
		a.HAV1.lastStart = time.Time{}
		a.HAV1.arm()
		p, c, e := a.HAV1.start(id, "test", scopes)
		if e != nil {
			t.Fatal(e)
		}
		tok, _, e := a.HAV1.confirm(p, id, c)
		if e != nil {
			t.Fatal(e)
		}
		return tok
	}
	reader := token("media-reader", []string{"read"})
	controller := token("media-control", []string{"read", "control"})
	mux := http.NewServeMux()
	a.registerHAMediaRoutes(mux)
	call := func(method, path, body, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://box/api/ha/v1/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "media/browse", "", ""); w.Code != 401 {
		t.Fatalf("auth %d", w.Code)
	}
	w := call("GET", "media/browse?parent=root&offset=0", "", reader)
	var result struct {
		Items []haMediaItem `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 1 {
		t.Fatalf("browse %d %s", w.Code, w.Body.String())
	}
	album := result.Items[0]
	if !album.CanExpand || !validHAMediaID(album.ID) || strings.Contains(w.Body.String(), "track.wav") {
		t.Fatal(w.Body.String())
	}
	w = call("GET", "media/browse?parent="+album.ID, "", reader)
	result.Items = nil
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 1 {
		t.Fatal(w.Body.String())
	}
	body := `{"id":"` + result.Items[0].ID + `","parent":"` + album.ID + `"}`
	if w = call("POST", "media/play", body, reader); w.Code != 403 {
		t.Fatalf("read only %d", w.Code)
	}
	if w = call("POST", "media/play", body, controller); w.Code != 200 {
		t.Fatalf("play %d %s", w.Code, w.Body.String())
	}
	cfg.ParentalControl.Enabled = true
	cfg.ParentalControl.BlockedProviders = []string{"local-library"}
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if w = call("POST", "media/play", body, controller); w.Code != 404 {
		t.Fatalf("blocked stale media %d", w.Code)
	}
	for _, path := range []string{"media/browse?parent=../foo", "media/browse?offset=-1", "media/browse?offset=1000001"} {
		if w = call("GET", path, "", reader); w.Code != 400 {
			t.Fatalf("invalid %s %d", path, w.Code)
		}
	}
	if w = call("GET", "providers/status", "", ""); w.Code != 401 {
		t.Fatalf("provider auth %d", w.Code)
	}
}
