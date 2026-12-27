package server

import "testing"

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
