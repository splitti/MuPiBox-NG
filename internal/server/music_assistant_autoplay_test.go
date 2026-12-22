package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// If Music Assistant answers but does not turn off autoplay, nothing starts and
// every way to start a title says why. Other failures keep their own message.
func TestRefusedAutoplayIsExplained(t *testing.T) {
	const refused = "music_autoplay_refused"
	for _, tc := range []struct {
		name           string
		plays, refused bool
		answer         func(http.ResponseWriter)
	}{
		{"accepted", true, false, func(w http.ResponseWriter) { _, _ = w.Write([]byte("null")) }},
		{"unknown command", false, true, func(w http.ResponseWriter) { http.Error(w, "Invalid command", http.StatusBadRequest) }},
		{"server error", false, true, func(w http.ResponseWriter) { http.Error(w, "private detail", http.StatusInternalServerError) }},
		{"error inside HTTP 200", false, true, func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"message_id":"1","error_code":3,"details":"private detail"}`))
		}},
		{"login refused", false, false, func(w http.ResponseWriter) { http.Error(w, "login", http.StatusUnauthorized) }},
		{"connection lost", false, false, func(w http.ResponseWriter) {
			if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = c.Close()
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var played atomic.Int32
			ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Command string `json:"command"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				w.Header().Set("Content-Type", "application/json")
				switch request.Command {
				case "players/all":
					_, _ = w.Write([]byte(`[{"player_id":"box","name":"MuPiBox","available":true,"device_info":{"manufacturer":"MuPiBox","model":"MuPiBox NG","mac_address":"02:99:00:00:00:06"}}]`))
				case "player_queues/dont_stop_the_music":
					tc.answer(w)
				case "player_queues/play_media":
					played.Add(1)
					_, _ = w.Write([]byte("null"))
				default:
					_, _ = w.Write([]byte("null"))
				}
			}))
			t.Cleanup(ma.Close)
			api, db := externalMediaTestAPI(t)
			setExternalSettings(t, db, "music-assistant", ma.URL, "test-token")
			settings, _, err := db.LoadBoxSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.Providers.MusicAssistant.PlayerID = musicAssistantLocalPlayerID
			settings.Services.Sendspin.Enabled = true
			settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
			if err := db.SaveBoxSettings(settings); err != nil {
				t.Fatal(err)
			}
			h := api.Handler()
			for path, body := range map[string]string{
				"/api/content/play":                  `{"type":"music-assistant-album","provider":"music-assistant","uri":"library://album/1"}`,
				"/api/external/music-assistant/play": `{"media_type":"album","provider_id":"1","provider_uri":"library://album/1"}`,
			} {
				before := played.Load()
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.RemoteAddr, req.Host = "127.0.0.1:4000", "127.0.0.1:8090"
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				reply, _ := io.ReadAll(rec.Body)
				if (rec.Code == http.StatusOK) != tc.plays || (played.Load() > before) != tc.plays {
					t.Fatalf("%s: HTTP %d, %d started: %s", path, rec.Code, played.Load()-before, reply)
				}
				if strings.Contains(string(reply), `"code":"`+refused+`"`) != tc.refused || strings.Contains(string(reply), "private detail") {
					t.Errorf("%s: %s", path, reply)
				}
			}
		})
	}
}
