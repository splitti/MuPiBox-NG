// Package powerbutton describes the stand-alone GPIO power button used with
// a permanently connected power supply (no power-cut circuitry).
package powerbutton

import "fmt"

const (
	ConfigBeginMarker = "# BEGIN MUPIBOX-NG GPIO POWER BUTTON"
	ConfigEndMarker   = "# END MUPIBOX-NG GPIO POWER BUTTON"
)

// ConfigLines configures a short-to-GND momentary button. GPIO3 is the
// conventional wake-from-halt pin on supported Raspberry Pi models.
// Other pins can trigger shutdown, but cannot necessarily wake the Pi.
func ConfigLines(pin int) []string {
	return []string{fmt.Sprintf("dtoverlay=gpio-shutdown,gpio_pin=%d,active_low=1,gpio_pull=up", pin)}
}
