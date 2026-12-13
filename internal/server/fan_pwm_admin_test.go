package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func fanTestSettings() store.BoxSettings {
	return store.BoxSettings{
		Fan:     store.FanSettings{Enabled: true, Pin: 13, Temp25: 45, Temp50: 55, Temp75: 65, Temp100: 75},
		Buttons: store.ButtonSettings{PowerLED: store.GPIOLEDSettings{Enabled: true, Pin: 12}},
	}
}
func TestFanPWMSettingsPermitReversedWiring(t *testing.T) {
	s := fanTestSettings()
	if err := fanPWMSettingsError(s); err != nil {
		t.Fatalf("GPIO13 fan and GPIO12 LED should be valid: %v", err)
	}
	raw := []byte("dtoverlay=gpio-shutdown,gpio_pin=17\n")
	status := collectFanPWMStatus(s, "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", raw, false)
	if !status.Supported || !status.CanEnable || status.Configured || status.FanPin != 13 || status.LEDPin != 12 {
		t.Fatalf("Reversed mapping not detected: %+v", status)
	}
	raw = append(raw, []byte(fanPWMOverlay+"\n")...)
	status = collectFanPWMStatus(s, "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", raw, false)
	if !status.Configured || !status.RebootRequired || status.CanEnable {
		t.Fatalf("reboot should be required: %+v", status)
	}
	status = collectFanPWMStatus(s, "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", raw, true)
	if status.RebootRequired || !status.Active {
		t.Fatalf("active PWM should not require reboot: %+v", status)
	}
}

func TestFanPWMPreflightBlocksConflictingUses(t *testing.T) {
	cases := map[string]func(*store.BoxSettings){
		"unsupported fan pin": func(s *store.BoxSettings) { s.Fan.Pin = 17 },
		"fan disabled":        func(s *store.BoxSettings) { s.Fan.Enabled = false },
		"same pin as LED":     func(s *store.BoxSettings) { s.Buttons.PowerLED.Pin = 13 },
		"rotary on PWM pin":   func(s *store.BoxSettings) { s.Rotary.Enabled = true; s.Rotary.ClockPin = 12 },
		"button on PWM pin":   func(s *store.BoxSettings) { s.Buttons.Enabled = true; s.Buttons.PlayPause.Pin = 12 },
		"button LED on PWM pin": func(s *store.BoxSettings) {
			s.Buttons.Enabled = true
			s.Buttons.Previous.Disabled = true
			s.Buttons.Previous.LED = store.GPIOLEDSettings{Enabled: true, Pin: 12}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s := fanTestSettings()
			change(&s)
			if err := fanPWMSettingsError(s); err == nil {
				t.Fatal("expected conflicting pin assignment to be rejected")
			}
		})
	}
	for _, model := range []string{"Raspberry Pi 5 Model B Rev 1.0", "Generic Linux Server"} {
		status := collectFanPWMStatus(fanTestSettings(), model, "/boot/firmware/config.txt", nil, false)
		if status.CanEnable || status.Supported {
			t.Fatalf("unsupported model %q accepted: %+v", model, status)
		}
	}
	status := collectFanPWMStatus(fanTestSettings(), "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", []byte("dtoverlay=pwm,pin=18\n"), false)
	if status.CanEnable || status.Reason == "" {
		t.Fatalf("conflicting overlay should block write: %+v", status)
	}
}

func TestFanPWMEndpointRequiresSavedFanAndAgent(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	handler := api.Handler()
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/admin/fan/pwm", nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `"can_enable"`) {
		t.Fatalf("status unavailable: %d %s", get.Code, get.Body.String())
	}
	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/admin/fan/pwm", strings.NewReader("{}")))
	if post.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing system agent must reject write: %d %s", post.Code, post.Body.String())
	}
}

func TestFanPWMRemovalAvailableWithoutFan(t *testing.T) {
	s := fanTestSettings()
	raw := []byte("dtoverlay=vc4-kms-v3d\n" + fanPWMBegin + "\n" + fanPWMOverlay + "\n" + fanPWMEnd + "\n")
	st := collectFanPWMStatus(s, "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", raw, true)
	if !st.CanDisable || !st.Managed || st.CanEnable {
		t.Fatalf("managed PWM must be removable: %+v", st)
	}
	s.Fan.Enabled = false
	off := collectFanPWMStatus(s, "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", raw, false)
	if !off.CanDisable || !off.Configured {
		t.Fatalf("even disabled fan can remove managed overlay: %+v", off)
	}
	external := []byte("dtoverlay=vc4-kms-v3d\n" + fanPWMOverlay + "\n")
	st = collectFanPWMStatus(s, "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", external, true)
	if st.CanDisable || st.Managed {
		t.Fatalf("external overlay is not owned by MuPiBox: %+v", st)
	}
	removed := collectFanPWMStatus(s, "Raspberry Pi 4 Model B Rev 1.5", "/boot/firmware/config.txt", []byte("dtparam=audio=on\n"), true)
	if !removed.RebootRequired || removed.Configured || removed.CanDisable {
		t.Fatalf("removal must warn about pending reboot: %+v", removed)
	}
}
func TestFanPWMRemoveEndpointUnavailableWithoutConnectivity(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	response := httptest.NewRecorder()
	api.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/api/admin/fan/pwm", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
}
