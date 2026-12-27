package connectivity

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Read-only views of DietPi's network configuration (DietPi >= 10.7). DietPi,
// not MuPiBox, owns the interface configuration: /etc/network/interfaces.d/
// <iface>.conf is written by `dietpi-network apply`. MuPiBox only *reads* it to
// present the real enabled state; every change goes through dietpi-network via
// the system agent. Shared by the backend (adapter listing) and the agent
// (idempotent enable/disable) so both use the same interpretation.

const (
	DefaultInterfacesDir  = "/etc/network/interfaces.d"
	DefaultInterfacesFile = "/etc/network/interfaces"
)

var dietpiEnabledLine = regexp.MustCompile(`^[ \t]*(?:auto|allow-auto|allow-hotplug)[ \t]+(.+)$`)
var dietpiStanzaLine = regexp.MustCompile(`^[ \t]*iface[ \t]+(\S+)[ \t]+inet\b`)

func fileLines(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(string(raw), "\n")
}

// DietPiInterfaceEnabled reports whether ifupdown brings the interface up: an
// uncommented "auto"/"allow-hotplug" line naming it, in its drop-in or in the
// main interfaces file.
func DietPiInterfaceEnabled(interfacesDir, mainFile, name string) bool {
	for _, fp := range []string{filepath.Join(interfacesDir, name+".conf"), mainFile} {
		for _, line := range fileLines(fp) {
			if m := dietpiEnabledLine.FindStringSubmatch(line); m != nil {
				for _, field := range strings.Fields(m[1]) {
					if field == name {
						return true
					}
				}
			}
		}
	}
	return false
}

// DietPiInterfaceConfigured reports whether DietPi has any configuration for
// the interface (a drop-in file, or a stanza in the main interfaces file).
func DietPiInterfaceConfigured(interfacesDir, mainFile, name string) bool {
	if _, err := os.Stat(filepath.Join(interfacesDir, name+".conf")); err == nil {
		return true
	}
	for _, line := range fileLines(mainFile) {
		if m := dietpiStanzaLine.FindStringSubmatch(line); m != nil && m[1] == name {
			return true
		}
	}
	return false
}

// AdapterBus returns the hardware bus the adapter sits on ("sdio", "usb",
// "pci", ...) from sysfs, or "" if unknown.
func AdapterBus(sysClassNet, name string) string {
	target, err := os.Readlink(filepath.Join(sysClassNet, name, "device", "subsystem"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// IsOnboardBus reports whether a bus is board-attached. The Raspberry Pi's
// built-in brcmfmac Wi-Fi sits on SDIO/MMC; USB dongles (whatever chipset) and
// PCIe cards are external. Deliberately not decided by driver name or by the
// wlanN number, neither of which is a stable hardware identity.
func IsOnboardBus(bus string) bool {
	switch bus {
	case "sdio", "mmc", "platform":
		return true
	}
	return false
}

// InterfaceHasGlobalIPv4 reports whether the interface currently holds a
// global-unicast IPv4 address (i.e. is actually connected).
func InterfaceHasGlobalIPv4(name string) bool {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok {
			if ip4 := ipnet.IP.To4(); ip4 != nil && ip4.IsGlobalUnicast() {
				return true
			}
		}
	}
	return false
}

// InterfaceIsHotplug reports whether ifup@.service may bring the interface up:
// it only accepts interfaces of the class "hotplug".
func InterfaceIsHotplug(interfacesDir, mainFile, name string) bool {
	for _, fp := range []string{filepath.Join(interfacesDir, name+".conf"), mainFile} {
		for _, line := range fileLines(fp) {
			if f := strings.Fields(line); len(f) > 1 && f[0] == "allow-hotplug" && slices.Contains(f[1:], name) {
				return true
			}
		}
	}
	return false
}

// AdditionalMarker starts the line that identifies the drop-in of an adapter
// running next to the main connection; its hardware address follows. The file
// itself says so: every part of the box sees it without the settings, and an
// older release that rewrites the file turns it into an ordinary adapter.
const AdditionalMarker = "# mupibox-additional "

// InterfaceIsAdditional reports whether the parent switched this adapter on in
// addition to the main connection. After a change of the interface numbers the
// file belongs to another adapter and does not count.
func InterfaceIsAdditional(interfacesDir, sysClassNet, name string) bool {
	mac := readTrimmed(filepath.Join(sysClassNet, name, "address"))
	return mac != "" && slices.Contains(fileLines(filepath.Join(interfacesDir, name+".conf")), AdditionalMarker+strings.ToLower(mac))
}
