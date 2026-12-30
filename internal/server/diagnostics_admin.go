package server

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/logredact"
)

// Fixed allowlist: no export of settings, environment, database, or raw files.
var diagnosticSources = []string{"player", "ui", "spotify", "audio", "bluetooth", "network", "update", "agent", "kernel"}

// Run this filter BEFORE general credential redaction: quoted secrets may contain whitespace.
var diagnosticQuotedSecret = regexp.MustCompile(`(?i)\b(?:password|passwd|passphrase|psk|token|access[_-]?token|refresh[_-]?token|secret|client[_-]?secret|api[_-]?key|authorization|cookie|set-cookie)\s*[:=]\s*(?:"[^"]*"|'[^']*'|[^\s,;]+)`)

var diagnosticPatterns = []struct {
	pattern *regexp.Regexp
	replace string
}{
	{regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s"'<>]+`), "[URL]"},
	{regexp.MustCompile(`(?i)\bdevice[_-]?name\s*[:=]\s*.*$`), "[DEVICE-IDENTITY]"},
	{regexp.MustCompile(`(?i)\b(?:ssid|wifi[_-]?name|username|user[_-]?name|hostname|host_name|device[_-]?name|device[_-]?id)\s*[:=]\s*(?:"[^"]*"|'[^']*'|[^\s,;]+)`), "[IDENTITY]"},
	{regexp.MustCompile(`(?i)\blogged in as\s+.*$`), "logged in as [IDENTITY]"},
	{regexp.MustCompile(`(?i)\bssid\s+["'][^"']+["']`), "SSID [REDACTED]"},
	{regexp.MustCompile(`(?i)\b[A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,}\b`), "[EMAIL]"},
	// BlueZ writes the address of a device with underscores: dev_AA_BB_...
	{regexp.MustCompile(`(?i)(?:dev_|\b)(?:[0-9a-f]{2}[:_-]){5}[0-9a-f]{2}\b`), "[MAC]"},
	{regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`), "[IP]"},
	{regexp.MustCompile(`(?i)(?:\b[0-9a-f]{1,4}(?::[0-9a-f]{0,4}){2,}\b|::[0-9a-f]{1,4}\b)`), "[IPv6]"},
	{regexp.MustCompile(`(?i)/(?:home|root)/[^\s"']+`), "[PRIVATE-PATH]"},
}

func redactDiagnosticText(value string) string {
	value = diagnosticQuotedSecret.ReplaceAllString(strings.ToValidUTF8(value, ""), "[CREDENTIAL]")
	value = logredact.Line(value)
	for _, filter := range diagnosticPatterns {
		value = filter.pattern.ReplaceAllString(value, filter.replace)
	}
	return value
}

func diagnosticOSField(path, prefix string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "unknown"
	}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, prefix+"=") {
			return strings.Trim(strings.TrimPrefix(line, prefix+"="), "\"' ")
		}
	}
	return "unknown"
}

func diagnosticDietPi() string {
	raw, err := os.ReadFile("/boot/dietpi/.version")
	if err != nil {
		return "unknown"
	}
	parts := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		pair := strings.SplitN(line, "=", 2)
		if len(pair) == 2 {
			parts[strings.TrimSpace(pair[0])] = strings.Trim(strings.TrimSpace(pair[1]), "\"' ")
		}
	}
	if parts["G_DIETPI_VERSION_CORE"] == "" {
		return "unknown"
	}
	return parts["G_DIETPI_VERSION_CORE"] + "." + parts["G_DIETPI_VERSION_SUB"] + "." + parts["G_DIETPI_VERSION_RC"]
}

type diagnosticJournalEntry struct {
	Time     int64  `json:"t"`
	Priority int    `json:"p"`
	Source   string `json:"s"`
	Message  string `json:"m"`
}
type diagnosticJournal struct {
	Entries    []diagnosticJournalEntry `json:"entries"`
	Persistent bool                     `json:"persistent"`
	Error      string                   `json:"error"`
}

