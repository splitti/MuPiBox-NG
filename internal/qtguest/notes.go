// Package qtguest defines the fixed host-side Lost Notes launcher contract.
package qtguest

import (
	"os"
	"path/filepath"
	"regexp"
)

const AgentSocket = "/run/mupibox-system-agent/control.sock"
const Runner = "/opt/mupibox-release/current/bin/mupi-qt-guest-runner"
const RenderNode = "/dev/dri/renderD128"
const SocketDirectory = "/run/mupibox-qt"

var socketID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func SocketPath(id string) string {
	if !socketID.MatchString(id) {
		return ""
	}
	return filepath.Join(SocketDirectory, "notes-"+id)
}

// MissingComponents returns fixed diagnostic names only, never filesystem
// errors or user-supplied paths. Availability retains the original checks.
func MissingComponents() []string {
	var missing []string
	for _, component := range []struct{ name, path string }{
		{"runner", Runner},
		{"gpu-render-node", RenderNode},
		{"system-agent-socket", AgentSocket},
		{"display-socket-directory", SocketDirectory},
		{"wayland-compositor", "/usr/lib/aarch64-linux-gnu/qt6/qml/QtWayland/Compositor/qmldir"},
		{"wayland-platform-plugin", "/usr/lib/aarch64-linux-gnu/qt6/plugins/platforms/libqwayland-generic.so"},
	} {
		if _, err := os.Stat(component.path); err != nil {
			missing = append(missing, component.name)
		}
	}
	return missing
}

func Available() bool { return len(MissingComponents()) == 0 }
