package connectivity

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type recordingRunner struct{ calls []string }

func (r *recordingRunner) LookPath(string) (string, error) { return "/bin/true", nil }
func (r *recordingRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return "OK\n", nil
}

// Two supplicants share the file with the saved networks. Whoever saves next
// would drop what the other one has just added.
func TestTheSupplicantThatIsBehindReadsTheFileFirst(t *testing.T) {
	dir := t.TempDir()
	r := &recordingRunner{}
	m := &Manager{Runner: r, NetworkPath: filepath.Join(dir, "net"), ControlPath: filepath.Join(dir, "ctrl"),
		InterfacesDir: filepath.Join(dir, "d"), InterfacesFile: filepath.Join(dir, "main"), IPv4Lookup: func(string) bool { return true }}
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"wlan0", "wlan1"} {
		write(filepath.Join(m.NetworkPath, name, "wireless", "x"), "")
		write(filepath.Join(m.NetworkPath, name, "address"), "02:00:00:00:00:0"+string(rune('A'+i))+"\n")
		write(filepath.Join(m.NetworkPath, name, "operstate"), "up\n")
		write(filepath.Join(m.ControlPath, name), "")
		write(filepath.Join(m.InterfacesDir, name+".conf"), "allow-hotplug "+name+"\niface "+name+" inet dhcp\n")
	}
	save := func() []string {
		t.Helper()
		r.calls = nil
		if err := m.persistWPA(context.Background(), "wlan0", nil, nil); err != nil {
			t.Fatal(err)
		}
		return r.calls
	}
	before := []string{"wpa_cli -i wlan0 enable_network all", "wpa_cli -i wlan0 save_config"}
	if got := save(); !slices.Equal(got, before) {
		t.Fatalf("without an additional adapter nothing may change: %v", got)
	}
	write(filepath.Join(m.InterfacesDir, "wlan1.conf"), AdditionalMarker+"02:00:00:00:00:0b\nallow-hotplug wlan1\niface wlan1 inet dhcp\n")
	// Saving does not interrupt the other connection …
	if got := save(); !slices.Equal(got, before) {
		t.Fatal(got)
	}
	// … but its next change starts from the new list, once.
	for i, want := range [][]string{{"wpa_cli -i wlan1 reconfigure"}, nil} {
		r.calls = nil
		if err := m.refreshSupplicant(context.Background(), "wlan1"); err != nil || !slices.Equal(r.calls, want) {
			t.Fatalf("%d: %v %v", i, err, r.calls)
		}
	}
	r.calls = nil
	if err := m.refreshSupplicant(context.Background(), "wlan0"); err != nil || len(r.calls) != 0 {
		t.Fatal(err, r.calls)
	}
}
