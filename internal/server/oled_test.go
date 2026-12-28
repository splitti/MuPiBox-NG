package server

import (
	"context"
	"errors"
	"mupibox/internal/updater"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/oled"
	"mupibox/internal/store"
)

type countingBus struct {
	mu             sync.Mutex
	writes, closed int
	fail, hang     bool
}

func (b *countingBus) Write([]byte) error {
	b.mu.Lock()
	b.writes++
	fail, hang := b.fail, b.hang
	b.mu.Unlock()
	if hang {
		time.Sleep(time.Hour)
	}
	if fail {
		return errors.New("no answer")
	}
	return nil
}
func (b *countingBus) Close() error { b.mu.Lock(); b.closed++; b.mu.Unlock(); return nil }
func (b *countingBus) count() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.writes, b.closed
}

func oledTestAPI(t *testing.T, bus *countingBus) (*API, *http.ServeMux) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	a.oled.open = func(int) (oled.Bus, error) { return bus, nil }
	mux := http.NewServeMux()
	a.registerOLEDRoutes(mux)
	return a, mux
}

func putOLED(t *testing.T, mux *http.ServeMux, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("PUT", "/api/admin/oled", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	return w
}

func oledWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func TestOLEDRunsOnlyWhenSwitchedOn(t *testing.T) {
	bus := &countingBus{}
	a, mux := oledTestAPI(t, bus)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.StartOLED(ctx)
	if writes, _ := bus.count(); writes != 0 || a.oled.stop != nil {
		t.Fatal("a switched off display is touched")
	}
	putOLED(t, mux, `{"enabled":true,"height":32,"controller":"sh1106"}`)
	oledWait(t, "nothing drawn", func() bool { w, _ := bus.count(); return w > 3 })
	putOLED(t, mux, `{"enabled":false}`)
	if _, closed := bus.count(); closed != 1 || a.oled.stop != nil {
		t.Fatal("still running after switching off:", closed)
	}
}

func TestASilentOrStuckDisplayHoldsNothingUp(t *testing.T) {
	bus := &countingBus{fail: true}
	a, mux := oledTestAPI(t, bus)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.StartOLED(ctx)
	putOLED(t, mux, `{"enabled":true}`)
	oledWait(t, "the problem is not reported", func() bool {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/admin/oled", nil))
		return strings.Contains(w.Body.String(), "no answer")
	})
	putOLED(t, mux, `{"enabled":false}`)
	bus.mu.Lock()
	bus.fail, bus.hang = false, true
	bus.mu.Unlock()
	before, _ := bus.count()
	putOLED(t, mux, `{"enabled":true}`)
	oledWait(t, "no write", func() bool { w, _ := bus.count(); return w > before })
	start := time.Now()
	putOLED(t, mux, `{"enabled":false}`)
	if time.Since(start) > 4*time.Second {
		t.Fatal("a stuck bus blocks the settings")
	}
}

func TestOLEDSettingsAreNormalized(t *testing.T) {
	v := store.OLEDSettings{Controller: "x", Height: 48, Address: 0x50, Contrast: 900, Mode: "y", SleepMinutes: 7}.Normalize()
	if v.Controller != "ssd1306" || v.Height != 64 || v.Address != 0x3C || v.Contrast != 127 || v.Mode != "full" || v.SleepMinutes != 5 || v.Enabled {
		t.Fatalf("%+v", v)
	}
}

func TestAnUpdateKeepsItsPictureWhenTheServiceStops(t *testing.T) {
	old := updateStatusPath
	defer func() { updateStatusPath = old }()
	updateStatusPath = filepath.Join(t.TempDir(), "status.json")
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	settings := store.DefaultOLEDSettings()
	run := func() int {
		bus := &countingBus{}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := a.driveOLED(ctx, &oledView{api: a, settings: settings, startedAt: time.Now()},
			func(int) (oled.Bus, error) { return bus, nil }); err != nil {
			t.Fatal(err)
		}
		writes, _ := bus.count()
		return writes
	}
	normal := run()
	if err := updater.NewStatusStore(updateStatusPath).Write(updater.Status{State: updater.StateRunning}); err != nil {
		t.Fatal(err)
	}
	// One write less: the command that switches the panel off.
	if updating := run(); updating != normal-1 {
		t.Fatal(normal, updating)
	}
}
