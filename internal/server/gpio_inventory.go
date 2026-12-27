package server

import (
	"mupibox/internal/rfid"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"mupibox/internal/onoffshim"
	"mupibox/internal/store"
)

// GPIO inventory is read-only and advisory. It cannot detect unknown wiring
// or other daemons, and never enables SPI or changes boot overlays.
type gpioAssignment struct {
	Owner string `json:"owner"`
	Kind  string `json:"kind"`
}
type gpioInventoryPin struct {
	BCM         int              `json:"bcm"`
	Physical    int              `json:"physical"`
	Status      string           `json:"status"`
	Assignments []gpioAssignment `json:"assignments"`
}
type gpioInventory struct {
	Pins       []gpioInventoryPin `json:"pins"`
	Conflicts  []int              `json:"conflicts"`
	SPIEnabled bool               `json:"spi_enabled"`
	ConfigPath string             `json:"config_path,omitempty"`
	Note       string             `json:"note"`
}

var physicalGPIO = map[int]int{2: 3, 3: 5, 4: 7, 5: 29, 6: 31, 7: 26, 8: 24, 9: 21, 10: 19, 11: 23, 12: 32, 13: 33, 14: 8, 15: 10, 16: 36, 17: 11, 18: 12, 19: 35, 20: 38, 21: 40, 22: 15, 23: 16, 24: 18, 25: 22, 26: 37, 27: 13}

