package server

import (
	"testing"
	"time"

	"mupibox/internal/gpio"
	"mupibox/internal/store"
)

func TestRotaryPushSwitchOpensAndClosesThirdGPIO(t *testing.T) {
	backend := &gpio.SimulatedBackend{}
	api := &API{GPIOBackend: backend}
	cfg := store.RotarySettings{
		Enabled: true, ClockPin: 5, DataPin: 6, PullMode: "up",
		PressPin: 22, PressPullMode: "up", PressAction: "next", PressDebounceMS: 50,
	}
	if err := api.StartRotaryManager(cfg); err != nil {
		t.Fatal(err)
	}
	if got := len(backend.Lines()); got != 3 {
		t.Fatalf("expected 3 GPIO lines, got %d", got)
	}
	// A debounced press must never generate a volume step: only the SW line.
	backend.Lines()[2].Inject(gpio.Edge{Pressed: true, At: time.Now()})
	api.StopRotaryManager()
	if api.rotaryManager != nil || api.rotaryPressManager != nil {
		t.Fatal("rotary resources not released")
	}
	cfg.PressPin = 0
	if err := api.StartRotaryManager(cfg); err != nil {
		t.Fatal(err)
	}
	if got := len(backend.Lines()); got != 5 {
		t.Fatalf("rotary without SW should open 2 further lines, got %d", got)
	}
	api.StopRotaryManager()
}
