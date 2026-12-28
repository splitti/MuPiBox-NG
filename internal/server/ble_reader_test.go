package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/blereader"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func TestBLEReaderSettingsKeepTheKeySecret(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	started := 0
	a.ble.start = func(key string) *blereader.Reader {
		started++
		t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent/bus")
		return blereader.Start(key)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.StartBLEReader(ctx)
	defer a.stopBLEReader()
	mux := http.NewServeMux()
	a.registerBLEReaderRoutes(mux)
	put := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/admin/rfid/ble", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, bad := range []string{`{"enabled":true}`, `{"enabled":true,"key":"short"}`, `{"enabled":true,"key":"` + blereader.SampleKey + `"}`} {
		if w := put(bad); w.Code != 400 {
			t.Fatal(bad, w.Code)
		}
	}
	if started != 0 {
		t.Fatal("started without a key")
	}
	const key = "0123456789abcdef-secret"
	for _, body := range []string{`{"enabled":true,"key":"` + key + `"}`, `{"enabled":true,"key":""}`} {
		w := put(body)
		if w.Code != 200 || strings.Contains(w.Body.String(), key) || !strings.Contains(w.Body.String(), `"key_set":true`) {
			t.Fatal(w.Code, w.Body)
		}
	}
	if saved, _ := a.Store.BLEReader(); saved.Key != key || started != 2 {
		t.Fatal("key not kept", started)
	}
	// The wired readers know nothing of it, but cards can be bound.
	if status := a.rfidStatus(); len(status.Readers) != 1 || !status.Enabled {
		t.Fatal(status.Readers)
	}
	if w := put(`{"enabled":false}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.slots[bleSlot].reader != nil {
		t.Fatal("still there")
	}
}

// wirelessCard taps the wireless reader's place, lifted or put on.
func wirelessCard(a *API, uid string, removed bool) {
	a.handleRFIDTag(rfid.TagEvent{ReaderID: "ble", TagUID: uid, At: time.Now(), Removed: removed, Slot: bleSlot})
}

func TestWirelessCardRemovalAndRepeatedTaps(t *testing.T) {
	for _, presence := range []bool{true, false} {
		a, _ := removalTestAPI(t, "pause", false)
		reader := newFakeReader("ble", "")
		reader.info.ReportsRemoval = presence
		state := a.rfidLazyInit()
		state.mu.Lock()
		state.slots[bleSlot] = rfidSlot{reader: reader}
		state.mu.Unlock()
		wirelessCard(a, "AA11", false)
		wantPlayer(t, a, "playing", 1)
		if presence {
			wirelessCard(a, "AA11", true)
			wantPlayer(t, a, "paused", 1)
			continue
		}
		// One-shot: the reader cannot say the card left, so the next tap is
		// a new scan.
		wirelessCard(a, "AA11", false)
		wantPlayer(t, a, "playing", 2)
	}
}
