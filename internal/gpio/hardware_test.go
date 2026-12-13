package gpio

import (
	"testing"
	"time"
)

func TestFanDutyForTemperature(t *testing.T) {
	cfg := FanConfig{Temp25: 45, Temp50: 55, Temp75: 65, Temp100: 75}
	cases := []struct {
		temp float64
		want int
	}{
		{45, 0}, {45.1, 25}, {55, 25}, {55.1, 50},
		{65, 50}, {65.1, 75}, {75, 75}, {75.1, 100},
	}
	for _, tc := range cases {
		if got := fanDutyForTemperature(tc.temp, cfg); got != tc.want {
			t.Fatalf("temp %.1f: got %d%%, want %d%%", tc.temp, got, tc.want)
		}
	}
}

func TestRotaryManagerReportsFullDetents(t *testing.T) {
	backend := &SimulatedBackend{}
	steps := make(chan int, 4)
	manager, err := NewRotaryManager(backend, RotaryConfig{
		ChipPath: "/dev/gpiochip0", ClockOffset: 5, DataOffset: 6, Pull: PullUp,
	}, func(step int) { steps <- step })
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	lines := backend.Lines()
	if len(lines) != 2 {
		t.Fatalf("opened %d lines, want 2", len(lines))
	}
	now := time.Now()
	// Pull-up starts in state 11. One complete direction:
	// 11 -> 10 -> 00 -> 01 -> 11.
	lines[1].Inject(Edge{Pressed: false, At: now.Add(1 * time.Millisecond)})
	time.Sleep(5 * time.Millisecond)
	lines[0].Inject(Edge{Pressed: false, At: now.Add(2 * time.Millisecond)})
	time.Sleep(5 * time.Millisecond)
	lines[1].Inject(Edge{Pressed: true, At: now.Add(3 * time.Millisecond)})
	time.Sleep(5 * time.Millisecond)
	lines[0].Inject(Edge{Pressed: true, At: now.Add(4 * time.Millisecond)})

	select {
	case got := <-steps:
		if got != -1 {
			t.Fatalf("got step %d, want -1", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for rotary step")
	}
}

func TestRotaryManagerInvertDirection(t *testing.T) {
	backend := &SimulatedBackend{}
	steps := make(chan int, 1)
	manager, err := NewRotaryManager(backend, RotaryConfig{
		ChipPath: "/dev/gpiochip0", ClockOffset: 5, DataOffset: 6,
		Pull: PullUp, InvertDirection: true,
	}, func(step int) { steps <- step })
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	lines := backend.Lines()
	now := time.Now()
	lines[1].Inject(Edge{Pressed: false, At: now.Add(1 * time.Millisecond)})
	time.Sleep(5 * time.Millisecond)
	lines[0].Inject(Edge{Pressed: false, At: now.Add(2 * time.Millisecond)})
	time.Sleep(5 * time.Millisecond)
	lines[1].Inject(Edge{Pressed: true, At: now.Add(3 * time.Millisecond)})
	time.Sleep(5 * time.Millisecond)
	lines[0].Inject(Edge{Pressed: true, At: now.Add(4 * time.Millisecond)})

	select {
	case got := <-steps:
		if got != 1 {
			t.Fatalf("got inverted step %d, want 1", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for inverted rotary step")
	}
}
