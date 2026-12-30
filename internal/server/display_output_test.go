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
	screen := func(id string, modes ...string) displayConnectorStatus {
		return displayConnectorStatus{ID: id, Connected: true, Modes: modes}
	}
	unplugged := screen("HDMI-A-1", "800x480")
	unplugged.Connected = false
	for name, c := range map[string]struct {
		screens []displayConnectorStatus
		want    []string
	}{
		"monitor follows the panel": {[]displayConnectorStatus{screen("DSI-1", "800x480"), screen("HDMI-A-1", "1920x1080")}, []string{"DSI-1", "HDMI-A-1"}},
		"other panel size":          {[]displayConnectorStatus{screen("DSI-1", "720x1280"), screen("HDMI-A-1", "1920x1080")}, []string{}},
		"later shared mode":         {[]displayConnectorStatus{screen("HDMI-A-1", "1024x600", "1280x720"), screen("HDMI-A-2", "1280x768", "1280x720")}, []string{"HDMI-A-1", "HDMI-A-2"}},
		"only interlaced shared":    {[]displayConnectorStatus{screen("HDMI-A-1", "1920x1080i"), screen("HDMI-A-2", "1920x1080i")}, []string{}},
		"nothing shared":            {[]displayConnectorStatus{screen("HDMI-A-1", "1024x600"), screen("HDMI-A-2", "1280x768")}, []string{}},
		"unplugged":                 {[]displayConnectorStatus{screen("DSI-1", "800x480"), unplugged}, []string{}},
	} {
		if got := mirrorableOutputs(c.screens); !slices.Equal(got, c.want) {
			t.Error(name, got)
		}
	}
}
