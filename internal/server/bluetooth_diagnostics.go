package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func diagnosticBluetoothStatus() string {
	var b strings.Builder
	b.WriteString("\nBluetooth-Adapterdiagnose (ohne MAC-Adressen):\n")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "bluetoothctl", "show").CombinedOutput()
	if err != nil {
		b.WriteString("BlueZ-Status: nicht verfügbar\n")
	} else {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			for _, prefix := range []string{"Powered: ", "PowerState: ", "Discovering: "} {
				if strings.HasPrefix(line, prefix) {
					fmt.Fprintf(&b, "BlueZ %s%s\n", prefix, redactDiagnosticText(strings.TrimPrefix(line, prefix)))
				}
			}
		}
	}
	entries, err := os.ReadDir("/sys/class/rfkill")
	if err != nil {
		b.WriteString("RFKill: nicht verfügbar\n")
		return b.String()
	}
	count := 0
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "rfkill") {
			continue
		}
		path := filepath.Join("/sys/class/rfkill", entry.Name())
		typ, err := os.ReadFile(filepath.Join(path, "type"))
		if err != nil || strings.TrimSpace(string(typ)) != "bluetooth" {
			continue
		}
		count++
		soft, softErr := os.ReadFile(filepath.Join(path, "soft"))
		hard, hardErr := os.ReadFile(filepath.Join(path, "hard"))
		if softErr != nil || hardErr != nil {
			fmt.Fprintf(&b, "RFKill Bluetooth #%d: Zustand nicht lesbar\n", count)
			continue
		}
		fmt.Fprintf(&b, "RFKill Bluetooth #%d: soft=%s hard=%s\n", count,
			redactDiagnosticText(strings.TrimSpace(string(soft))), redactDiagnosticText(strings.TrimSpace(string(hard))))
	}
	if count == 0 {
		b.WriteString("RFKill: kein Bluetooth-Adapter gefunden\n")
	}
	return b.String()
}
