package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStandbyPowerKeySettingHandoverReportsHostResult(t *testing.T) {
	cases := []struct {
		name        string
		response    map[string]any
		wantWarning bool
	}{
		{"success", map[string]any{"ok": true, "changed": true}, false},
		{"agent-rejected", map[string]any{"ok": false, "error": "logind reload failed"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, requests := inputLimitTestAPI(t, false, usbCProfile, 1790, tc.response)
			settings, _, err := api.Store.LoadBoxSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.Power.StandbyEnabled = true
			raw, err := json.Marshal(settings)
			if err != nil {
				t.Fatal(err)
			}
			response := ttsRequest(t, api.Handler(), "PUT", "/api/admin/settings", string(raw))
			if response.Code != 200 {
				t.Fatalf("save failed: %d %s", response.Code, response.Body.String())
			}
			var saved struct {
				RuntimeWarnings []string `json:"runtime_warnings"`
				Settings        struct {
					Power struct {
						StandbyEnabled bool `json:"standby_enabled"`
					} `json:"power"`
				} `json:"settings"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
				t.Fatal(err)
			}
			if !saved.Settings.Power.StandbyEnabled {
				t.Fatal("standby not saved")
			}
			hasWarning := false
			for _, warning := range saved.RuntimeWarnings {
				if strings.Contains(warning, "power button standby:") {
					hasWarning = true
				}
			}
			if hasWarning != tc.wantWarning {
				t.Fatalf("warnings: %v, want warning: %v", saved.RuntimeWarnings, tc.wantWarning)
			}
			select {
			case request := <-requests:
				if request["action"] != "power-key-mode" || request["enabled"] != true {
					t.Fatalf("unexpected host request: %#v", request)
				}
			case <-time.After(time.Second):
				t.Fatal("standby handover was not sent")
			}
		})
	}
}
