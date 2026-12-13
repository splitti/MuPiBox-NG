package connectivity

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// parseBluetoothBatteryPercent reads the BlueZ Battery1 value from bluetoothctl
// info (usually "Battery Percentage: 0x50 (80)"). Unsupported devices yield nil,
// not an invented 0% battery.
func parseBluetoothBatteryPercent(info string) *int {
	raw := strings.TrimSpace(parseBluetoothValue(info, "Battery Percentage"))
	if raw == "" {
		return nil
	}
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return nil
	}
	token := strings.Trim(fields[0], "()")
	base := 10
	if strings.HasPrefix(strings.ToLower(token), "0x") {
		token, base = token[2:], 16
	}
	value, err := strconv.ParseUint(token, base, 8)
	if err != nil || value > 100 {
		return nil
	}
	n := int(value)
	return &n
}

// bluetoothBatteryPercent uses the existing bluetoothctl result when present;
// otherwise it asks BlueZ's org.bluez.Battery1.Percentage over the system D-Bus.
// No device without actual battery support acquires a synthetic battery reading.
func bluetoothBatteryPercent(ctx context.Context, r Runner, address, info string) *int {
	if percent := parseBluetoothBatteryPercent(info); percent != nil {
		return percent
	}
	if !bluetoothAddress.MatchString(address) {
		return nil
	}
	if _, err := r.LookPath("busctl"); err != nil {
		return nil
	}
	devPath := "/dev_" + strings.ReplaceAll(strings.ToUpper(address), ":", "_")
	// Most boxes expose hci0; the second adapter is optional. A failed query
	// must not delay pairing or the status endpoint for long.
	for _, adapter := range []string{"hci0", "hci1"} {
		queryCtx, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
		output, err := r.Run(queryCtx, "", "busctl", "--system", "--timeout=500ms", "get-property",
			"org.bluez", "/org/bluez/"+adapter+devPath, "org.bluez.Battery1", "Percentage")
		cancel()
		if err != nil {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(output))
		if len(fields) != 2 || fields[0] != "y" {
			continue
		}
		value, err := strconv.Atoi(fields[1])
		if err != nil || value < 0 || value > 100 {
			continue
		}
		return &value
	}
	return nil
}
