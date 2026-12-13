// Package onoffshim holds the boot config block for a Pimoroni OnOff SHIM
// (power button without a MuPiHAT).
package onoffshim

// ConfigBeginMarker/ConfigEndMarker delimit MuPiBox-NG's managed block in
// the Raspberry Pi config.txt; cmd/mupibox-system-agent's
// setOnOffShimBlock is the only writer.
const (
	ConfigBeginMarker = "# BEGIN MUPIBOX-NG ONOFF SHIM"
	ConfigEndMarker   = "# END MUPIBOX-NG ONOFF SHIM"
)

// ConfigLines are the two stock kernel overlays the SHIM needs, the same
// pins and polarity Pimoroni's clean-shutdown daemon used: GPIO17 is the
// button (pulled up, low when pressed) and starts a clean shutdown; after
// the halt the kernel pulls GPIO4 low and the SHIM cuts the power. A
// MuPiHAT uses the same two lines (mupihat.CoreConfigLines), so the two
// are never enabled together.
var ConfigLines = []string{
	"dtoverlay=gpio-poweroff,gpiopin=4,active_low=1",
	"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up",
}