func readBootGPIOConfig() (string, string) {
	path := mupihatCoreConfigPath()
	if path == "" {
		return "", ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return path, ""
	}
	return path, string(raw)
}
func bootOverlayPin(raw, name string, defaultPin int) (int, bool) {
	for _, s := range strings.Split(raw, "\n") {
		s = strings.TrimSpace(s)
		prefix := "dtoverlay=" + name
		if s != prefix && !strings.HasPrefix(s, prefix+",") {
			continue
		}
		pin := defaultPin
		if len(s) > len(prefix) {
			for _, arg := range strings.Split(strings.TrimPrefix(s, prefix+","), ",") {
				k, v, ok := strings.Cut(arg, "=")
				if !ok {
					continue
				}
				if k == "gpio_pin" || k == "gpiopin" {
					if parsed, err := strconv.Atoi(v); err == nil {
						pin = parsed
					}
				}
			}
		}
		return pin, true
	}
	return 0, false
}
func buildGPIOInventory(settings store.BoxSettings, raw, path string) gpioInventory {
	result := gpioInventory{Pins: []gpioInventoryPin{}, Conflicts: []int{}, ConfigPath: path, Note: "Configured assignments and boot overlays only; cannot detect undocumented external wiring or all other daemons."}
	claims := map[int][]gpioAssignment{}
	claim := func(pin int, owner, kind string) {
		if _, ok := physicalGPIO[pin]; ok {
			claims[pin] = append(claims[pin], gpioAssignment{Owner: owner, Kind: kind})
		}
	}
	powerOwner := "Boot-Overlay"
	shim := strings.Contains(raw, onoffshim.ConfigBeginMarker)
	if shim || settings.OnOffShim.Enabled {
		powerOwner = "OnOff SHIM"
	} else if settings.MuPiHAT.Enabled {
		powerOwner = "MuPiHAT"
	}
	off, offFound := bootOverlayPin(raw, "gpio-poweroff", 4)
	key, keyFound := bootOverlayPin(raw, "gpio-shutdown", 3)
	if offFound {
		claim(off, powerOwner+" power cut", "power")
	}
	if keyFound {
		claim(key, powerOwner+" power button", "power")
	}
	if settings.MuPiHAT.Enabled || settings.OnOffShim.Enabled {
		if !offFound {
			claim(4, powerOwner+" power cut (planned)", "power")
		}
		if !keyFound {
			claim(17, powerOwner+" power button (planned)", "power")
		}
	}
	if settings.MuPiHAT.Enabled || strings.Contains(raw, "dtparam=i2c_arm=on") || strings.Contains(raw, "dtparam=i2c1=on") {
		claim(2, "I2C SDA", "bus")
		claim(3, "I2C SCL", "bus")
	}
	if settings.MuPiHAT.AudioEnabled || strings.Contains(raw, "dtoverlay=max98357a") {
		claim(16, "MAX98357A SD_MODE", "audio")
		for _, pin := range []int{18, 19, 21} {
			claim(pin, "I2S audio", "audio")
		}
	}
	if settings.Buttons.PowerLED.Enabled {
		claim(settings.Buttons.PowerLED.Pin, "Power LED", "output")
	}
	if settings.Buttons.Enabled {
		for _, b := range []struct {
			name   string
			config store.GPIOButtonPin
		}{
			{"Play/Pause", settings.Buttons.PlayPause}, {"Previous", settings.Buttons.Previous}, {"Next", settings.Buttons.Next},
			{"Volume +", settings.Buttons.VolumeUp}, {"Volume -", settings.Buttons.VolumeDown}, {"Audio output", settings.Buttons.OutputSwitch},
		} {
			if b.config.Disabled || b.config.Pin == 0 {
				continue
			}
			claim(b.config.Pin, b.name, "button")
			if b.config.LED.Enabled {
				claim(b.config.LED.Pin, b.name+" LED", "output")
			}
		}
	}
	if p := settings.Buttons.HeadphoneDetect; !p.Disabled && p.Pin != 0 {
		claim(p.Pin, "Headphone jack detection", "input")
	}
	if settings.Rotary.Enabled {
		claim(settings.Rotary.ClockPin, "Rotary CLK", "input")
		claim(settings.Rotary.DataPin, "Rotary DT", "input")
		if settings.Rotary.PressPin != 0 && settings.Rotary.PressAction != "" && settings.Rotary.PressAction != "none" {
			claim(settings.Rotary.PressPin, "Rotary SW", "input")
		}
	}
	if settings.Fan.Enabled {
		claim(settings.Fan.Pin, "Fan", "output")
	}
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "dtparam=spi=on" {
			result.SPIEnabled = true
		}
	}
	if settings.RFID.Enabled && (settings.RFID.SelectedReaderType == "rc522-spi" || settings.RFID.SelectedReaderType == "pn532-spi" || settings.RFID.SelectedReaderType == "pn5180-spi") {
		spiOwner := "RC522 SPI0"
		if settings.RFID.SelectedReaderType == "pn532-spi" {
			spiOwner = "PN532 SPI0"
		}
		if settings.RFID.SelectedReaderType == "pn5180-spi" {
			spiOwner = "PN5180 SPI0"
			busy, reset := settings.RFID.BusyPin, settings.RFID.ResetPin
			if busy == 0 {
				busy = rfid.PN5180DefaultBusyPin
			}
			if reset == 0 {
				reset = rfid.PN5180DefaultResetPin
			}
			claim(busy, "PN5180 BUSY", "input")
			claim(reset, "PN5180 RST", "output")
		}
		for _, pin := range []int{9, 10, 11} {
			claim(pin, spiOwner, "spi")
		}
		selectPin := 8
		if settings.RFID.SelectedReaderDevicePath == "/dev/spidev0.1" {
			selectPin = 7
		}
		claim(selectPin, spiOwner+" CS", "spi")
	}
	if settings.RFID.Enabled && settings.RFID.SelectedReaderType == "pn532-i2c" {
		claim(2, "PN532 I2C SDA", "i2c")
		claim(3, "PN532 I2C SCL", "i2c")
	}
	if settings.RFID.Enabled && settings.RFID.SelectedReaderType == "pn532-gpio-uart" {
		claim(14, "PN532 UART TX", "uart")
		claim(15, "PN532 UART RX", "uart")
	}
	for _, pin := range []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27} {
		assignments := claims[pin]
		if assignments == nil {
			assignments = []gpioAssignment{}
		}
		status := "free"
		if len(assignments) > 0 {
			status = "used"
		}
		if len(assignments) > 1 {
			status = "conflict"
			result.Conflicts = append(result.Conflicts, pin)
		}
		result.Pins = append(result.Pins, gpioInventoryPin{BCM: pin, Physical: physicalGPIO[pin], Status: status, Assignments: assignments})
	}
	return result
}

func (a *API) registerGPIOInventoryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/gpio/inventory", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("settings store unavailable"))
			return
		}
		settings, _, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		path, raw := readBootGPIOConfig()
		jsonResponse(w, http.StatusOK, buildGPIOInventory(settings, raw, path))
	})
}
