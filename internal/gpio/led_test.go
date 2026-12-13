package gpio

import (
	"testing"
	"time"
)

func waitLEDTarget(t *testing.T, manager *LEDManager, want int) {
	t.Helper()
	deadline := time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if manager.Brightness() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("brightness=%d target=%d want=%d", manager.Brightness(), manager.TargetBrightness(), want)
}

func TestLEDManagerTurnsConfiguredOutputsOnAndOff(t *testing.T) {
	backend := &SimulatedBackend{}
	manager, err := NewLEDManager(backend, []LEDConfig{
		{Name: "power", ChipPath: "/dev/gpiochip0", Offset: 13},
		{Name: "play", ChipPath: "/dev/gpiochip0", Offset: 5, ActiveLow: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := backend.OutputLines()
	if len(lines) != 2 {
		t.Fatalf("expected 2 outputs, got %d", len(lines))
	}
	if !lines[0].Value() {
		t.Fatal("active-high LED should start on")
	}
	if lines[1].Value() {
		t.Fatal("active-low LED should start with physical LOW")
	}
	if manager.Count() != 2 {
		t.Fatalf("count=%d want 2", manager.Count())
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	if lines[0].Value() {
		t.Fatal("active-high LED should be off after close")
	}
	if !lines[1].Value() {
		t.Fatal("active-low LED should be physical HIGH after close")
	}
}

func TestLEDManagerFadesBrightness(t *testing.T) {
	backend := &SimulatedBackend{}
	manager, err := NewLEDManager(backend, []LEDConfig{{Name: "power", ChipPath: "/dev/gpiochip0", Offset: 13}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	if err := manager.SetBrightness(20); err != nil {
		t.Fatal(err)
	}
	if manager.TargetBrightness() != 20 {
		t.Fatalf("target=%d want 20", manager.TargetBrightness())
	}
	waitLEDTarget(t, manager, 20)

	if err := manager.SetBrightness(0); err != nil {
		t.Fatal(err)
	}
	waitLEDTarget(t, manager, 0)
	deadline := time.Now().Add(250 * time.Millisecond)
	for time.Now().Before(deadline) && backend.OutputLines()[0].Value() {
		time.Sleep(5 * time.Millisecond)
	}
	if backend.OutputLines()[0].Value() {
		t.Fatal("LED should settle off at zero brightness")
	}

	if err := manager.SetBrightness(100); err != nil {
		t.Fatal(err)
	}
	waitLEDTarget(t, manager, 100)
}

func TestLEDManagerRejectsInvalidBrightness(t *testing.T) {
	manager, err := NewLEDManager(&SimulatedBackend{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := manager.SetBrightness(-1); err == nil {
		t.Fatal("expected negative brightness error")
	}
	if err := manager.SetBrightness(101); err == nil {
		t.Fatal("expected >100 brightness error")
	}
}

func TestLEDManagerAllowsEmptyConfiguration(t *testing.T) {
	manager, err := NewLEDManager(&SimulatedBackend{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if manager.Count() != 0 {
		t.Fatalf("count=%d want 0", manager.Count())
	}
}
