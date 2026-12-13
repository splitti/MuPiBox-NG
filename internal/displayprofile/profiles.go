package displayprofile

import "strings"

const (
	BeginMarker             = "# BEGIN MUPIBOX-NG DISPLAY PROFILE"
	EndMarker               = "# END MUPIBOX-NG DISPLAY PROFILE"
	ProfileTag              = "# profile="
	DSI0Tag                 = "# dsi0="
	LegacyWaveshareMarker   = "# MuPiBox-NG: Waveshare 5-inch 800x480 DSI"
	LegacyWaveshare43Marker = "# MuPiBox-NG: Waveshare 4.3-inch 800x480 DSI"
	LegacyWaveshareLine     = "dtoverlay=vc4-kms-dsi-7inch"
	// LegacyWaveshare43Line is what configure-waveshare-4.3-dsi.sh writes
	// after LegacyWaveshare43Marker; older installers wrote LegacyWaveshareLine.
	LegacyWaveshare43Line = "dtoverlay=vc4-kms-dsi-waveshare-800x480"
)

// legacyPanel returns the index of the panel line that belongs to the
// legacy marker at i, or -1: the next line, or the one after the KMS line
// the installer may add in between.
func legacyPanel(lines []string, i int) int {
	marker := strings.TrimSpace(lines[i])
	for j := i + 1; j < len(lines) && j <= i+2; j++ {
		line := strings.TrimSpace(lines[j])
		if line == LegacyWaveshareLine || (marker == LegacyWaveshare43Marker && line == LegacyWaveshare43Line) {
			return j
		}
		if !strings.HasPrefix(line, "dtoverlay=vc4-kms-v3d") {
			return -1
		}
	}
	return -1
}

// LegacySelection reports the profile of a display block the installers
// write without the managed BEGIN/END markers.
func LegacySelection(lines []string) (string, bool) {
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case LegacyWaveshareMarker:
			if legacyPanel(lines, i) >= 0 {
				return "waveshare-5-dsi-800x480", true
			}
		case LegacyWaveshare43Marker:
			if legacyPanel(lines, i) >= 0 {
				return "waveshare-4.3-dsi-800x480", true
			}
		}
	}
	return "", false
}

// StripLegacy removes legacy markers and their panel lines. A KMS line
// between marker and panel stays: the managed block does not carry it.
func StripLegacy(lines []string) ([]string, bool) {
	drop := map[int]bool{}
	for i, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != LegacyWaveshareMarker && trimmed != LegacyWaveshare43Marker {
			continue
		}
		drop[i] = true
		if j := legacyPanel(lines, i); j >= 0 {
			drop[j] = true
		}
	}
	if len(drop) == 0 {
		return lines, false
	}
	out := make([]string, 0, len(lines)-len(drop))
	for i, line := range lines {
		if !drop[i] {
			out = append(out, line)
		}
	}
	return out, true
}

type Profile struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer,omitempty"`
	Connection   string   `json:"connection"`
	Resolution   string   `json:"resolution,omitempty"`
	Description  string   `json:"description"`
	Overlay      string   `json:"overlay,omitempty"`
	Parameters   []string `json:"parameters,omitempty"`
	SupportsDSI0 bool     `json:"supports_dsi0,omitempty"`
	Tested       bool     `json:"tested,omitempty"`
	Recommended  bool     `json:"recommended,omitempty"`
}