func diagnosticLogText(data []byte, since, now time.Time) string {
	var result diagnosticJournal
	if err := json.Unmarshal(data, &result); err != nil {
		return "Logdaten konnten nicht gelesen werden.\n"
	}
	lines := make([]string, 0, len(result.Entries))
	for _, entry := range result.Entries {
		stamp := time.UnixMilli(entry.Time)
		if entry.Time <= 0 || stamp.Before(since) || stamp.After(now.Add(2*time.Minute)) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s [%d] %s: %s", stamp.Format(time.RFC3339), entry.Priority, redactDiagnosticText(entry.Source), redactDiagnosticText(entry.Message)))
	}
	// Hard cap (per source); keep the newest entries.
	const limit = 200 * 1024
	used, start := 0, len(lines)
	for start > 0 {
		length := len(lines[start-1]) + 1
		if used+length > limit {
			break
		}
		used += length
		start--
	}
	var b strings.Builder
	if !result.Persistent {
		b.WriteString("Hinweis: Journal nicht dauerhaft gespeichert; ältere Boots fehlen möglicherweise.\n")
	}
	if result.Error != "" {
		b.WriteString("Journal: " + redactDiagnosticText(result.Error) + "\n")
	}
	if start > 0 {
		b.WriteString("[Ältere Meldungen wegen Größenlimit ausgelassen]\n")
	}
	if len(lines) == 0 {
		b.WriteString("Keine Meldungen im gewählten Zeitraum.\n")
	}
	for _, line := range lines[start:] {
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (a *API) diagnosticSystemInfo(start, now time.Time, minutes int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "MuPiBox NG – Diagnosebericht\nErstellt (UTC): %s\nLogzeitraum (UTC): %s bis %s (%d Minuten)\n\n", now.Format(time.RFC3339), start.Format(time.RFC3339), now.Format(time.RFC3339), minutes)
	fmt.Fprintf(&b, "MuPiBox NG: %s\nRaspberry Pi: %s\nDebian: %s (%s)\nDietPi: %s\n",
		redactDiagnosticText(a.Version), redactDiagnosticText(strings.TrimSpace(readFirst("/proc/device-tree/model", "/sys/firmware/devicetree/base/model"))),
		diagnosticOSField("/etc/os-release", "PRETTY_NAME"), diagnosticOSField("/etc/os-release", "VERSION_ID"), diagnosticDietPi())
	if status, err := os.Stat("/var/lib/dpkg/status"); err == nil {
		fmt.Fprintf(&b, "Installierter Paketstand (dpkg, Zeitpunkt): %s\n", status.ModTime().UTC().Format(time.RFC3339))
	}
	if _, preview, err := getOSPackageState(); err == nil && preview != nil {
		fmt.Fprintf(&b, "Letzte APT-Prüfung: %s\nOffene Standard-/Full-Upgrades: %d / %d\n", time.Unix(preview.CheckedAt, 0).UTC().Format(time.RFC3339), preview.Upgrade.Count, preview.FullUpgrade.Count)
	} else {
		b.WriteString("Offene Paketupdates: nicht geprüft\n")
	}
	if a.Store != nil {
		if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
			fmt.Fprintf(&b, "\nKonfigurierte Hardware (keine Geräte-IDs oder Zugangsdaten):\nMuPiHAT: %t (Audio: %t, Revision: %s)\nOnOff SHIM: %t\nRFID: %t (Typ: %s)\nBluetooth: %t\nLüfter: %t\nDisplay-Rotation: %d Grad\nUpdate-Kanal: %s\n",
				settings.MuPiHAT.Enabled, settings.MuPiHAT.AudioEnabled, redactDiagnosticText(settings.MuPiHAT.Revision),
				settings.OnOffShim.Enabled, settings.RFID.Enabled, redactDiagnosticText(settings.RFID.SelectedReaderType),
				settings.Bluetooth.Enabled, settings.Fan.Enabled, settings.Display.NativeUIRotation, redactDiagnosticText(settings.Update.Channel))
		}
	}
	if a.Store != nil {
		if readers, err := a.Store.LoadRFIDExtraReaders(); err == nil {
			for _, r := range readers {
				fmt.Fprintf(&b, "RFID-Leser %d: %s\n", r.Slot, redactDiagnosticText(r.Type))
			}
		}
	}
	b.WriteString(diagnosticBluetoothStatus())
	p := pluginPrerequisites()
	accessible := 0
	for _, device := range p.Camera.Devices {
		if device.Accessible {
			accessible++
		}
	}
	fmt.Fprintf(&b, "\nCommunity-App-Voraussetzungen (keine Kameranamen, Bilder oder USB-IDs):\nQt6 WebEngine: %t\nFFmpeg: %t\nV4L2-Geraete: %d (Zugriff: %d)\nService-Gruppe video: konfiguriert=%t, aktiv=%t\n", p.WebEngine.Installed, p.Camera.FFmpegInstalled, len(p.Camera.Devices), accessible, p.Camera.ConfiguredVideoGroup, p.Camera.ActiveVideoGroup)
	b.WriteString("\nDisplay-Modell, Audiokarte und zusätzliche Hardware bitte bei Bedarf im Bugreport ergänzen.\n")
	return b.String()
}

