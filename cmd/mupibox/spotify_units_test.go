package main

import (
	"os"
	"strings"
	"testing"
)

// Issue #92: the Spotify daemons must not run without permission, and must not
// be started every three seconds forever while Spotify cannot be reached.
func TestSpotifyUnitsCheckPermissionAndBackOff(t *testing.T) {
	const check = "ExecCondition=/opt/mupibox-release/current/bin/mupibox -config /etc/mupibox-ng/config.json -check-spotify"
	for _, unit := range []string{"mupibox-spotify.service", "mupibox-soloist.service"} {
		raw, err := os.ReadFile("../../deploy/" + unit)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, want := range []string{check, "Restart=on-failure", "RestartSec=3", "RestartSteps=20", "RestartMaxDelaySec=30"} {
			if !strings.Contains(text, "\n"+want+"\n") {
				t.Errorf("%s: missing %q", unit, want)
			}
		}
		if permission, start := strings.Index(text, check), strings.Index(text, "\nExecStart"); permission < 0 || permission > start {
			t.Errorf("%s: the permission check must come before anything is started", unit)
		}
	}
	raw, err := os.ReadFile("../../deploy/mupibox-soloist-update@.service")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n"+check+"\n") {
		t.Error("the Soloist updater must not contact Spotify without permission")
	}
}
