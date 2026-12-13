package bootconfig

import "testing"

const (
	testBegin = "# BEGIN TEST"
	testEnd   = "# END TEST"
)

var testManagedLines = []string{
	"dtparam=i2c_arm=on",
	"dtparam=i2c1=on",
	"dtparam=i2c_arm_baudrate=50000",
	"dtparam=gpio=on",
	"dtoverlay=gpio-poweroff,gpiopin=4,active_low=1",
	"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up",
}

func TestKeyExtractsParameterIdentityIgnoringValue(t *testing.T) {
	cases := map[string]string{
		"dtparam=i2c_arm=on":                              "dtparam:i2c_arm",
		"dtparam=i2c_arm=off":                             "dtparam:i2c_arm",
		"dtparam=i2c_arm_baudrate=50000":                  "dtparam:i2c_arm_baudrate",
		"dtparam=i2c_arm_baudrate=100000":                 "dtparam:i2c_arm_baudrate",
		"dtoverlay=gpio-poweroff,gpiopin=4,active_low=1":  "dtoverlay:gpio-poweroff",
		"dtoverlay=gpio-poweroff,gpiopin=26,active_low=0": "dtoverlay:gpio-poweroff",
		"  dtparam=gpio=on  ":                             "dtparam:gpio",
	}
	for line, want := range cases {
		key, ok := Key(line)
		if !ok || key != want {
			t.Errorf("Key(%q) = %q, %v; want %q, true", line, key, ok, want)
		}
	}
}

func TestKeyRejectsNonDirectiveLines(t *testing.T) {
	for _, line := range []string{
		"", "   ", "# a comment", "#dtparam=i2c_arm=on", "dtparam=i2c_arm",
		"hdmi_force_hotplug=1", "dtoverlay=",
	} {
		if _, ok := Key(line); ok {
			t.Errorf("Key(%q) unexpectedly matched", line)
		}
	}
}

func TestFindBlockRequiresBothMarkersInOrder(t *testing.T) {
	if begin, end := FindBlock([]string{"a", testBegin, "b", testEnd, "c"}, testBegin, testEnd); begin != 1 || end != 3 {
		t.Fatalf("expected begin=1 end=3, got begin=%d end=%d", begin, end)
	}
	if begin, _ := FindBlock([]string{"a", "b"}, testBegin, testEnd); begin != -1 {
		t.Fatalf("expected no block found, got begin=%d", begin)
	}
	if begin, _ := FindBlock([]string{testEnd, testBegin}, testBegin, testEnd); begin != -1 {
		t.Fatalf("expected an out-of-order marker pair to be rejected, got begin=%d", begin)
	}
	if begin, _ := FindBlock([]string{testBegin, "a"}, testBegin, testEnd); begin != -1 {
		t.Fatalf("expected a begin marker without a matching end to be rejected, got begin=%d", begin)
	}
}

func TestStripBlockRemovesOnlyTheMarkedRegion(t *testing.T) {
	lines := []string{"dtparam=spi=on", testBegin, "dtparam=i2c_arm=on", testEnd, "dtparam=audio=off"}
	stripped := StripBlock(lines, testBegin, testEnd)
	want := []string{"dtparam=spi=on", "dtparam=audio=off"}
	if len(stripped) != len(want) {
		t.Fatalf("got %v, want %v", stripped, want)
	}
	for i := range want {
		if stripped[i] != want[i] {
			t.Fatalf("got %v, want %v", stripped, want)
		}
	}
}

func TestStripBlockIsNoOpWithoutAMatchingBlock(t *testing.T) {
	lines := []string{"a", "b"}
	stripped := StripBlock(lines, testBegin, testEnd)
	if len(stripped) != 2 || stripped[0] != "a" || stripped[1] != "b" {
		t.Fatalf("expected an unchanged copy, got %v", stripped)
	}
}

// Scenario 1: a completely empty file -> every line missing.
func TestComputeStatusOnEmptyFileEverythingMissing(t *testing.T) {
	statuses := ComputeStatus(nil, testBegin, testEnd, testManagedLines)
	if len(statuses) != len(testManagedLines) {
		t.Fatalf("expected %d statuses, got %d", len(testManagedLines), len(statuses))
	}
	for _, s := range statuses {
		if s.Status != StatusMissing {
			t.Errorf("expected %q missing, got %q", s.Expected, s.Status)
		}
	}
	if Configured(statuses) {
		t.Fatal("an empty file must not be reported as configured")
	}
}

// Scenario 3/4: an externally-set line identical to ours is satisfied,
// never duplicated into "missing".
func TestComputeStatusExternalExactMatchIsSatisfiedExternal(t *testing.T) {
	lines := []string{"dtparam=i2c_arm=on", "dtparam=i2c_arm_baudrate=50000"}
	statuses := ComputeStatus(lines, testBegin, testEnd, testManagedLines)
	byExpected := map[string]LineStatus{}
	for _, s := range statuses {
		byExpected[s.Expected] = s
	}
	if got := byExpected["dtparam=i2c_arm=on"]; got.Status != StatusSatisfiedExternal {
		t.Fatalf("expected satisfied_external, got %#v", got)
	}
	if got := byExpected["dtparam=i2c_arm_baudrate=50000"]; got.Status != StatusSatisfiedExternal {
		t.Fatalf("expected satisfied_external, got %#v", got)
	}
}

