package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

type placedReader struct{ *fakeReader }

func (placedReader) ReportRemovals(func() bool) {}

// readersAPI opens fake readers; fail names a device that cannot be opened.
func readersAPI(t *testing.T, action string) (a *API, open map[string]*fakeReader, fail map[string]error) {
	t.Helper()
	a, _ = removalTestAPI(t, action, false)
	open, fail = map[string]*fakeReader{}, map[string]error{}
	factory := func(kind rfid.ReaderType, removal bool) RFIDReaderFactory {
		return func(readerID, devicePath, name string, _ int) (rfid.Reader, error) {
			if err := fail[devicePath]; err != nil {
				return nil, err
			}
			r := newFakeReader(readerID, devicePath)
			r.info.Type, r.info.ReportsRemoval = kind, removal
			open[devicePath] = r
			return placedReader{r}, nil
		}
	}
	a.RFIDReaderFactory = factory(rfid.ReaderTypeHIDKeyboardWedge, false)
	a.RC522ReaderFactory = factory(rfid.ReaderTypeRC522SPI, true)
	a.PN532I2CReaderFactory = factory(rfid.ReaderTypePN532I2C, true)
	a.PN5180ReaderFactory = factory(rfid.ReaderTypePN5180SPI, true)
	t.Cleanup(a.StopRFIDReaders)
	return a, open, fail
}

func placeOn(a *API, slot int, uid string) {
	a.handleRFIDTag(rfid.TagEvent{TagUID: uid, At: time.Now(), Slot: slot})
}
func liftFrom(a *API, slot int, uid string) {
	a.handleRFIDTag(rfid.TagEvent{TagUID: uid, At: time.Now(), Slot: slot, Removed: true})
}

func reader(slot int, kind rfid.ReaderType, path string) store.RFIDExtraReader {
	return store.RFIDExtraReader{Slot: slot, Type: string(kind), DevicePath: path}
}

func mustStart(t *testing.T, a *API, r store.RFIDExtraReader) {
	t.Helper()
	if _, err := a.startReader(r); err != nil {
		t.Fatalf("reader %d: %v", r.Slot, err)
	}
}

func TestLiftingBelongsToTheReaderOfTheCard(t *testing.T) {
	a, _, _ := readersAPI(t, "pause")
	folder, _, err := a.Store.GetRFIDBindingByTagUID("AA11")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.CreateRFIDBinding("", "BB22", "local-folder", folder.TargetID); err != nil {
		t.Fatal(err)
	}
	mustStart(t, a, reader(1, rfid.ReaderTypeRC522SPI, "/dev/spidev0.0"))
	mustStart(t, a, reader(2, rfid.ReaderTypePN532I2C, "/dev/i2c-1"))

	placeOn(a, 0, "AA11")
	placeOn(a, 1, "BB22")
	wantPlayer(t, a, "playing", 2)
	liftFrom(a, 0, "AA11")
	wantPlayer(t, a, "playing", 2) // A had lost to B already
	liftFrom(a, 1, "BB22")
	wantPlayer(t, a, "paused", 2)

	// Back on the other reader: it goes on and belongs to that one now.
	placeOn(a, 0, "BB22")
	wantPlayer(t, a, "playing", 2)
	liftFrom(a, 1, "BB22")
	wantPlayer(t, a, "playing", 2)
	liftFrom(a, 0, "BB22")
	wantPlayer(t, a, "paused", 2)
}

func TestCardMovedBeforeItsRemovalWasSeen(t *testing.T) {
	a, _, _ := readersAPI(t, "pause")
	mustStart(t, a, reader(1, rfid.ReaderTypeRC522SPI, "/dev/spidev0.0"))
	mustStart(t, a, reader(3, rfid.ReaderTypePN532I2C, "/dev/i2c-1"))
	placeOn(a, 0, "AA11")
	placeOn(a, 2, "AA11") // the first reader needs a second to notice
	wantPlayer(t, a, "playing", 1)
	liftFrom(a, 0, "AA11")
	wantPlayer(t, a, "playing", 1)
	liftFrom(a, 2, "AA11")
	wantPlayer(t, a, "paused", 1)
}

func TestReadersDoNotShareAConnection(t *testing.T) {
	a, open, _ := readersAPI(t, "")
	mustStart(t, a, reader(1, rfid.ReaderTypeRC522SPI, "/dev/spidev0.0"))
	mustStart(t, a, reader(2, rfid.ReaderTypeRC522SPI, "/dev/spidev0.1"))
	if _, err := a.startReader(reader(3, rfid.ReaderTypePN5180SPI, "/dev/spidev0.0")); !errors.Is(err, errRFIDSharedPort) {
		t.Fatalf("a taken port: %v", err)
	}
	if open["/dev/spidev0.0"].closed || open["/dev/spidev0.1"].closed {
		t.Fatal("the running reader was closed")
	}
	saved, err := a.Store.LoadRFIDExtraReaders()
	if err != nil || len(saved) != 1 || saved[0].Slot != 2 {
		t.Fatalf("saved = %+v %v", saved, err)
	}
	// The place can be set anew while its own reader holds the port.
	mustStart(t, a, reader(2, rfid.ReaderTypePN5180SPI, "/dev/spidev0.1"))
	if status := a.rfidStatus(); len(status.Readers) != 3 || status.Readers[2].LastError == "" || status.Readers[1].Reader == nil || status.LastError != "" {
		t.Fatalf("status = %+v", status)
	}
}

