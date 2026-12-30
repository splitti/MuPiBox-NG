package server

import (
	"slices"
	"testing"
)

func TestDisplayOutputChoice(t *testing.T) {
	dir := t.TempDir()
	if v := readDisplayOutput(dir); v.Mode != "auto" {
		t.Fatal(v)
	}
	want := displayOutputChoice{Mode: "mirror", Connector: "DSI-1"}
	if err := writeDisplayOutput(dir, want); err != nil || readDisplayOutput(dir) != want {
		t.Fatal(err, readDisplayOutput(dir))
	}
	for _, bad := range []displayOutputChoice{{Mode: "single", Connector: "HDMI-A-1;id"}, {Mode: "other", Connector: "DSI-1"}, {Mode: "single"}} {
		if writeDisplayOutput(dir, bad) == nil || readDisplayOutput(dir) != want {
			t.Fatal("accepted", bad)
		}
	}
	if err := writeDisplayOutput(dir, displayOutputChoice{Mode: "auto"}); err != nil || readDisplayOutput(dir).Mode != "auto" {
		t.Fatal(err)
	}
}

func TestMirrorableOutputs(t *testing.T) {
	panel := displayConnectorStatus{ID: "DSI-1", Connected: true, Modes: []string{"800x480"}}
	monitor := displayConnectorStatus{ID: "HDMI-A-1", Connected: true, Modes: []string{"1920x1080", "1280x720"}}
	if got := mirrorableOutputs([]displayConnectorStatus{panel, monitor}); len(got) != 0 {
		t.Fatal(got)
	}
	// The monitor shows the panel's size, the panel not the monitor's.
	monitor.Modes = append(monitor.Modes, "800x480")
	if got := mirrorableOutputs([]displayConnectorStatus{panel, monitor}); !slices.Equal(got, []string{"DSI-1"}) {
		t.Fatal(got)
	}
	monitor.Connected = false
	if got := mirrorableOutputs([]displayConnectorStatus{panel, monitor}); len(got) != 0 {
		t.Fatal(got)
	}
}
