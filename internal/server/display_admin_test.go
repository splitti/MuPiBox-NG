package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestParseDisplayVideoSettings(t *testing.T) {
	got := parseDisplayVideoSettings("root=/dev/sda2 quiet video=DSI-1:800x480,rotate=90 video=HDMI-A-1:1920x1080d")
	dsi := got["DSI-1"]
	if dsi.CurrentMode != "800x480" || dsi.Rotation != 90 || !dsi.Enabled {
		t.Fatalf("unexpected DSI settings: %#v", dsi)
	}
	hdmi := got["HDMI-A-1"]
	if hdmi.CurrentMode != "1920x1080" || hdmi.Enabled {
		t.Fatalf("unexpected HDMI settings: %#v", hdmi)
	}
}

func TestParseDisplayVideoSettingsEnabledDisabledAndRecovery(t *testing.T) {
	got := parseDisplayVideoSettings("root=/dev/mmcblk0p2 video=DSI-2:720x1280d,rotate=270 video=DSI-1:720x1280e,rotate=90 video=HDMI-A-1:1920x1080D")
	if got["DSI-2"].Enabled || got["DSI-2"].CurrentMode != "720x1280" || got["DSI-2"].Rotation != 270 {
		t.Fatalf("disabled DSI parse broken: %#v", got["DSI-2"])
	}
	if !got["DSI-1"].Enabled || got["DSI-1"].CurrentMode != "720x1280" || got["DSI-1"].Rotation != 90 {
		t.Fatalf("enabled DSI parse broken: %#v", got["DSI-1"])
	}
	if !got["HDMI-A-1"].Enabled || got["HDMI-A-1"].CurrentMode != "1920x1080" {
		t.Fatalf("forced HDMI parse broken: %#v", got["HDMI-A-1"])
	}
}

func TestNativeUIRotationOnlyRotatesPortraitDSI(t *testing.T) {
	screens := []displayConnectorStatus{{ID: "DSI-1", Connected: true, Modes: []string{"720x1280"}}, {ID: "HDMI-A-1", Connected: false, Modes: []string{"1920x1080"}}}
	for _, test := range []struct {
		cmdline string
		want    int
	}{
		{"quiet video=DSI-1:720x1280@60,rotate=90", 90},
		{"quiet video=DSI-1:720x1280@60,rotate=270", 270},
		{"quiet video=DSI-1:720x1280@60,rotate=180", 180},
		{"quiet video=HDMI-A-1:1920x1080,rotate=90", 0},
		{"quiet", 0},
	} {
		if got := nativeUIRotation(test.cmdline, screens, "auto"); got != test.want {
			t.Errorf("%s: got %d want %d", test.cmdline, got, test.want)
		}
	}
	if got := nativeUIRotation("quiet", screens, "raspberry-touch-2-7"); got != 90 {
		t.Fatalf("official Touch Display 2 default landscape rotation got %d", got)
	}
	if got := nativeUIRotation("video=DSI-1:720x1280e,rotate=270", screens, "raspberry-touch-2-7"); got != 90 {
		t.Fatalf("framebuffer 270 degrees must not override known-good Qt 90 degrees, got %d", got)
	}
	screens[1].Connected = true
	if got := nativeUIRotation("video=DSI-1:720x1280,rotate=90", screens, "raspberry-touch-2-7"); got != 0 {
		t.Fatalf("must not rotate HDMI when more than one output is connected, got %d", got)
	}
	screens[1].Connected = false
	screens[0].Connected = false
	if got := nativeUIRotation("video=DSI-1:720x1280@60,rotate=90", screens, "raspberry-touch-2-7"); got != 0 {
		t.Fatalf("disconnected DSI rotated scene: %d", got)
	}
	screens[0].Connected = true
	screens[0].Modes = []string{"800x480"}
	if got := nativeUIRotation("video=DSI-1:800x480,rotate=90", screens, "raspberry-touch-2-7"); got != 0 {
		t.Fatalf("landscape DSI rotated scene: %d", got)
	}
}

func TestNativeDisplayOrientationEndpointLocalOnly(t *testing.T) {
	api := &API{}
	h := api.Handler()
	for _, tc := range []struct {
		remote string
		code   int
	}{
		{"127.0.0.1:31415", http.StatusOK},
		{"192.168.249.10:31415", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/ui/display-orientation", nil)
		req.RemoteAddr = tc.remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Fatalf("remote=%s status=%d want=%d: %s", tc.remote, w.Code, tc.code, w.Body.String())
		}
	}
}

