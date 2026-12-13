package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"mupibox/internal/bootconfig"
	"mupibox/internal/mupihat"
)

// mupihatCoreStatus is the shape both GET and PUT /api/admin/mupihat/core
// return: the same status view, whether it is a plain read or the result
// of just having written it. Deliberately reuses bootconfig.LineStatus's
// JSON shape directly (key/expected/actual/status) rather than a second,
// server-local line type -- see internal/bootconfig.
type mupihatCoreStatus struct {
	Configured     bool                    `json:"configured"`
	RebootRequired bool                    `json:"reboot_required"`
	ConfigPath     string                  `json:"config_path,omitempty"`
	Lines          []bootconfig.LineStatus `json:"lines"`
	Conflicts      []bootconfig.LineStatus `json:"conflicts"`
}

// mupihatCoreConfigPath finds the Raspberry Pi boot config, mirroring the
// two candidate paths cmd/mupibox-system-agent's setMuPiHATCoreOnHost
// tries on the real device. Returns "" on this test-host (no such file), or
// any other host without one -- callers then treat every managed line as
// missing rather than erroring, matching how GET /api/admin/audio/status
// already degrades gracefully without root or real Pi firmware.
func mupihatCoreConfigPath() string {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// i2cBusDevicePresent reports whether /dev/i2c-1 exists as a character
// device -- a cheap, root-free signal that the i2c_arm/i2c1 device-tree
// overlays are not just configured but actually active in the running
// kernel (they only take effect after a reboot). Mirrors
// collectAudioStatus's "overlay configured but card not detected" ==>
// reboot_required heuristic in audio_admin.go, applied to I2C instead of
// the ALSA card list.
func i2cBusDevicePresent() bool {
	info, err := os.Stat("/dev/i2c-1")
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func collectMuPiHATCoreStatus() mupihatCoreStatus {
	path := mupihatCoreConfigPath()
	var lines []string
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			lines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		}
	}
	statuses := bootconfig.ComputeStatus(lines, mupihat.CoreConfigBeginMarker, mupihat.CoreConfigEndMarker, mupihat.CoreConfigLines)
	configured := bootconfig.Configured(statuses)
	return mupihatCoreStatus{
		Configured:     configured,
		RebootRequired: configured && path != "" && !i2cBusDevicePresent(),
		ConfigPath:     path,
		Lines:          statuses,
		Conflicts:      bootconfig.Conflicts(statuses),
	}
}

// registerMuPiHATCoreRoutes wires the admin surface for MuPiHAT's I2C/GPIO
// core config.txt block -- see docs/mupihat.md's "Power" section.
// Deliberately separate from registerAudioRoutes'
// PUT /api/admin/audio/mupihat: CORE (I2C + the kernel-managed
// gpio-poweroff/gpio-shutdown power path) and AUDIO (the MAX98357A
// overlay) are independent device-tree blocks a box can need in any
// combination (see mupihat.CoreConfigLines/mupihatAudioOverlayLines and
// cmd/mupibox-system-agent's two separate marker-block writers), so they
// stay two separate, separately-idempotent admin actions rather than one
// that silently bundles both.
func (a *API) registerMuPiHATCoreRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/mupihat/core", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, collectMuPiHATCoreStatus())
	})

	mux.HandleFunc("PUT /api/admin/mupihat/core", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("MuPiHAT core management unavailable"))
			return
		}
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		changed, configPath, statuses, err := a.Connectivity.SetMuPiHATCore(ctx, input.Enabled)
		cancel()
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, mupihatCoreStatus{
			Configured:     bootconfig.Configured(statuses),
			RebootRequired: changed,
			ConfigPath:     configPath,
			Lines:          statuses,
			Conflicts:      bootconfig.Conflicts(statuses),
		})
	})
}