func (a *API) registerDiagnosticRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/diagnostics/fact-sheet", a.serveFactSheet)
	mux.HandleFunc("GET /api/admin/diagnostics/export", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		minutes, err := strconv.Atoi(r.URL.Query().Get("minutes"))
		if err != nil || (minutes != 15 && minutes != 60 && minutes != 180) {
			problem(w, http.StatusBadRequest, fmt.Errorf("minutes must be 15, 60 or 180"))
			return
		}
		now := time.Now().UTC()
		since := now.Add(-time.Duration(minutes) * time.Minute)
		ctx, cancel := context.WithTimeout(r.Context(), 65*time.Second)
		defer cancel()
		type logFile struct{ name, data string }
		files := make([]logFile, len(diagnosticSources))
		var wg sync.WaitGroup
		slots := make(chan struct{}, 3)
		for i, source := range diagnosticSources {
			wg.Add(1)
			go func(i int, source string) {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				data := "System-Agent nicht erreichbar.\n"
				if a.Connectivity != nil {
					journal, err := a.Connectivity.Journal(ctx, source, 2500, 0, "")
					if err != nil {
						data = "Journal-Abfrage fehlgeschlagen: " + redactDiagnosticText(err.Error()) + "\n"
					} else {
						data = diagnosticLogText(journal, since, now)
					}
				}
				files[i] = logFile{source + ".log", data}
			}(i, source)
		}
		wg.Wait()
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"mupibox-ng-diagnose-%s.zip\"", now.Format("20060102-150405")))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		archive := zip.NewWriter(w)
		write := func(name, contents string) {
			file, err := archive.Create(name)
			if err == nil {
				_, _ = io.WriteString(file, contents)
			}
		}
		write("README.txt", "MuPiBox NG Diagnose – lokal erzeugt, nicht automatisch hochgeladen.\nIPs, MAC-Adressen, E-Mail-Adressen, URLs und übliche Zugangsdaten werden gefiltert.\nACHTUNG: Freitext in Logs kann weitere persönliche Informationen enthalten.\nBitte ALLE Dateien vor dem Teilen prüfen. Das ZIP enthaelt nur Logs seit dem letzten Neustart. Bei aktivierter dauerhafter\nJournal-Speicherung sind aeltere Logs separat unter Protokolle abrufbar.\n")
		write("system-info.txt", a.diagnosticSystemInfo(since, now, minutes))
		for _, file := range files {
			write("logs/"+file.name, file.data)
		}
		_ = archive.Close()
	})
}
