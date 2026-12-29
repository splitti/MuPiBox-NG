package phone

import (
	"bufio"
	"io"
	"strings"
)

// While someone searches for devices, BlueZ reports every advertisement in the
// neighbourhood. Looking again for each would keep the box busy for nothing.
var noise = map[string]bool{"RSSI": true, "TxPower": true, "ManufacturerData": true,
	"ServiceData": true, "AdvertisingData": true, "AdvertisingFlags": true}

// readSignals reads the output of dbus-monitor and calls changed for every
// signal, except a device that only says how well it is heard or what it
// advertises.
func readSignals(out io.Reader, changed func()) {
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64<<10), 1<<20)
	var s signal
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(lines.Text(), "signal ") || strings.HasPrefix(lines.Text(), "method ") {
			if s.open {
				changed() // unfinished, so unknown
			}
			s = signal{open: strings.HasSuffix(line, "member=PropertiesChanged")}
			if !s.open {
				changed()
			}
			continue
		}
		if s.open && s.line(line) {
			if !s.onlyNoise() {
				changed()
			}
			s.open = false
		}
	}
}

// signal follows the body of one PropertiesChanged: the interface, the changed
// properties and the names of the dropped ones.
type signal struct {
	open                  bool
	iface                 string
	depth, entries, lists int
	wantKey               bool
	names                 []string
}

// line reports true when the body is complete.
func (s *signal) line(line string) bool {
	value, isString := strings.CutPrefix(line, `string "`)
	value = strings.TrimSuffix(value, `"`)
	switch {
	case line == "dict entry(":
		s.entries++
		s.wantKey = s.entries == 1
	case line == ")":
		s.entries--
	case strings.HasSuffix(line, "["):
		s.depth++
	case line == "]":
		if s.depth--; s.depth == 0 {
			s.lists++
			return s.lists == 2
		}
	case isString && s.depth == 0:
		s.iface = value
	case isString && (s.wantKey || s.lists == 1 && s.depth == 1):
		s.names, s.wantKey = append(s.names, value), false
	}
	return false
}

func (s *signal) onlyNoise() bool {
	if s.iface != "org.bluez.Device1" || len(s.names) == 0 {
		return false
	}
	for _, name := range s.names {
		if !noise[name] {
			return false
		}
	}
	return true
}