func TestSelectedNativeUIRotationHonoursIndependentQtSettingAndBlackScreenRecovery(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	connected := []displayConnectorStatus{{ID: "DSI-2", Connected: true, Modes: []string{"720x1280"}}}
	if got := api.selectedNativeUIRotation(connected, "raspberry-touch-2-5"); got != 90 {
		t.Fatalf("expected 90° default independently of kernel: %d", got)
	}
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 12, MaxVolume: 45}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"})
	settings.Display.NativeUIRotationConfigured = true
	settings.Display.NativeUIRotation = 270
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(connected, "raspberry-touch-2-5"); got != 270 {
		t.Fatalf("explicit Qt override lost: %d", got)
	}
	settings.Display.NativeUIRotation = 0
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(connected, "raspberry-touch-2-5"); got != 0 {
		t.Fatalf("explicit portrait mode 0 lost: %d", got)
	}
	// Legacy Waveshare settings retain their previous effective rotation
	// until the administrator re-confirms the angle after the update.
	landscape := []displayConnectorStatus{{ID: "DSI-1", Connected: true, Modes: []string{"800x480"}}}
	settings.Display.NativeUIRotation = 180
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(landscape, "waveshare-5-dsi-800x480"); got != 0 {
		t.Fatalf("legacy Waveshare 180 degrees must retain old Qt 0 behaviour: %d", got)
	}
	settings.Display.NativeUIRotation = 90
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(landscape, "waveshare-5-dsi-800x480"); got != 90 {
		t.Fatalf("Waveshare 90-degree scene was unexpectedly changed: %d", got)
	}
	settings.Display.NativeUIRotation = 0
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(landscape, "waveshare-5-dsi-800x480"); got != 0 {
		t.Fatalf("landscape explicit 0 lost: %d", got)
	}
	connected[0].Connected = false // video=DSI-2:720x1280d (black screen)
	if got := api.selectedNativeUIRotation(connected, "raspberry-touch-2-5"); got != 0 {
		t.Fatalf("stored rotation must survive disabled DSI: %d", got)
	}
	settings.Display.NativeUIRotationConfigured = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(connected, "raspberry-touch-2-5"); got != 90 {
		t.Fatalf("recovery should restore 90° QML default: %d", got)
	}
	connected = append(connected, displayConnectorStatus{ID: "HDMI-A-1", Connected: true, Modes: []string{"1920x1080"}})
	if got := api.selectedNativeUIRotation(connected, "raspberry-touch-2-5"); got != 0 {
		t.Fatalf("attached HDMI must not be rotated: %d", got)
	}
}

func TestSelectedNativeUIRotationWaveshareHonoursExplicitSceneAngles(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	api := &API{Store: db}
	connectors := []displayConnectorStatus{{ID: "DSI-1", Connected: true, Modes: []string{"800x480"}}}
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 12, MaxVolume: 45},
		Display: store.DisplaySettings{Brightness: 80, UISize: "normal"},
		Theme:   "modern-dark",
	})
	settings.Display.NativeUIRotationConfigured = true
	settings.Display.NativeUIRotation = 180
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(connectors, "waveshare-5-dsi-800x480"); got != 0 {
		t.Fatalf("legacy Waveshare must not unexpectedly flip during update: got %d", got)
	}
	// Re-confirming the angle through Display Settings uses the new
	// explicit Qt policy; only then should the saved 180° reach Qt.
	settings.Display.NativeUIRotationPolicyVersion = 2
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := api.selectedNativeUIRotation(connectors, "waveshare-5-dsi-800x480"); got != 180 {
		t.Fatalf("Waveshare confirmed 180° should rotate Qt: got %d", got)
	}

	// A temporarily disabled DSI output must not erase a persisted choice.
	connectors[0].Connected = false
	if got := api.selectedNativeUIRotation(connectors, "waveshare-5-dsi-800x480"); got != 180 {
		t.Fatalf("disabled Waveshare DSI must retain explicit Qt rotation 180: %d", got)
	}
	// A connected HDMI output must never inherit a DSI setting.
	connectors = append(connectors, displayConnectorStatus{ID: "HDMI-A-1", Connected: true})
	if got := api.selectedNativeUIRotation(connectors, "waveshare-5-dsi-800x480"); got != 0 {
		t.Fatalf("connected HDMI inherited DSI rotation: %d", got)
	}
	connectors = connectors[:1]
	connectors[0].Connected = true
	for _, angle := range []int{0, 90, 180, 270} {
		settings.Display.NativeUIRotation = angle
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		if got := api.selectedNativeUIRotation(connectors, "waveshare-5-dsi-800x480"); got != angle {
			t.Errorf("Waveshare 5-inch angle %d returned %d", angle, got)
		}
	}
}

// Verify the independent Qt rotation API never requires the DietPi system
// agent and does not silently rewrite an existing framebuffer angle.
func TestDisplayUIRotationEndpointIndependentOfKMS(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 12, MaxVolume: 45},
		Display: store.DisplaySettings{Brightness: 80, UISize: "normal"},
		Theme:   "modern-dark",
	})
	settings.Display.NativeUIRotationConfigured = true
	settings.Display.NativeUIRotation = 180
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db} // no Connectivity: no system agent or KMS calls available
	handler := api.Handler()
	for _, angle := range []int{0, 90, 180, 270} {
		req := httptest.NewRequest(http.MethodPut, "/api/admin/display/ui-rotation",
			strings.NewReader(fmt.Sprintf(`{"rotation":%d}`, angle)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "reboot_required") {
			t.Fatalf("Qt angle %d: status=%d body=%s", angle, w.Code, w.Body.String())
		}
		got, exists, err := db.LoadBoxSettings()
		if err != nil || !exists || !got.Display.NativeUIRotationConfigured ||
			got.Display.NativeUIRotation != angle ||
			got.Display.NativeUIRotationPolicyVersion != 3 {
			t.Fatalf("Qt angle %d: unexpected saved state %+v (exists=%v, err=%v)", angle, got.Display, exists, err)
		}
	}
	for _, angle := range []int{-90, 45, 360} {
		req := httptest.NewRequest(http.MethodPut, "/api/admin/display/ui-rotation",
			strings.NewReader(fmt.Sprintf(`{"rotation":%d}`, angle)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid angle %d accepted: %d %s", angle, w.Code, w.Body.String())
		}
	}
}
