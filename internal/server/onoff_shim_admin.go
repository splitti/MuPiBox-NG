package server

import (
	"net/http"
	"os"
	"strings"

	"mupibox/internal/bootconfig"
	"mupibox/internal/onoffshim"
)

// onOffShimStatus is GET /api/admin/onoff-shim: the OnOff SHIM's two
// config.txt lines (the same status view as the MuPiHAT core) and whether
// the running kernel has loaded them.
type onOffShimStatus struct {
	Enabled        bool                    `json:"enabled"`
	Configured     bool                    `json:"configured"`
	Active         bool                    `json:"active"` // button on GPIO17 and power cut on GPIO4 loaded
	RebootRequired bool                    `json:"reboot_required"`
	ConfigPath     string                  `json:"config_path,omitempty"`
	Lines          []bootconfig.LineStatus `json:"lines"`
	Conflicts      []bootconfig.LineStatus `json:"conflicts"`
	Button         *powerButtonDevice      `json:"button"`
	PowerCutGPIO   int                     `json:"power_cut_gpio"`
}

func (a *API) collectOnOffShimStatus() onOffShimStatus {
	path := mupihatCoreConfigPath()
	var lines []string
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			lines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		}
	}
	statuses := bootconfig.ComputeStatus(lines, onoffshim.ConfigBeginMarker, onoffshim.ConfigEndMarker, onoffshim.ConfigLines)
	status := onOffShimStatus{
		Enabled:    a.standbySettings().OnOffShim.Enabled,
		Configured: bootconfig.Configured(statuses),
		ConfigPath: path,
		Lines:      statuses,
		Conflicts:  bootconfig.Conflicts(statuses),
		Button:     findPowerButton(),
	}
	cutGPIO, cut := powerCutGPIO(deviceTreeRoot)
	if cut {
		status.PowerCutGPIO = cutGPIO
	}
	status.Active = status.Button != nil && status.Button.GPIO == 17 && cut && cutGPIO == 4
	status.RebootRequired = status.Configured && path != "" && !status.Active
	return status
}

func (a *API) registerOnOffShimRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/onoff-shim", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.collectOnOffShimStatus())
	})
}