func TestPortNamesOfTheSameNode(t *testing.T) {
	dir := t.TempDir()
	node, link := filepath.Join(dir, "ttyS0"), filepath.Join(dir, "serial0")
	if err := os.WriteFile(node, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, link); err != nil {
		t.Fatal(err)
	}
	if !sameDeviceNode(node, link) || sameDeviceNode(node, filepath.Join(dir, "ttyS1")) {
		t.Fatal("links to one port are not recognised")
	}
}

func TestReaderLinesAreChecked(t *testing.T) {
	a, _, _ := readersAPI(t, "")
	mustStart(t, a, reader(1, rfid.ReaderTypePN5180SPI, "/dev/spidev0.0"))
	second := reader(2, rfid.ReaderTypePN5180SPI, "/dev/spidev0.1")
	if _, err := a.startReader(second); err == nil {
		t.Fatal("two PN5180 on the same BUSY and RST lines")
	}
	second.BusyPin, second.ResetPin = 5, 5
	if _, err := a.startReader(second); err == nil {
		t.Fatal("BUSY and RST on one line")
	}
	if err := a.Store.SaveInputSettings(store.InputSettings{Keys: []store.InputKey{{Pin: 6}}}); err != nil {
		t.Fatal(err)
	}
	second.ResetPin = 6
	if _, err := a.startReader(second); err == nil {
		t.Fatal("the line of a button was taken")
	}
	second.ResetPin = 22
	mustStart(t, a, second)

	// And the other way round.
	box, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	next := box
	next.Fan.Enabled, next.Fan.Pin = true, 22
	if a.checkInputPins(box, next) == nil {
		t.Fatal("the fan took a line of reader 2")
	}
	if err := a.checkInputPins(next, next); err != nil {
		t.Fatalf("an old conflict blocks other settings: %v", err)
	}
	users, err := a.gpioUsers()
	if err != nil {
		t.Fatal(err)
	}
	users.inputs.Keys = []store.InputKey{{Pin: 22}}
	if inputPinConflicts(box, users)[22] == "" {
		t.Fatal("a button took a line of reader 2")
	}
	// The bus itself is shared.
	for _, pin := range bootGPIOInventory(box, gpioUsers{readers: users.readers}).Pins {
		if pin.Status == "conflict" {
			t.Fatalf("GPIO %d: %+v", pin.BCM, pin.Assignments)
		}
	}
}

func TestEveryReaderStartsOnItsOwn(t *testing.T) {
	a, open, fail := readersAPI(t, "")
	mustStart(t, a, reader(1, rfid.ReaderTypeRC522SPI, "/dev/spidev0.0"))
	mustStart(t, a, reader(2, rfid.ReaderTypePN532I2C, "/dev/i2c-1"))
	mustStart(t, a, reader(3, rfid.ReaderTypeRC522SPI, "/dev/spidev0.1"))
	a.StopRFIDReaders()
	for path, r := range open {
		if !r.closed {
			t.Fatalf("%s left open", path)
		}
	}
	clear(open)
	fail["/dev/spidev0.0"], fail["/dev/i2c-1"] = os.ErrNotExist, errors.New("no answer")
	box, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	a.StartRFIDReaders(box.RFID)
	if len(open) != 1 || open["/dev/spidev0.1"] == nil {
		t.Fatalf("open = %v", open)
	}
	status := a.rfidStatus()
	if status.Reader != nil || status.LastError != "" || status.Readers[1].LastError != "no answer" || status.Readers[2].Reader == nil {
		t.Fatalf("status = %+v", status)
	}
	// Without a first reader the others start as well.
	a.StopRFIDReaders()
	clear(open)
	a.StartRFIDReaders(store.RFIDSettings{Enabled: true})
	if open["/dev/spidev0.1"] == nil {
		t.Fatal("reader 3 waits for reader 1")
	}
}

