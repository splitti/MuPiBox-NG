package server

// Which screen the touchscreen UI appears on (NG#27). The choice is a file next
// to the database; scripts/ui-start.sh applies it when the UI starts, and only
// if the chosen screen is connected.

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const displayOutputFile = "display-output"

var displayOutputConnector = regexp.MustCompile(`^(HDMI-A|DSI|DP)-[0-9]$`)

type displayOutputChoice struct {
	Mode      string `json:"mode"` // auto, single or mirror
	Connector string `json:"connector,omitempty"`
}

func readDisplayOutput(dir string) displayOutputChoice {
	raw, err := os.ReadFile(filepath.Join(dir, displayOutputFile))
	fields := strings.Fields(string(raw))
	if err != nil || len(fields) != 2 || (fields[0] != "single" && fields[0] != "mirror") || !displayOutputConnector.MatchString(fields[1]) {
		return displayOutputChoice{Mode: "auto"}
	}
	return displayOutputChoice{Mode: fields[0], Connector: fields[1]}
}

func writeDisplayOutput(dir string, v displayOutputChoice) error {
	path := filepath.Join(dir, displayOutputFile)
	if v.Mode == "auto" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if (v.Mode != "single" && v.Mode != "mirror") || !displayOutputConnector.MatchString(v.Connector) {
		return errors.New("invalid screen choice")
	}
	temporary := path + ".new"
	if err := os.WriteFile(temporary, []byte(v.Mode+" "+v.Connector+"\n"), 0644); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// mirrorableOutputs are the screens whose picture another connected screen can
// show as well. Like scripts/ui-start.sh, it needs a resolution both offer; an
// HDMI screen next to an 800x480 DSI panel gets that size.
func mirrorableOutputs(connectors []displayConnectorStatus) []string {
	const panel = "800x480"
	usable := func(c displayConnectorStatus) bool {
		return c.Connected && len(c.Modes) > 0 && displayOutputConnector.MatchString(c.ID)
	}
	follows := func(monitor, dsi displayConnectorStatus) bool {
		return strings.HasPrefix(monitor.ID, "HDMI-") && strings.HasPrefix(dsi.ID, "DSI-") && slices.Contains(dsi.Modes, panel)
	}
	out := []string{}
	for _, chosen := range connectors {
		if usable(chosen) && slices.ContainsFunc(connectors, func(other displayConnectorStatus) bool {
			if other.ID == chosen.ID || !usable(other) {
				return false
			}
			return follows(chosen, other) || follows(other, chosen) || slices.ContainsFunc(chosen.Modes, func(mode string) bool {
				return !strings.HasSuffix(mode, "i") && slices.Contains(other.Modes, mode)
			})
		}) {
			out = append(out, chosen.ID)
		}
	}
	return out
}

func (a *API) registerDisplayOutputRoutes(mux *http.ServeMux, connectors func() []displayConnectorStatus) {
	answer := func(w http.ResponseWriter) {
		connected := []string{}
		all := connectors()
		for _, c := range all {
			if c.Connected && displayOutputConnector.MatchString(c.ID) && !slices.Contains(connected, c.ID) {
				connected = append(connected, c.ID)
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"choice": readDisplayOutput(a.SplashStateDir), "connected": connected, "mirrorable": mirrorableOutputs(all)})
	}
	mux.HandleFunc("GET /api/admin/display/output", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		answer(w)
	})
	mux.HandleFunc("PUT /api/admin/display/output", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.SplashStateDir == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("no state directory"))
			return
		}
		var in displayOutputChoice
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := writeDisplayOutput(a.SplashStateDir, in); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		answer(w)
	})
}
