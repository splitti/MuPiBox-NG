package mupihat

// CoreConfigBeginMarker/CoreConfigEndMarker delimit MuPiBox-NG's
// idempotently managed block for MuPiHAT's I2C/GPIO core requirements
// inside a Raspberry Pi boot config.txt -- see
// cmd/mupibox-system-agent's setMuPiHATCoreBlock (the only writer),
// internal/server's GET/PUT /api/admin/mupihat/core, and
// docs/mupihat.md's "Power" section. Deliberately its own block,
// independent of the audio (max98357a/i2s-mmap) block managed elsewhere:
// a box could need I2C for the BQ25792 charger IC without the MAX98357A
// DAC installed, and the two are toggled separately in the admin UI.
const (
	CoreConfigBeginMarker = "# BEGIN MUPIBOX-NG MUPIHAT CORE"
	CoreConfigEndMarker   = "# END MUPIBOX-NG MUPIHAT CORE"
)

// CoreConfigLines are the manufacturer-confirmed (stopfkuchen/MuPiHAT)
// dtparam=/dtoverlay= lines: I2C for the BQ25792 charger IC at its
// confirmed 50 kHz bus speed, plus the two stock Raspberry Pi kernel
// overlays that alone implement MuPiHAT's power path --
// gpio-shutdown (GPIO17, the shutdown-trigger button) and gpio-poweroff
// (GPIO4, the power-cut line). Both pins are driven entirely by the
// Linux kernel's own overlay drivers; MuPiBox-NG never runs a Go
// power-button watcher or a GPIO4 poweroff hook of its own -- see
// docs/mupihat.md and docs/architecture.md.
var CoreConfigLines = []string{
	"dtparam=i2c_arm=on",
	"dtparam=i2c1=on",
	"dtparam=i2c_arm_baudrate=50000",
	"dtparam=gpio=on",
	"dtoverlay=gpio-poweroff,gpiopin=4,active_low=1",
	"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up",
}
