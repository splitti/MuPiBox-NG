package connectivity

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSupplicant models the parts of wpa_supplicant the hint keeper uses:
// per-network scan_freq in the running configuration and in the saved file.
type fakeSupplicant struct {
	mu            sync.Mutex
	running       bool
	state         string
	freq          string
	memory        map[string]string // network id -> scan_freq
	file          map[string]string
	disabled      bool // another saved network was temporarily selected away
	savedDisabled bool
	saves         int
	scans         int
	commands      []string
	nodes         []string                // scan_results lines: bssid, freq, signal, flags, ssid
	connectOn     func(f *fakeSupplicant) // called on every status query
}

func newFakeSupplicant() *fakeSupplicant {
	return &fakeSupplicant{running: true, state: "SCANNING", memory: map[string]string{}, file: map[string]string{}, nodes: []string{
		"02:99:00:00:00:0b\t2412\t-74\t[WPA2-PSK-CCMP][ESS]\thome",
		"02:99:00:00:00:0c\t5520\t-46\t[WPA2-PSK-CCMP][ESS]\thome",
		"11:22:33:44:55:66\t2437\t-60\t[WPA2-PSK-CCMP][ESS]\tneighbour",
	}}
}

func (f *fakeSupplicant) LookPath(name string) (string, error) { return "/usr/sbin/" + name, nil }

func (f *fakeSupplicant) exec(args []string) string {
	f.commands = append(f.commands, strings.Join(args, " "))
	switch args[0] {
	case "status":
		if f.connectOn != nil {
			f.connectOn(f)
		}
		out := "wpa_state=" + f.state + "\n"
		if f.state == "COMPLETED" {
			out += "id=0\nfreq=" + f.freq + "\nssid=home\n"
		}
		return out
	case "list_networks":
		return "network id / ssid / bssid / flags\n0\thome\tany\t[CURRENT]\n1\tgrandma\tany\t\n"
	case "get_network":
		if value := f.memory[args[1]]; value != "" {
			return value
		}
		return "FAIL"
	case "set_network":
		if args[3] == `""` {
			delete(f.memory, args[1])
		} else {
			f.memory[args[1]] = strings.Join(args[3:], " ")
		}
		return "OK"
	case "scan_results":
		return "bssid / frequency / signal level / flags / ssid\n" + strings.Join(f.nodes, "\n") + "\n"
	case "enable_network":
		if args[1] == "all" {
			f.disabled = false
			return "OK"
		}
		return "FAIL"
	case "save_config":
		f.savedDisabled = f.disabled
		f.saves++
		f.file = map[string]string{}
		for id, value := range f.memory {
			f.file[id] = value
		}
		return "OK"
	case "scan":
		f.scans++
		return "OK"
	case "quit":
		return ""
	}
	return "UNKNOWN COMMAND"
}

func (f *fakeSupplicant) Run(_ context.Context, input, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name != "wpa_cli" || len(args) < 2 || args[0] != "-i" {
		return "", errors.New("unexpected command")
	}
	if !f.running {
		return "Failed to connect to non-global ctrl_ifname: wlan1  error: No such file or directory", errors.New("exit status 255")
	}
	if len(args) > 2 {
		return f.exec(args[2:]), nil
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(input), "\n") {
		out = append(out, f.exec(strings.Fields(line)))
	}
	return strings.Join(out, "\n"), nil
}

func (f *fakeSupplicant) snapshot() (memory, file map[string]string, saves, scans int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	memory, file = map[string]string{}, map[string]string{}
	for k, v := range f.memory {
		memory[k] = v
	}
	for k, v := range f.file {
		file[k] = v
	}
	return memory, file, f.saves, f.scans
}

func fastHintTiming(t *testing.T) {
	t.Helper()
	idle, connected := wifiHintPollIdle, wifiHintPollConnected
	wifiHintPollIdle, wifiHintPollConnected = 5*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { wifiHintPollIdle, wifiHintPollConnected = idle, connected })
}

func runHintKeeper(t *testing.T, supplicant *fakeSupplicant, until func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	manager := &Manager{Runner: supplicant}
	go func() {
		defer close(done)
		manager.KeepWiFiScanHint(ctx, func() string { return "wlan1" })
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !until() {
		if time.Now().After(deadline) {
			cancel()
			<-done
			memory, file, saves, scans := supplicant.snapshot()
			t.Fatalf("condition not met: memory=%v file=%v saves=%d scans=%d", memory, file, saves, scans)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestLegacyScanHintsRemovedFromMemoryAndFile(t *testing.T) {
	fastHintTiming(t)
	f := newFakeSupplicant()
	f.memory["0"], f.file["0"] = "5520", "5520"
	f.memory["1"], f.file["1"] = "2412", "2412"
	f.state, f.freq = "COMPLETED", "5520"
	f.disabled = true
	runHintKeeper(t, f, func() bool {
		memory, file, saves, _ := f.snapshot()
		return len(memory) == 0 && len(file) == 0 && saves == 1
	})
	if f.savedDisabled || f.disabled {
		t.Fatal("roaming alternatives disabled")
	}
}

func TestLegacyScanHintRemovedWhenHotspotChangesBand(t *testing.T) {
	fastHintTiming(t)
	f := newFakeSupplicant()
	f.memory["0"], f.file["0"] = "5220", "5220"
	runHintKeeper(t, f, func() bool {
		memory, file, saves, scans := f.snapshot()
		return len(memory) == 0 && len(file) == 0 && saves == 1 && scans == 1
	})
}

func TestNoNewScanHintAfterConnection(t *testing.T) {
	fastHintTiming(t)
	f := newFakeSupplicant()
	f.state, f.freq = "COMPLETED", "5520"
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	(&Manager{Runner: f}).KeepWiFiScanHint(ctx, func() string { return "wlan0" })
	memory, file, saves, _ := f.snapshot()
	if len(memory) != 0 || len(file) != 0 || saves != 0 {
		t.Fatal("new restriction written")
	}
}

func TestScanHintKeeperIgnoresGarbledStatus(t *testing.T) {
	if got := parseWPAStatus("bssid=ac:8b\nfreq=5520\nssid=home\nid=0\nwpa_state=COMPLETED\n"); got.State != "COMPLETED" || got.Frequency != "5520" || got.NetworkID != "0" {
		t.Fatalf("%+v", got)
	}
	if wpaNetworkIDPattern.MatchString("0 scan_freq 1") {
		t.Fatal("status values must be validated before they reach wpa_cli")
	}
}
