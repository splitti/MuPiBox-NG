package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestCertificateUnitsStayOffUntilNeeded(t *testing.T) {
	calls := fakeSystemctl(t, map[string]string{certificateTimer: "disabled"}, nil)
	units := certificateUnits{}
	if units.Running(t.Context()) || len(*calls) != 0 {
		t.Fatal("asking for the state changed something")
	}
	if err := units.Timer(t.Context(), false); err != nil || len(*calls) != 0 {
		t.Fatalf("switching off what is off: %v %v", err, *calls)
	}
	if err := units.Timer(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if err := units.Start(t.Context(), "issue"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"enable", certificateTimer}, {"start", certificateTimer}, {"start", "--no-block", "mupibox-acme@issue.service"}}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("%v", *calls)
	}
	// Neither the update nor the installer may switch it on for everybody.
	for _, script := range []string{"sync-runtime-systemd.sh", "install-from-release.sh", "install.sh", "migrate-classic-to-ng.sh"} {
		raw, err := os.ReadFile("../../scripts/" + script)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "mupibox-acme") {
			t.Errorf("%s mentions the certificate units", script)
		}
	}
}

func TestCertificateUnitIsConfined(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/mupibox-acme@.service")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"ConditionPathExists=/opt/mupibox-release/current/bin/mupibox-acme", "DynamicUser=yes", "StateDirectoryMode=0700",
		"LoadCredential=config:/var/lib/mupibox-acme/config.json", "CapabilityBoundingSet=", "ProtectHome=yes", "UMask=0077",
		"InaccessiblePaths=-/run/mupibox-system-agent -/var/lib/mupibox-ng -/var/lib/mupibox-tls -/etc/mupibox-ng -/srv/mupibox",
	} {
		if !strings.Contains("\n"+string(raw), "\n"+line+"\n") {
			t.Errorf("missing %q", line)
		}
	}
	if strings.Contains(string(raw), "Restart=") || strings.Contains(string(raw), "[Install]") {
		t.Error("the unit must neither retry on its own nor be enabled")
	}
}

// OnBootSec= elapses at once when a timer is switched on later, which would
// start a second order next to the first one.
func TestCertificateTimerWaitsAfterSwitchingOn(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/mupibox-acme.timer")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\nOnActiveSec=15min\n") || strings.Contains(string(raw), "OnBootSec=") || strings.Contains(string(raw), "OnCalendar=") {
		t.Errorf("%s", raw)
	}
}

func TestCertificateActionRejectsMissingSettings(t *testing.T) {
	if _, err := handleCertificate(request{Action: "certificate-update"}); err == nil {
		t.Error("accepted")
	}
}
