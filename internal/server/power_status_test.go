package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPowerStatus(t *testing.T) {
	dir := t.TempDir()
	old := powerHwmonDir
	powerHwmonDir = dir
	defer func() { powerHwmonDir = old }()
	var watch powerWatch
	start := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	if watch.status(start) != nil {
		t.Fatal("a box without the sensor must not report anything")
	}
	sensor := filepath.Join(dir, "hwmon1")
	write := func(name, value string) {
		if err := os.WriteFile(filepath.Join(sensor, name), []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(sensor, 0o700); err != nil {
		t.Fatal(err)
	}
	write("name", "rpi_volt")
	for _, step := range []struct {
		alarm string
		after time.Duration
		want  PowerStatus
	}{
		{"0", 0, PowerStatus{}},
		{"1", time.Second, PowerStatus{Now: true, Recent: true, SinceStart: true}},
		{"0", 2 * time.Second, PowerStatus{Recent: true, SinceStart: true}},
		{"0", 2 * time.Minute, PowerStatus{SinceStart: true}},
	} {
		write("in0_lcrit_alarm", step.alarm)
		if got := watch.status(start.Add(step.after)); got == nil || *got != step.want {
			t.Fatal(step, got)
		}
	}
}
