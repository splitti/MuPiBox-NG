package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"mupibox/internal/core"
)

func TestOpticalStatusReportsPhysicalDriveWithoutLeakingOtherSources(t *testing.T) {
	api, _ := sdkTestFixture(t, []string{"optical-media"})
	scanBefore, statusBefore := scanOpticalDrives, opticalDriveState
	t.Cleanup(func() { scanOpticalDrives = scanBefore; opticalDriveState = statusBefore })
	scanOpticalDrives = func() []opticalDrive { return []opticalDrive{{ID: "sr1", Name: "USB"}} }
	opticalDriveState = func(string) string { return "ready" }
	api.Player = testPlayer(t)
	if err := api.Player.Execute(core.Command{Action: "optical", OpticalDevice: "sr1", OpticalFirst: 3, OpticalLast: 5, OpticalTrack: 4}); err != nil {
		t.Fatal(err)
	}
	invoke := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		api.handlePluginOpticalBridge(rec, httptest.NewRequest(http.MethodPost, "/api/plugin-apps/touch/test/bridge", nil), "optical.status", json.RawMessage(`{}`))
		if rec.Code != http.StatusOK {
			t.Fatalf("optical status: %d %s", rec.Code, rec.Body.String())
		}
		var data map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	playing := invoke()
	if playing["active"] != true || playing["device"] != "sr1" || playing["track"] != float64(2) {
		t.Fatalf("wrong active disc status: %#v", playing)
	}
	if err := api.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	stopped := invoke()
	if stopped["active"] != false || stopped["device"] != nil {
		t.Fatalf("stopped disc must not leak a device: %#v", stopped)
	}
}

func TestOpticalStatusStopsUnpluggedDiscAndNeverTouchesOtherMedia(t *testing.T) {
	api, _ := sdkTestFixture(t, []string{"optical-media"})
	api.Player = testPlayer(t)
	scanBefore, statusBefore := scanOpticalDrives, opticalDriveState
	t.Cleanup(func() { scanOpticalDrives = scanBefore; opticalDriveState = statusBefore })
	scanOpticalDrives = func() []opticalDrive { return []opticalDrive{{ID: "sr0", Name: "USB"}} }
	opticalDriveState = func(string) string { return "ready" }
	if err := api.Player.Execute(core.Command{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 1, OpticalLast: 2, OpticalTrack: 1}); err != nil {
		t.Fatal(err)
	}
	opticalDriveState = func(string) string { return "empty" }
	rec := httptest.NewRecorder()
	api.handlePluginOpticalBridge(rec, httptest.NewRequest(http.MethodPost, "/test", nil), "optical.status", json.RawMessage(`{}`))
	if rec.Code != 200 || api.opticalSourceOnDevice("sr0") {
		t.Fatalf("unplugged CD was not stopped: %d", rec.Code)
	}
	if err := api.Player.Execute(core.Command{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 1, OpticalLast: 2, OpticalTrack: 1}); err != nil {
		t.Fatal(err)
	}
	if err := api.Player.Execute(core.Command{Action: "optical_next", OpticalDevice: "sr1"}); err == nil {
		t.Fatal("unrelated CD drive controlled")
	}
}

func TestOpticalDriveEjectTargetsOnlySelectedDrive(t *testing.T) {
	api, _ := sdkTestFixture(t, []string{"optical-media"})
	api.Player = testPlayer(t)
	scanBefore, actionBefore := scanOpticalDrives, opticalDeviceAction
	t.Cleanup(func() { scanOpticalDrives = scanBefore; opticalDeviceAction = actionBefore })
	scanOpticalDrives = func() []opticalDrive {
		return []opticalDrive{
			{ID: "sr0", Name: "USB A"}, {ID: "sr1", Name: "USB B"},
		}
	}
	called := ""
	opticalDeviceAction = func(id, action string) error { called = id + ":" + action; return nil }
	if err := api.Player.Execute(core.Command{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 1, OpticalLast: 2, OpticalTrack: 1}); err != nil {
		t.Fatal(err)
	}
	invoke := func(device string) {
		rec := httptest.NewRecorder()
		api.handlePluginOpticalBridge(rec, httptest.NewRequest(http.MethodPost, "/test", nil), "optical.drive",
			json.RawMessage(`{"device":"`+device+`","action":"eject"}`))
		if rec.Code != 200 || called != device+":eject" {
			t.Fatalf("unexpected eject: %d %s", rec.Code, called)
		}
	}
	invoke("sr1")
	if !api.opticalSourceOnDevice("sr0") {
		t.Fatal("ejecting another drive stopped active CD")
	}
	invoke("sr0")
	if api.opticalSourceOnDevice("sr0") {
		t.Fatal("ejecting the active disc did not stop it")
	}
}
