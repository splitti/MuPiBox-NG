package memguard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestReadsTotalAndAvailable(t *testing.T) {
	buf := make([]byte, 512)
	good := "MemTotal:         978432 kB\nMemFree:          139264 kB\nMemAvailable:     605184 kB\nBuffers: 1 kB\n"
	for _, text := range []string{good, good + strings.Repeat("Other: 1 kB\n", 200)} {
		total, available, err := read(strings.NewReader(text), buf)
		if err != nil || total != 978432<<10 || available != 605184<<10 {
			t.Fatalf("total %d available %d err %v", total, available, err)
		}
	}
	// A shorter text must not see what the reading before has left.
	for _, text := range []string{"", "MemTotal: 5 kB\n", "MemTotal: x kB\nMemAvailable: 1 kB\n", "MemTotal: 5 kB\nMemAvailable: 1", "MemTotal: 5 kB\nMemAvailable: -1 kB\n"} {
		if _, _, err := read(strings.NewReader(text), buf); err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
	if total, available, err := Free(); err != nil || total <= available || available <= 0 {
		t.Fatalf("this machine: %d %d %v", total, available, err)
	}
}

func TestReserveFitsSmallAndLargeBoxes(t *testing.T) {
	for total, want := range map[int64]int64{256: 64, 955: 955 * mib / 8 / mib, 8000: 200} {
		if got := Reserve(total*mib) / mib; got != want {
			t.Errorf("%d MB: reserve %d, want %d", total, got, want)
		}
	}
}

func TestReadingsGetCloserWithLittleMemory(t *testing.T) {
	for spare, want := range map[int64]time.Duration{0: fastest, 1: fastest, 20: 50 * time.Millisecond, 100: slowest, 4000: slowest} {
		if got := pause(spare * mib); got != want {
			t.Errorf("%d MB: %v, want %v", spare, got, want)
		}
	}
}

func TestWatchReportsOnceAndSurvivesReadErrors(t *testing.T) {
	values := []int64{130, -1, 126, 90, 80}
	n, calls := 0, 0
	watch(context.Background(), func() (int64, int64, error) {
		v := values[n]
		n++
		if v < 0 {
			return 0, 0, errors.New("unreadable")
		}
		return 1000 * mib, v * mib, nil
	}, func() { calls++ })
	if calls != 1 || n != 4 {
		t.Fatalf("calls %d after %d readings", calls, n)
	}
}

func TestWatchEndsWithTheApp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	watch(ctx, func() (int64, int64, error) { return 8000 * mib, 4000 * mib, nil }, func() { t.Fatal("reported") })
}
