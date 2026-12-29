package server

import (
	"errors"
	"fmt"
	"mupibox/internal/rfid"
	"net/http"
	"os"
	"slices"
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

// gpioUsers is what uses lines besides the box settings.
type gpioUsers struct {
	inputs  store.InputSettings
	readers []store.RFIDExtraReader
}

func (a *API) gpioUsers() (gpioUsers, error) {
	var u gpioUsers
	if a.Store == nil {
		return u, nil
	}
	var err error
	if u.inputs, err = a.Store.LoadInputSettings(); err != nil {
		return u, err
	}
	u.readers, err = a.Store.LoadRFIDExtraReaders()
	return u, err
}

type readerLine struct {
	pin         int
	owner, kind string
	shared      bool
}

// readerGPIO lists the lines a card reader needs.
func readerGPIO(r store.RFIDExtraReader) []readerLine {
	place := ""
	if r.Slot > 1 {
		place = fmt.Sprintf(" (reader %d)", r.Slot)
	}
	spi := func(name string) []readerLine {
		name += " SPI0"
		lines := []readerLine{{9, name + place, "spi", true}, {10, name + place, "spi", true}, {11, name + place, "spi", true}}
		cs := 8
		if r.DevicePath == "/dev/spidev0.1" {
			cs = 7
		}
		return append(lines, readerLine{cs, name + " CS" + place, "spi", false})
	}
	switch rfid.ReaderType(r.Type) {
	case rfid.ReaderTypeRC522SPI:
		return spi("RC522")
	case rfid.ReaderTypePN532SPI:
		return spi("PN532")
	case rfid.ReaderTypePN5180SPI:
		busy, reset := r.BusyPin, r.ResetPin
		if busy == 0 {
			busy = rfid.PN5180DefaultBusyPin
		}
		if reset == 0 {
			reset = rfid.PN5180DefaultResetPin
		}
		return append(spi("PN5180"), readerLine{busy, "PN5180 BUSY" + place, "input", false}, readerLine{reset, "PN5180 RST" + place, "output", false})
	case rfid.ReaderTypePN532I2C:
		return []readerLine{{2, "PN532 I2C SDA" + place, "i2c", true}, {3, "PN532 I2C SCL" + place, "i2c", true}}
	case rfid.ReaderTypePN532GPIOUART:
		return []readerLine{{14, "PN532 UART TX" + place, "uart", false}, {15, "PN532 UART RX" + place, "uart", false}}
	}
	return nil
}

// readerLineConflicts names every line of the further readers that something
// else uses as well.
func readerLineConflicts(box store.BoxSettings, users gpioUsers) map[int]string {
	box.RFID.Enabled = true
	conflicts := map[int]string{}
	inventory := bootGPIOInventory(box, users)
	for _, r := range users.readers {
		for _, line := range readerGPIO(r) {
			for _, pin := range inventory.Pins {
				if pin.BCM != line.pin || len(pin.Assignments) < 2 {
					continue
				}
				for _, used := range pin.Assignments {
					if !strings.Contains(used.Owner, line.owner) {
						conflicts[line.pin] = used.Owner
						break
					}
				}
				if conflicts[line.pin] == "" {
					conflicts[line.pin] = line.owner
				}
			}
		}
	}
	return conflicts
}

// checkReaderPins refuses a second or third reader whose lines are taken.
func (a *API) checkReaderPins(box store.BoxSettings, r store.RFIDExtraReader) error {
	if a.Store == nil {
		return nil
	}
	users, err := a.gpioUsers()
	if err != nil {
		return err
	}
	users.readers = append(slices.DeleteFunc(users.readers, func(o store.RFIDExtraReader) bool { return o.Slot == r.Slot }), r)
	conflicts := readerLineConflicts(box, users)
	for _, line := range readerGPIO(r) {
		if owner := conflicts[line.pin]; owner != "" {
			return fmt.Errorf("GPIO %d is used by %s", line.pin, owner)
		}
	}
	return nil
}

// bootGPIOConfigPath is a variable for tests only.
var bootGPIOConfigPath = mupihatCoreConfigPath

// bootGPIOInventory lists the lines used by the settings and by this box's
// boot configuration.
func bootGPIOInventory(settings store.BoxSettings, users ...gpioUsers) gpioInventory {
	path, raw := readBootGPIOConfig()
	return buildGPIOInventory(settings, raw, path, users...)
}

func readBootGPIOConfig() (path, raw string) {
	path = bootGPIOConfigPath()
	if path == "" {
		return "", ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return path, ""
	}
	return path, string(data)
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
func buildGPIOInventory(settings store.BoxSettings, raw, path string, users ...gpioUsers) gpioInventory {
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
	for _, u := range users {
		for _, p := range u.inputs.Pins() {
			claim(p.Pin, p.Owner, "input")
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
	if settings.RFID.Enabled {
		readers := []store.RFIDExtraReader{savedFirstReader(settings.RFID)}
		for _, u := range users {
			readers = append(readers, u.readers...)
		}
		for _, r := range readers {
			for _, p := range readerGPIO(r) {
				// Several devices may share the lines of a bus.
				if i := slices.IndexFunc(claims[p.pin], func(c gpioAssignment) bool { return p.shared && (c.Kind == "bus" || c.Kind == p.kind) }); i >= 0 {
					claims[p.pin][i].Owner += " + " + p.owner
					continue
				}
				claim(p.pin, p.owner, p.kind)
			}
		}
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
		users, err := a.gpioUsers()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, bootGPIOInventory(settings, users))
	})
}
