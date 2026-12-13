package server

import "testing"

func TestAppSecurityActivityBoundedAndNoPayloads(t *testing.T) {
	registry := appActivityRegistry{entries: make(map[string]appSecurityActivity)}
	registry.record("community.tictactoe", "audio.note")
	registry.record("community.tictactoe", "../../etc/passwd")
	registry.record("../../etc", "audio.note")
	current := registry.snapshot("community.tictactoe")
	if current.Requests != 1 || current.Methods["audio.note"] != 1 || len(current.Methods) != 1 {
		t.Fatalf("unexpected SDK telemetry: %+v", current)
	}
	if !registry.snapshot("not.recorded").LastRequest.IsZero() {
		t.Fatal("fabricated activity timestamp")
	}
	for i := 0; i < maxActivityApps+4; i++ {
		registry.record("community.qa"+stringID(i), "audio.note")
	}
	if len(registry.entries) > maxActivityApps {
		t.Fatalf("unbounded activity registry: %d", len(registry.entries))
	}
}

func stringID(i int) string {
	if i == 0 {
		return "0"
	}
	var b [16]byte
	n := len(b)
	for i > 0 {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	return string(b[n:])
}
