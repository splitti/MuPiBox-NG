package server

import (
	"encoding/json"
	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func webPlayerAlbumFixture(t *testing.T) (*API, string) {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, "Audio Book")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"01.wav", "02.wav", "03.wav"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	player, err := core.New(lib, &audio.Simulated{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { player.Close() })
	return &API{Player: player, Library: lib}, lib.Folders[0].ID
}

func TestWebPlayerTracksSelectCurrentAlbumAndRejectStaleRequests(t *testing.T) {
	api, folder := webPlayerAlbumFixture(t)
	h := api.Handler()
	query := func() (int, []byte) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/player-tracks", nil))
		return rec.Code, rec.Body.Bytes()
	}
	status, body := query()
	if status != 200 || !strings.Contains(string(body), `"available":false`) {
		t.Fatalf("idle track list: %d %s", status, body)
	}
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folder}); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Available bool   `json:"available"`
		FolderID  string `json:"folder_id"`
		Session   uint64 `json:"session"`
		Index     int    `json:"index"`
		Tracks    []struct {
			Index int    `json:"index"`
			Title string `json:"title"`
		} `json:"tracks"`
	}
	status, body = query()
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatal(err)
	}
	if status != 200 || !response.Available || response.FolderID != folder ||
		response.Index != 0 || len(response.Tracks) != 3 || response.Tracks[1].Title != "02" {
		t.Fatalf("unexpected title list: %d %+v", status, response)
	}
	if strings.Contains(string(body), t.TempDir()) || strings.Contains(string(body), `"path"`) {
		t.Fatal("filesystem path leaked through track list")
	}
	request := func(payload string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/library/player-track", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{}`, 400},
		{`{"folder_id":"bad","session":0,"index":1}`, 409},
		{`{"folder_id":"` + folder + `","session":0,"index":1}`, 409},
		{`{"folder_id":"` + folder + `","session":` + uintString(response.Session) + `,"index":-1}`, 400},
		{`{"folder_id":"` + folder + `","session":` + uintString(response.Session) + `,"index":999}`, 409},
	} {
		if got := request(tc.body); got != tc.want {
			t.Errorf("body %s: status %d expected %d", tc.body, got, tc.want)
		}
	}
	valid := `{"folder_id":"` + folder + `","session":` + uintString(response.Session) + `,"index":1}`
	if got := request(valid); got != 200 {
		t.Fatalf("direct title select status=%d", got)
	}
	if s := api.Player.Status(); s.Index != 1 || s.PlaybackSession != response.Session || s.FolderID != folder {
		t.Fatalf("track choice changed context unexpectedly: %+v", s)
	}
	if err := api.Player.Execute(core.Command{Action: "next"}); err != nil {
		t.Fatal(err)
	}
	if got := api.Player.Status().Index; got != 2 {
		t.Fatalf("next after title choice=%d", got)
	}
	// Direct /api/command requests cannot provide the private ExpectedSession.
	direct := httptest.NewRecorder()
	h.ServeHTTP(direct, httptest.NewRequest(http.MethodPost, "/api/command", strings.NewReader(`{"action":"select_track","folder_id":"`+folder+`","item_index":0}`)))
	if direct.Code != 400 {
		t.Fatalf("raw client bypassed session guard: %d %s", direct.Code, direct.Body.String())
	}
	// A new album start invalidates the previous session immediately.
	if err := api.Player.Execute(core.Command{Action: "folder", FolderID: folder}); err != nil {
		t.Fatal(err)
	}
	if got := request(valid); got != 409 {
		t.Fatalf("old session accepted: %d", got)
	}
}

func uintString(value uint64) string { return strconv.FormatUint(value, 10) }
