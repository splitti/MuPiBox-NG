package server

import "testing"

func TestParseProcStatCPU(t *testing.T) {
	total, idle, ok := parseProcStatCPU("cpu  10 5 20 100 10 2 3 1 4 5\ncpu0 1 1 1 1")
	if !ok {
		t.Fatal("expected cpu row to parse")
	}
	if total != 151 {
		t.Fatalf("total=%d, want 151", total)
	}
	if idle != 110 {
		t.Fatalf("idle=%d, want 110", idle)
	}
}

func TestParseMemInfo(t *testing.T) {
	values := parseMemInfo("MemTotal:       1024 kB\nMemAvailable:    256 kB\nSwapTotal:        64 kB\nSwapFree:         16 kB\n")
	if values["MemTotal"] != 1024*1024 {
		t.Fatalf("MemTotal=%d", values["MemTotal"])
	}
	if values["MemAvailable"] != 256*1024 {
		t.Fatalf("MemAvailable=%d", values["MemAvailable"])
	}
	if values["SwapTotal"] != 64*1024 || values["SwapFree"] != 16*1024 {
		t.Fatalf("unexpected swap values: %#v", values)
	}
}

func TestMetricPercent(t *testing.T) {
	if got := metricPercent(1, 4); got != 25 {
		t.Fatalf("got %.1f, want 25", got)
	}
	if got := metricPercent(10, 0); got != 0 {
		t.Fatalf("zero total should return 0, got %.1f", got)
	}
}