var profiles = []Profile{
	{
		ID: "auto", Name: "Automatisch / Standard", Connection: "auto",
		Description: "Kein herstellerspezifisches Panel-Overlay. Für HDMI und Displays, die Linux/Raspberry Pi automatisch erkennt.",
		Recommended: true,
	},
	{
		ID: "waveshare-5-dsi-800x480", Name: "Waveshare 5\" DSI 800×480", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "800×480", Overlay: "vc4-kms-dsi-7inch", SupportsDSI0: true,
		Description: "MuPiBox-Referenzdisplay. Dieses Profil wurde auf der aktuellen 5-Zoll-DSI-Testhardware praktisch verifiziert.",
		Tested:      true, Recommended: true,
	},
	{
		ID: "raspberry-touch-7-gen1", Name: "Raspberry Pi Touch Display 7\" (1. Generation)", Manufacturer: "Raspberry Pi",
		Connection: "DSI", Resolution: "800×480", Overlay: "vc4-kms-dsi-7inch", SupportsDSI0: true,
		Description: "Explizites Profil für das originale 7-Zoll-Touchdisplay der ersten Generation.",
	},
	{
		ID: "raspberry-touch-2-5", Name: "Raspberry Pi Touch Display 2 · 5\"", Manufacturer: "Raspberry Pi",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-ili9881-5inch", SupportsDSI0: true,
		Description: "Offizielles Raspberry Pi Touch Display 2 in 5 Zoll.",
	},
	{
		ID: "raspberry-touch-2-7", Name: "Raspberry Pi Touch Display 2 · 7\"", Manufacturer: "Raspberry Pi",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-ili9881-7inch", SupportsDSI0: true,
		Description: "Offizielles Raspberry Pi Touch Display 2 in 7 Zoll.",
	},
	{
		ID: "raspberry-touch-2-10", Name: "Raspberry Pi Touch Display 2 · 10\"", Manufacturer: "Raspberry Pi",
		Connection: "DSI", Resolution: "1200×1920", Overlay: "vc4-kms-dsi-ili79600-10-1inch", SupportsDSI0: true,
		Description: "Offizielles Raspberry Pi Touch Display 2 in 10 Zoll.",
	},
	{
		ID: "waveshare-4.3-dsi-800x480", Name: "Waveshare 4.3\" DSI 800×480", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "800×480", Overlay: "vc4-kms-dsi-waveshare-800x480", SupportsDSI0: true,
		Description: "Kernelprofil für das Waveshare-DSI-Panel mit 800×480 und FT5406-kompatiblem Touch.",
	},
	{
		ID: "waveshare-7-a", Name: "Waveshare DSI 7\" A", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"7_0_inch_a"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 7.0-inch A.",
	},
	{
		ID: "waveshare-7-b", Name: "Waveshare DSI 7\" B", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"7_0_inch_b"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 7.0-inch B.",
	},
	{
		ID: "waveshare-7-c", Name: "Waveshare DSI 7\" C", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "1024×600", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"7_0_inch_c"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 7.0-inch C.",
	},
	{
		ID: "waveshare-8-a", Name: "Waveshare DSI 8\" A", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "800×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"8_0_inch_a"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 8.0-inch A (2 Lane).",
	},
	{
		ID: "waveshare-8-a-4lane", Name: "Waveshare DSI 8\" A · 4 Lane", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "800×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"8_0_inch_a_4lane"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 8.0-inch A (4 Lane).",
	},
	{
		ID: "waveshare-8-c", Name: "Waveshare DSI 8\" C · 1280×800", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "1280×800", Overlay: "vc4-kms-dsi-waveshare-panel", Parameters: []string{"8_0_inch"},
		Description: "Waveshare 8inch DSI LCD (C), SKU 23448. Am Pi 4B mit DietPi getestet (Bild, Touch und Hintergrundbeleuchtung). DSI plus 5 V/GND (MuPiHAT J2) mit Bild, Touch und Backlight getestet; keine separaten Display-SDA-/SCL-Leitungen nötig.",
		Tested: true,
	},
	{
		ID: "waveshare-8.8-a", Name: "Waveshare DSI 8.8\" A", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "480×1920", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"8_8_inch_a"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 8.8-inch A.",
	},
	{
		ID: "waveshare-9-b", Name: "Waveshare DSI 9\" B", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"9_0_inch_b"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 9.0-inch B (2 Lane).",
	},
	{
		ID: "waveshare-9-b-4lane", Name: "Waveshare DSI 9\" B · 4 Lane", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"9_0_inch_b_4lane"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 9.0-inch B (4 Lane).",
	},
	{
		ID: "waveshare-10.1-a", Name: "Waveshare DSI 10.1\" A", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "800×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"10_1_inch_a"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 10.1-inch A (2 Lane).",
	},
	{
		ID: "waveshare-10.1-a-4lane", Name: "Waveshare DSI 10.1\" A · 4 Lane", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "800×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"10_1_inch_a_4lane"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 10.1-inch A (4 Lane).",
	},
	{
		ID: "waveshare-10.1-b", Name: "Waveshare DSI 10.1\" B", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"10_1_inch_b"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 10.1-inch B (2 Lane).",
	},
	{
		ID: "waveshare-10.1-b-4lane", Name: "Waveshare DSI 10.1\" B · 4 Lane", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "720×1280", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"10_1_inch_b_4lane"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 10.1-inch B (4 Lane).",
	},
	{
		ID: "waveshare-12.3-a-4lane", Name: "Waveshare DSI 12.3\" A · 4 Lane", Manufacturer: "Waveshare",
		Connection: "DSI", Resolution: "720×1920", Overlay: "vc4-kms-dsi-waveshare-panel-v2", Parameters: []string{"12_3_inch_a_4lane"}, SupportsDSI0: true,
		Description: "Raspberry-Pi-Kernelprofil für Waveshare 12.3-inch A (4 Lane).",
	},
	{
		ID: "edatec-7-070c", Name: "EDATEC DSI 7\" 070C", Manufacturer: "EDATEC",
		Connection: "DSI", Overlay: "vc4-kms-dsi-edatec-panel-070c",
		Description: "Kernelprofil für ED-DISPR-070C / ED-DISPR5-070C / ED-DISPR4-070C.",
	},
	{
		ID: "edatec-10-101c", Name: "EDATEC DSI 10\" 101C", Manufacturer: "EDATEC",
		Connection: "DSI", Overlay: "vc4-kms-dsi-edatec-panel-101c",
		Description: "Kernelprofil für ED-DISPR-101C / ED-DISPR5-101C / ED-DISPR4-101C.",
	},
}

