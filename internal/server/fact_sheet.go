package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"mupibox/internal/netstatus"
	"mupibox/internal/store"
	"mupibox/internal/updater"
)

// The fact sheet is a short text for a question in the community chat. It is
// always German and built the same way on every box, so that helpers can read
// it quickly. It must not contain anything that identifies the box, the home
// or a person: no address, network name, box name, account or library entry.
type factSheet struct {
	Version, Channel, Model, OS, DietPi string
	Update                              updater.Status
	UpdateAt                            time.Time
	Metrics                             systemMetrics
	Connectors                          []displayConnectorStatus
	Settings                            store.BoxSettings
	Hat                                 MuPiHATStatus
	Cards                               string
	Adapters                            []netstatus.Adapter
}

var factSheetCard = regexp.MustCompile(`(?m)^\s*\d+ \[[^\]]*\]: (.+)$`)

func factSheetText(f factSheet) string {
	var b strings.Builder
	line := func(name string, parts ...string) {
		kept := []string{}
		for _, part := range parts {
			// One line per fact, whatever a device calls itself.
			if part = strings.Join(strings.Fields(redactDiagnosticText(part)), " "); part != "" {
				kept = append(kept, part)
			}
		}
		if len(kept) == 0 {
			kept = []string{"unbekannt"}
		}
		fmt.Fprintf(&b, "%s: %s\n", name, strings.Join(kept, " · "))
	}
	when := func(yes bool, text string) string {
		if yes {
			return text
		}
		return ""
	}
	gib := func(bytes uint64) string {
		return strings.Replace(fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30)), ".", ",", 1)
	}

	b.WriteString("**MuPiBox NG – Steckbrief**\n")
	line("Version", f.Version, when(f.Channel != "", "Kanal "+f.Channel))
	states := map[updater.State]string{updater.StateDone: "fertig", updater.StateFailed: "fehlgeschlagen", updater.StateRunning: "läuft"}
	if state := states[f.Update.State]; state != "" {
		line("Letztes Update", f.Update.TargetVersion, state, when(!f.UpdateAt.IsZero(), f.UpdateAt.Format("02.01.2006")))
	}
	line("Gerät", f.Model, when(f.Metrics.RAMTotalBytes > 0, gib(f.Metrics.RAMTotalBytes)+" RAM"))
	line("System", when(f.OS != "unknown", f.OS), when(f.DietPi != "unknown", "DietPi "+f.DietPi))
	m := f.Metrics
	line("Laufwerk", when(m.DiskTotalBytes >= m.DiskUsedBytes && m.DiskTotalBytes > 0, gib(m.DiskTotalBytes-m.DiskUsedBytes)+" frei von "+gib(m.DiskTotalBytes)))

	screens := []string{}
	for _, c := range f.Connectors {
		if c.Connected {
			mode := c.CurrentMode
			if mode == "" && len(c.Modes) > 0 {
				mode = c.Modes[0]
			}
			screens = append(screens, strings.TrimSpace(c.ID+" "+mode))
		}
	}
	if len(screens) == 0 {
		line("Display", "keins erkannt")
	} else {
		line("Display", append(screens, fmt.Sprintf("Drehung %d°", f.Settings.Display.NativeUIRotation))...)
	}

	cards := []string{}
	for _, match := range factSheetCard.FindAllStringSubmatch(f.Cards, -1) {
		cards = append(cards, match[1])
	}
	line("Soundkarte", cards...)
	if f.Settings.MuPiHAT.Enabled {
		battery := ""
		if f.Hat.BatteryPercent != nil {
			battery = fmt.Sprintf("Akku %d %%", *f.Hat.BatteryPercent)
		}
		line("MuPiHAT", when(!f.Hat.HardwareAvailable, "nicht erreichbar"), f.Settings.MuPiHAT.Revision, battery, when(f.Hat.Charging, "lädt"))
	}
	s := f.Settings
	hardware := []string{when(s.RFID.Enabled, "RFID "+s.RFID.SelectedReaderType), when(s.Buttons.Enabled, "Tasten"), when(s.Rotary.Enabled, "Drehregler"),
		when(s.Fan.Enabled, "Lüfter"), when(s.OnOffShim.Enabled, "OnOff SHIM"), when(s.Bluetooth.Enabled, "Bluetooth")}
	if strings.Join(hardware, "") != "" {
		line("Eingeschaltet", hardware...)
	}
	services := []string{when(s.Providers.Spotify.Enabled, "Spotify"), when(s.Providers.Audible.Enabled, "Audible"), when(s.Providers.Jellyfin.Enabled, "Jellyfin"),
		when(s.Providers.MusicAssistant.Enabled, "Music Assistant"), when(s.Providers.TIDAL.Enabled, "TIDAL")}
	if strings.Join(services, "") == "" {
		services = []string{"keine"}
	}
	line("Dienste", services...)

	network := []string{}
	for _, a := range f.Adapters {
		if a.State != "connected" || !a.Physical {
			continue
		}
		switch {
		case a.Type == "wifi" && a.WiFi != nil:
			text := strings.TrimSpace("WLAN " + a.WiFi.Band)
			if a.WiFi.SignalDBM != nil {
				text += fmt.Sprintf(" %d dBm", *a.WiFi.SignalDBM)
			}
			network = append(network, text)
		case a.Type == "ethernet":
			network = append(network, "LAN-Kabel")
		}
	}
	line("Netzwerk", network...)
	uptime := time.Duration(m.UptimeSeconds) * time.Second
	line("Zustand", when(m.TemperatureC > 0, fmt.Sprintf("%.0f °C", math.Round(m.TemperatureC))),
		when(m.UptimeSeconds > 0, fmt.Sprintf("Laufzeit %d T %d Std %d Min", int(uptime.Hours())/24, int(uptime.Hours())%24, int(uptime.Minutes())%60)))
	return b.String()
}

func (a *API) collectFactSheet(ctx context.Context) (factSheet, error) {
	settings, _, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		return factSheet{}, err
	}
	f := factSheet{
		Version: a.Version, Channel: settings.Update.Channel, Settings: settings,
		Model:   strings.Trim(readFirst("/proc/device-tree/model", "/sys/firmware/devicetree/base/model"), "\x00 \n"),
		OS:      diagnosticOSField("/etc/os-release", "PRETTY_NAME"),
		DietPi:  diagnosticDietPi(),
		Metrics: collectSystemMetrics(), Connectors: collectDisplayConnectors(),
		Cards:    readFirst("/proc/asound/cards"),
		Adapters: a.collectNetworkStatus(ctx).Adapters,
	}
	if settings.MuPiHAT.Enabled {
		f.Hat = a.MuPiHATStatus(ctx)
	}
	// A box that was never updated has no status file.
	if info, err := os.Stat(updateStatusPath); err == nil {
		if status, err := updater.NewStatusStore(updateStatusPath).Read(); err == nil {
			f.Update, f.UpdateAt = staleUpdateStatus(status, updateStatusPath, time.Now()), info.ModTime()
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return factSheet{}, err
	}
	return f, nil
}

func (a *API) serveFactSheet(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdminProtected(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	f, err := a.collectFactSheet(ctx)
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, http.StatusOK, map[string]string{"text": factSheetText(f)})
}
