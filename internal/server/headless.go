package server

import (
	"net/http"
	"os"
	"path/filepath"

	"mupibox/internal/store"
)

// defaultDeviceRoot is where displayDetected looks for a KMS/DRM device
// node in production ("/dev/dri/cardN"); DeviceRoot on API overrides it
// for tests, mirroring the injectable-root pattern already used by
// internal/server's readBatteryStatus and internal/rfid's
// DetectCandidateReaders.
const defaultDeviceRoot = "/dev"

// displayDetected reports whether any DRM/KMS display device node exists
// under root/dri -- a hardware-presence check, not a "is the touch UI
// currently running" heartbeat (see docs "Display erkannt: ja/nein"). A
// headless box (no display attached, or dietpi-display disabled) simply
// has no such node; this must never block or slow down startup.
func displayDetected(root string) bool {
	entries, err := os.ReadDir(filepath.Join(root, "dri"))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if len(entry.Name()) >= 4 && entry.Name()[:4] == "card" {
			return true
		}
	}
	return false
}

func (a *API) deviceRoot() string {
	if a.DeviceRoot != "" {
		return a.DeviceRoot
	}
	return defaultDeviceRoot
}

// HeadlessStatus is the Phase 6 diagnostics shape: whether MuPiBox-NG can
// tell a display is physically present, RFID reader connectivity plus the
// last scan, and the hardware-button configuration -- everything needed to
// confirm a headless (no display) box is still fully operational without
// ever needing to look at the touch UI itself.
type HeadlessStatus struct {
	DisplayDetected bool           `json:"display_detected"`
	RFIDEnabled     bool           `json:"rfid_enabled"`
	RFIDConnected   bool           `json:"rfid_connected"`
	RFIDLastScanUID string         `json:"rfid_last_scan_uid,omitempty"`
	ButtonsEnabled  bool           `json:"buttons_enabled"`
	ButtonsRunning  bool           `json:"buttons_running"`
	ConfiguredGPIOs map[string]int `json:"configured_gpios,omitempty"`
}

func (a *API) headlessStatus() HeadlessStatus {
	settings, _, _ := a.currentBoxSettingsOrDefault()
	status := HeadlessStatus{
		DisplayDetected: displayDetected(a.deviceRoot()),
		RFIDEnabled:     settings.RFID.Enabled,
		ButtonsEnabled:  settings.Buttons.Enabled,
		ButtonsRunning:  a.buttonManagerRunning(),
	}
	rfidStatus := a.rfidStatus()
	if rfidStatus.Reader != nil {
		status.RFIDConnected = rfidStatus.Reader.Status == "connected"
		status.RFIDLastScanUID = rfidStatus.Reader.LastTagUID
	}
	if settings.Buttons.Enabled {
		status.ConfiguredGPIOs = map[string]int{}
		for label, pin := range map[string]store.GPIOButtonPin{
			"play_pause": settings.Buttons.PlayPause, "previous": settings.Buttons.Previous,
			"next": settings.Buttons.Next, "volume_up": settings.Buttons.VolumeUp, "volume_down": settings.Buttons.VolumeDown,
		} {
			if !pin.Disabled && pin.Pin != 0 {
				status.ConfiguredGPIOs[label] = pin.Pin
			}
		}
	}
	return status
}

func (a *API) registerHeadlessStatusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/system/headless-status", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.headlessStatus())
	})
}
