package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Power button diagnostics, host side: what only root can see. Whether
// logind still shuts down on KEY_POWER, and which other programs read the
// power key or the GPIO lines (a MuPiHAT/OnOff-SHIM daemon from another
// installer would shut the box down behind the backend's back).

var (
	procRoot          = "/proc"
	inputEventName    = regexp.MustCompile(`^event[0-9]{1,3}$`)
	logindPowerKeyCmd = func(ctx context.Context) (string, error) {
		out, err := exec.CommandContext(ctx, "busctl", "get-property", "org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager", "HandlePowerKey").Output()
		return string(out), err
	}
	logindActive = func(ctx context.Context) bool {
		return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "systemd-logind.service").Run() == nil
	}
)

type deviceReader struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
	Unit    string `json:"unit,omitempty"`
	Device  string `json:"device"`
}

type powerButtonHost struct {
	LogindActive   bool           `json:"logind_active"`
	LogindPowerKey string         `json:"logind_power_key,omitempty"`
	DropIn         bool           `json:"drop_in"`
	Readers        []deviceReader `json:"readers"`
}

// parseBusctlString turns `s "ignore"` into "ignore".
func parseBusctlString(out string) string {
	value, ok := strings.CutPrefix(strings.TrimSpace(out), "s ")
	if !ok {
		return ""
	}
	return strings.Trim(value, `"`)
}

// processUnit picks the systemd unit out of /proc/PID/cgroup
// ("0::/system.slice/foo.service").
func processUnit(cgroup string) string {
	for _, line := range strings.Split(cgroup, "\n") {
		path := line[strings.LastIndex(line, ":")+1:]
		for _, part := range strings.Split(path, "/") {
			if strings.HasSuffix(part, ".service") || strings.HasSuffix(part, ".scope") {
				return part
			}
		}
	}
	return ""
}

// watchedDevice reports whether a /proc/PID/fd link target is the power
// key or a GPIO controller (libgpiod, RPi.GPIO via gpiomem).
func watchedDevice(target, event string) bool {
	switch {
	case event != "" && target == "/dev/input/"+event:
		return true
	case strings.HasPrefix(target, "/dev/gpiochip"), target == "/dev/gpiomem":
		return true
	}
	return false
}

func deviceReaders(event string) []deviceReader {
	entries, _ := os.ReadDir(procRoot)
	var readers []deviceReader
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		dir := filepath.Join(procRoot, entry.Name())
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue // gone, or another user's process
		}
		seen := map[string]bool{}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
			if err != nil || seen[target] || !watchedDevice(target, event) {
				continue
			}
			seen[target] = true
			comm, _ := os.ReadFile(filepath.Join(dir, "comm"))
			cgroup, _ := os.ReadFile(filepath.Join(dir, "cgroup"))
			readers = append(readers, deviceReader{PID: pid, Command: strings.TrimSpace(string(comm)), Unit: processUnit(string(cgroup)), Device: target})
		}
	}
	sort.Slice(readers, func(i, j int) bool { return readers[i].PID < readers[j].PID })
	return readers
}

func powerButtonHostStatus(ctx context.Context, event string) (string, error) {
	if event != "" && !inputEventName.MatchString(event) {
		return "", errors.New("invalid input device")
	}
	status := powerButtonHost{LogindActive: logindActive(ctx), Readers: deviceReaders(event)}
	if status.LogindActive {
		if out, err := logindPowerKeyCmd(ctx); err == nil {
			status.LogindPowerKey = parseBusctlString(out)
		}
	}
	_, err := os.Stat(logindDropInPath)
	status.DropIn = err == nil
	raw, err := json.Marshal(status)
	return string(raw), err
}