// Scenario 5: an external line with the same parameter but a different
// value is a conflict, and must never be treated as satisfied.
func TestComputeStatusExternalDifferentValueIsConflict(t *testing.T) {
	lines := []string{"dtparam=i2c_arm_baudrate=100000"}
	statuses := ComputeStatus(lines, testBegin, testEnd, testManagedLines)
	for _, s := range statuses {
		if s.Expected != "dtparam=i2c_arm_baudrate=50000" {
			continue
		}
		if s.Status != StatusConflict {
			t.Fatalf("expected conflict, got %#v", s)
		}
		if s.Actual != "dtparam=i2c_arm_baudrate=100000" {
			t.Fatalf("expected actual to report the conflicting line, got %q", s.Actual)
		}
	}
	if Configured(statuses) {
		t.Fatal("a conflict must never report as configured")
	}
	conflicts := Conflicts(statuses)
	if len(conflicts) != 1 || conflicts[0].Expected != "dtparam=i2c_arm_baudrate=50000" {
		t.Fatalf("expected exactly one conflict for the baudrate, got %#v", conflicts)
	}
}

// Scenario 6/7: gpio-poweroff, matching and diverging.
func TestComputeStatusGPIOPoweroffMatchAndConflict(t *testing.T) {
	matching := ComputeStatus([]string{"dtoverlay=gpio-poweroff,gpiopin=4,active_low=1"}, testBegin, testEnd, testManagedLines)
	for _, s := range matching {
		if s.Key == "dtoverlay:gpio-poweroff" && s.Status != StatusSatisfiedExternal {
			t.Fatalf("expected satisfied_external, got %#v", s)
		}
	}
	diverging := ComputeStatus([]string{"dtoverlay=gpio-poweroff,gpiopin=26,active_low=0"}, testBegin, testEnd, testManagedLines)
	for _, s := range diverging {
		if s.Key == "dtoverlay:gpio-poweroff" && s.Status != StatusConflict {
			t.Fatalf("expected conflict, got %#v", s)
		}
	}
}

// Scenario 8: gpio-shutdown, matching.
func TestComputeStatusGPIOShutdownMatch(t *testing.T) {
	statuses := ComputeStatus([]string{"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up"}, testBegin, testEnd, testManagedLines)
	for _, s := range statuses {
		if s.Key == "dtoverlay:gpio-shutdown" && s.Status != StatusSatisfiedExternal {
			t.Fatalf("expected satisfied_external, got %#v", s)
		}
	}
}

// Scenario 9: a partial manufacturer configuration -- only the genuinely
// absent lines are missing, everything else present (managed or external)
// is left alone.
func TestComputeStatusPartialConfigurationOnlyMissingIsFlagged(t *testing.T) {
	lines := []string{
		"dtparam=i2c_arm=on", "dtparam=i2c1=on",
		testBegin, "dtparam=gpio=on", testEnd,
	}
	statuses := ComputeStatus(lines, testBegin, testEnd, testManagedLines)
	want := map[string]string{
		"dtparam=i2c_arm=on":                             StatusSatisfiedExternal,
		"dtparam=i2c1=on":                                StatusSatisfiedExternal,
		"dtparam=i2c_arm_baudrate=50000":                 StatusMissing,
		"dtparam=gpio=on":                                StatusManaged,
		"dtoverlay=gpio-poweroff,gpiopin=4,active_low=1": StatusMissing,
		"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up": StatusMissing,
	}
	for _, s := range statuses {
		if want[s.Expected] != s.Status {
			t.Errorf("%s: got %s, want %s", s.Expected, s.Status, want[s.Expected])
		}
	}
}

func TestConflictsFiltersToConflictsOnly(t *testing.T) {
	statuses := []LineStatus{
		{Expected: "a", Status: StatusManaged},
		{Expected: "b", Status: StatusConflict},
		{Expected: "c", Status: StatusMissing},
		{Expected: "d", Status: StatusConflict},
	}
	got := Conflicts(statuses)
	if len(got) != 2 || got[0].Expected != "b" || got[1].Expected != "d" {
		t.Fatalf("unexpected conflicts: %#v", got)
	}
}

func TestConfiguredRequiresNoMissingOrConflict(t *testing.T) {
	allGood := []LineStatus{{Status: StatusManaged}, {Status: StatusSatisfiedExternal}}
	if !Configured(allGood) {
		t.Fatal("expected configured=true")
	}
	withMissing := append(append([]LineStatus{}, allGood...), LineStatus{Status: StatusMissing})
	if Configured(withMissing) {
		t.Fatal("expected configured=false with a missing line")
	}
	withConflict := append(append([]LineStatus{}, allGood...), LineStatus{Status: StatusConflict})
	if Configured(withConflict) {
		t.Fatal("expected configured=false with a conflicting line")
	}
}
