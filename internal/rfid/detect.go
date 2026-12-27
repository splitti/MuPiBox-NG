package rfid

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

// CandidateReader is one device the admin portal can offer for selection.
// Detection only lists candidates; it never opens or reads from them.
type CandidateReader struct {
	DevicePath     string     `json:"device_path"`
	Name           string     `json:"name"`
	Vendor         string     `json:"vendor,omitempty"`
	Product        string     `json:"product,omitempty"`
	ReaderType     ReaderType `json:"reader_type"`
	LikelyKeyboard bool       `json:"likely_keyboard,omitempty"`
	Recommended    bool       `json:"recommended,omitempty"`
}

var eventDeviceName = regexp.MustCompile(`^event(\d+)$`)
var serialDeviceName = regexp.MustCompile(`^tty(?:USB|ACM)(\d+)$`)

// DetectCandidateReaders enumerates Linux evdev devices for the USB-HID
// keyboard-wedge path (Neuftech-style readers).
func DetectCandidateReaders(sysfsRoot string) []CandidateReader {
	entries, err := os.ReadDir(sysfsRoot)
	if err != nil {
		return nil
	}
	var out []CandidateReader
	for _, entry := range entries {
		if eventDeviceName.FindStringSubmatch(entry.Name()) == nil {
			continue
		}
		deviceDir := filepath.Join(sysfsRoot, entry.Name())
		name := strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "name")))
		// GPIO power/shutdown keys are evdev devices but not RFID readers.
		// Keep real USB keyboard-wedge readers discoverable.
		if isSystemInputControl(name) {
			continue
		}
		vendor := strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "id", "vendor")))
		product := strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "id", "product")))
		likely := looksLikeKeyboardWedge(name)
		out = append(out, CandidateReader{
			DevicePath: filepath.Join("/dev/input", entry.Name()),
			Name:       name, Vendor: vendor, Product: product,
			ReaderType:     ReaderTypeHIDKeyboardWedge,
			LikelyKeyboard: likely, Recommended: likely,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DevicePath < out[j].DevicePath })
	return out
}

// DetectPN532UARTCandidates enumerates serial devices suitable for a PN532
// in HSU/UART mode. Stable /dev/serial/by-id paths are preferred. Raw
// ttyUSB/ttyACM paths are only added when no by-id symlink points at them.
func DetectPN532UARTCandidates(serialByIDRoot, devRoot string) []CandidateReader {
	var out []CandidateReader
	represented := map[string]bool{}

	if entries, err := os.ReadDir(serialByIDRoot); err == nil {
		for _, entry := range entries {
			full := filepath.Join(serialByIDRoot, entry.Name())
			target, err := os.Readlink(full)
			if err != nil {
				continue
			}
			base := filepath.Base(target)
			if !serialDeviceName.MatchString(base) {
				continue
			}
			represented[base] = true
			name := entry.Name()
			likely := looksLikePN532Serial(name)
			out = append(out, CandidateReader{
				DevicePath:  filepath.Join("/dev/serial/by-id", entry.Name()),
				Name:        "USB-Serial · " + name,
				ReaderType:  ReaderTypePN532UART,
				Recommended: likely,
			})
		}
	}

	if entries, err := os.ReadDir(devRoot); err == nil {
		for _, entry := range entries {
			if !serialDeviceName.MatchString(entry.Name()) || represented[entry.Name()] {
				continue
			}
			out = append(out, CandidateReader{
				DevicePath: filepath.Join("/dev", entry.Name()),
				Name:       "USB-Serial · " + entry.Name(),
				ReaderType: ReaderTypePN532UART,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Recommended != out[j].Recommended {
			return out[i].Recommended
		}
		return out[i].DevicePath < out[j].DevicePath
	})
	return out
}

// GPIO UART candidates are explicit ports, not hardware identification.
// On Pi 5 /dev/serial0 may mean the separate debug header, not GPIO14/15.
func DetectPN532GPIOUARTCandidates(devRoot string) []CandidateReader {
	var out []CandidateReader
	for _, name := range []string{"serial0", "ttyAMA0", "ttyS0"} {
		if info, err := os.Stat(filepath.Join(devRoot, name)); err == nil && !info.IsDir() {
			out = append(out, CandidateReader{DevicePath: "/dev/" + name,
				Name: "PN532 GPIO UART (GPIO14/15) · " + name, ReaderType: ReaderTypePN532GPIOUART})
		}
	}
	return out
}

// SPI candidates list device nodes; no probing occurs until Connect.
func DetectPN532SPICandidates(devRoot string) []CandidateReader {
	var out []CandidateReader
	for _, name := range []string{"spidev0.0", "spidev0.1"} {
		if info, err := os.Stat(filepath.Join(devRoot, name)); err == nil && !info.IsDir() {
			out = append(out, CandidateReader{DevicePath: "/dev/" + name,
				Name: "PN532 GPIO SPI0 · " + name, ReaderType: ReaderTypePN532SPI})
		}
	}
	return out
}

// DetectPN532I2CCandidates lists I2C1 only when the service may open it,
// without touching the bus (the MuPiHAT charger may sit on it).
func DetectPN532I2CCandidates(devRoot string) []CandidateReader {
	if unix.Access(filepath.Join(devRoot, "i2c-1"), unix.R_OK|unix.W_OK) != nil {
		return nil
	}
	return []CandidateReader{{DevicePath: "/dev/i2c-1", Name: "PN532 GPIO I2C1", ReaderType: ReaderTypePN532I2C}}
}

// DetectPN5180Candidates lists SPI0 device nodes without touching the bus.
func DetectPN5180Candidates(devRoot string) []CandidateReader {
	var out []CandidateReader
	for _, name := range []string{"spidev0.0", "spidev0.1"} {
		if info, err := os.Stat(filepath.Join(devRoot, name)); err == nil && !info.IsDir() {
			out = append(out, CandidateReader{DevicePath: "/dev/" + name,
				Name: "PN5180 GPIO SPI0 · " + name, ReaderType: ReaderTypePN5180SPI})
		}
	}
	return out
}

// DetectRC522SPICandidates only lists standard SPI0 device nodes. It does
// not touch the bus; other hardware may be connected to these paths.
func DetectRC522SPICandidates(devRoot string) []CandidateReader {
	var out []CandidateReader
	for _, name := range []string{"spidev0.0", "spidev0.1"} {
		if info, err := os.Stat(filepath.Join(devRoot, name)); err == nil && !info.IsDir() {
			out = append(out, CandidateReader{DevicePath: "/dev/" + name,
				Name:       "MFRC522 / RC522 (SPI0 " + strings.TrimPrefix(name, "spidev0.") + ")",
				ReaderType: ReaderTypeRC522SPI})
		}
	}
	return out
}

func readSysfsFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func isSystemInputControl(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "gpio-keys", "gpio_keys", "power button", "sleep button", "gpio-key", "axp20x-pek":
		return true
	}
	return strings.HasPrefix(lower, "soc:shutdown_button") ||
		strings.HasPrefix(lower, "soc:power_button") ||
		strings.HasPrefix(lower, "gpio-keys") ||
		strings.HasPrefix(lower, "vc4-hdmi")
}

func looksLikeKeyboardWedge(name string) bool {
	lower := strings.ToLower(name)
	for _, hint := range []string{"rfid", "reader", "125khz", "nfc"} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func looksLikePN532Serial(name string) bool {
	lower := strings.ToLower(name)
	for _, hint := range []string{"pn532", "ch340", "ch341", "wch", "qin", "usb-serial"} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}