func List() []Profile {
	out := make([]Profile, len(profiles))
	copy(out, profiles)
	return out
}

func Get(id string) (Profile, bool) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return Profile{}, false
}

func Selection(lines []string) (id string, dsi0 bool, managed bool) {
	begin, end := -1, -1
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case BeginMarker:
			if begin == -1 {
				begin = i
			}
		case EndMarker:
			if begin != -1 && end == -1 {
				end = i
			}
		}
	}
	if begin == -1 || end <= begin {
		return "", false, false
	}
	for _, line := range lines[begin+1 : end] {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, ProfileTag) {
			id = strings.TrimSpace(strings.TrimPrefix(line, ProfileTag))
		}
		if strings.HasPrefix(line, DSI0Tag) {
			dsi0 = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(line, DSI0Tag)), "true")
		}
	}
	if _, ok := Get(id); !ok {
		return id, dsi0, true
	}
	return id, dsi0, true
}

func ConfigLines(profile Profile, dsi0 bool) []string {
	if profile.ID == "auto" || profile.Overlay == "" {
		return nil
	}
	parts := []string{profile.Overlay}
	parts = append(parts, profile.Parameters...)
	if dsi0 && profile.SupportsDSI0 {
		parts = append(parts, "dsi0")
	}
	lines := []string{"dtoverlay=" + strings.Join(parts, ",")}
	if profile.ID == "waveshare-8-c" {
		// End the panel overlay's parameter scope so later MuPiHAT dtparam
		// entries target the base device tree. Other profiles stay unchanged.
		lines = append(lines, "dtoverlay=")
	}
	return lines
}
