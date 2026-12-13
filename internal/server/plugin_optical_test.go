package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpticalUsesLocalMusicFocusPolicy(t *testing.T) {
	if !localPlaybackActions["optical"] {
		t.Fatal("optical playback bypasses Spotify/Music Assistant arbitration")
	}
}

func TestOpticalHostBridgePermissionAndPayloadValidation(t *testing.T) {
	api, manager := sdkTestFixture(t, []string{"optical-media"})
	originalScan, originalRead := scanOpticalDrives, readOpticalDisc
	t.Cleanup(func() { scanOpticalDrives = originalScan; readOpticalDisc = originalRead })
	scanOpticalDrives = func() []opticalDrive { return []opticalDrive{{ID: "sr0", Name: "USB Disc"}} }
	readOpticalDisc = func(id string) (opticalDiscInfo, error) {
		return opticalDiscFromFrames(id, 1, 10, []int{150, 15000, 30000, 45000, 60000, 75000, 90000, 105000, 120000, 135000}, 150000)
	}
	for _, method := range []string{"optical.list", "optical.disc", "optical.play", "optical.status",
		"optical.transport", "optical.seek", "optical.drive", "optical.metadata"} {
		if got := sdkInvoke(t, api, manager, method, `{"device":"sr0"}`); got.Code != http.StatusForbidden {
			t.Fatalf("web preview could access %s: %d %s", method, got.Code, got.Body.String())
		}
	}
	cases := []struct {
		method, body string
		code         int
	}{
		{"optical.disc", `{"device":"../sda"}`, 400},
		{"optical.disc", `{"device":"sr1"}`, 404},
		{"optical.disc", `{"device":"sr0","other":"x"}`, 400},
		{"optical.disc", `{"device":"sr0"}`, 200},
		{"optical.play", `{"device":"sr0","track":20}`, 400},
		{"optical.transport", `{"action":"shutdown"}`, 400},
	}
	for _, tc := range cases {
		b, _ := json.Marshal(map[string]any{"method": tc.method, "payload": json.RawMessage(tc.body)})
		req := httptest.NewRequest("POST", "/api/plugin-apps/touch/community.tictactoe/bridge", bytes.NewReader(b))
		rec := httptest.NewRecorder()
		api.handlePluginOpticalBridge(rec, req, tc.method, json.RawMessage(tc.body))
		if rec.Code != tc.code {
			t.Errorf("%s: code %d want %d: %s", tc.method, rec.Code, tc.code, rec.Body.String())
		}
	}
}