// Two readers of one model share their by-id link, and the numbers change.
func TestTwoReadersOfOneModel(t *testing.T) {
	a, open, _ := readersAPI(t, "")
	a.RFIDSysfsRoot, a.RFIDByIDRoot = t.TempDir(), t.TempDir()
	port := func(event, phys string) {
		writeRFIDSysfsDevice(t, a.RFIDSysfsRoot, event, "USB Reader", "ffff", "0035")
		if err := os.WriteFile(filepath.Join(a.RFIDSysfsRoot, event, "device", "phys"), []byte(phys+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	port("event3", "usb-1/input0")
	port("event4", "usb-2/input0")
	mustStart(t, a, reader(1, rfid.ReaderTypeHIDKeyboardWedge, "/dev/input/event3"))
	mustStart(t, a, reader(2, rfid.ReaderTypeHIDKeyboardWedge, "/dev/input/event4"))
	a.StopRFIDReaders()
	clear(open)
	port("event3", "usb-2/input0")
	port("event4", "usb-1/input0")
	box, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	a.StartRFIDReaders(box.RFID)
	status := a.rfidStatus()
	if len(open) != 2 || status.Readers[0].Reader.DevicePath != "/dev/input/event4" || status.Readers[1].Reader.DevicePath != "/dev/input/event3" {
		t.Fatalf("status = %+v", status)
	}
}

func TestReaderRoutes(t *testing.T) {
	a, open, _ := readersAPI(t, "")
	mux := http.NewServeMux()
	a.registerRFIDReaderRoutes(mux)
	call := func(method, path, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	const add = "/api/admin/rfid/reader"
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"device_path":"/dev/spidev0.0","reader_type":"rc522-spi"}`, 200},
		{`{"slot":2,"device_path":"/dev/spidev0.0","reader_type":"rc522-spi"}`, 409},
		{`{"slot":2,"device_path":"/dev/i2c-1","reader_type":"pn532-i2c"}`, 200},
		{`{"slot":2,"device_path":"/etc/passwd","reader_type":"pn532-i2c"}`, 400},
		{`{"slot":4,"device_path":"/dev/i2c-1","reader_type":"pn532-i2c"}`, 400},
		{`{"slot":-1,"device_path":"/dev/i2c-1","reader_type":"pn532-i2c"}`, 400},
	} {
		if got, out := call("POST", add, c.body); got != c.want {
			t.Errorf("%s: %d %v", c.body, got, out)
		}
	}
	if code, _ := call("DELETE", "/api/admin/rfid/readers/1", ""); code != 400 {
		t.Errorf("the first reader was removed: %d", code)
	}
	if code, _ := call("DELETE", "/api/admin/rfid/readers/2", ""); code != 200 || !open["/dev/i2c-1"].closed {
		t.Errorf("reader 2 stays: %d", code)
	}
	if _, out := call("GET", "/api/admin/rfid/status", ""); len(out["readers"].([]any)) != 1 || out["reader"] == nil {
		t.Errorf("status = %v", out)
	}
	// Its port is free again.
	if code, _ := call("POST", add, `{"slot":3,"device_path":"/dev/i2c-1","reader_type":"pn532-i2c"}`); code != 200 {
		t.Errorf("port still taken: %d", code)
	}
}

// The place comes from the reader the event arrived on.
func TestEventsCarryTheirPlace(t *testing.T) {
	a, open, _ := readersAPI(t, "pause")
	mustStart(t, a, reader(1, rfid.ReaderTypeRC522SPI, "/dev/spidev0.0"))
	mustStart(t, a, reader(2, rfid.ReaderTypePN532I2C, "/dev/i2c-1"))
	waitFor := func(state string) {
		t.Helper()
		for until := time.Now().Add(3 * time.Second); a.Player.Status().State != state; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("player = %s, want %s", a.Player.Status().State, state)
			}
		}
	}
	open["/dev/i2c-1"].emit("AA11")
	waitFor("playing")
	open["/dev/spidev0.0"].events <- rfid.TagEvent{TagUID: "AA11", Removed: true}
	open["/dev/i2c-1"].events <- rfid.TagEvent{TagUID: "AA11", Removed: true}
	waitFor("paused")
	state := a.rfidLazyInit()
	state.scanMu.Lock()
	defer state.scanMu.Unlock()
	if state.cardPlayback.slot != 1 {
		t.Fatalf("the card belongs to place %d", state.cardPlayback.slot)
	}
}

// The by-id link points to whichever of two equal readers came last. Both
// places know it; the second one takes what is left.
func TestSharedLinkOfTwoReaders(t *testing.T) {
	a, open, _ := readersAPI(t, "")
	a.RFIDSysfsRoot, a.RFIDByIDRoot = t.TempDir(), t.TempDir()
	writeRFIDSysfsDevice(t, a.RFIDSysfsRoot, "event3", "USB Reader", "ffff", "0035")
	writeRFIDSysfsDevice(t, a.RFIDSysfsRoot, "event4", "USB Reader", "ffff", "0035")
	if err := os.Symlink("../event3", filepath.Join(a.RFIDByIDRoot, "usb-reader")); err != nil {
		t.Fatal(err)
	}
	saved := reader(1, rfid.ReaderTypeHIDKeyboardWedge, "/dev/input/event3")
	saved.Identity = store.RFIDReaderIdentity{ByID: "usb-reader", Name: "USB Reader", Vendor: "ffff", Product: "0035"}
	for slot := 1; slot <= 2; slot++ {
		saved.Slot = slot
		if _, err := a.startSavedReader(saved); err != nil {
			t.Fatalf("reader %d: %v", slot, err)
		}
	}
	if len(open) != 2 {
		t.Fatalf("open = %v", open)
	}
}
