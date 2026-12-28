package server

// Up to three card readers side by side. The first one is the reader the box
// always had: it lives in BoxSettings.RFID and keeps its routes. The others
// have places of their own (store.RFIDExtraReader). A card does the same on
// every reader; only lifting it belongs to the reader it lay on.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

var errRFIDSharedPort = errors.New("this reader needs the same connection as another reader")

// checkRFIDReaderPath restricts device paths to the node a reader type uses.
func checkRFIDReaderPath(readerType rfid.ReaderType, path string) error {
	switch readerType {
	case rfid.ReaderTypeHIDKeyboardWedge:
		if !validRFIDDevicePath.MatchString(path) {
			return errors.New("HID reader device_path must be /dev/input/eventN")
		}
	case rfid.ReaderTypePN532UART:
		if !validPN532SerialPath.MatchString(path) {
			return errors.New("PN532 device_path must be /dev/ttyUSBn, /dev/ttyACMn or /dev/serial/by-id/<device>")
		}
	case rfid.ReaderTypePN532GPIOUART:
		if !validPN532GPIOUARTPath.MatchString(path) {
			return errors.New("PN532 GPIO UART must use /dev/serial0, /dev/ttyAMA0 or /dev/ttyS0")
		}
	case rfid.ReaderTypePN532I2C:
		if !validPN532I2CPath.MatchString(path) {
			return errors.New("PN532 I2C must use /dev/i2c-1")
		}
	case rfid.ReaderTypePN532SPI, rfid.ReaderTypeRC522SPI, rfid.ReaderTypePN5180SPI:
		if !validRC522SPIPath.MatchString(path) {
			return fmt.Errorf("%s must use /dev/spidev0.0 or /dev/spidev0.1", readerType)
		}
	default:
		return errors.New("unsupported reader_type")
	}
	return nil
}

func sameDeviceNode(a, b string) bool {
	node := func(path string) string {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return resolved
		}
		return path
	}
	return node(a) == node(b)
}

// otherReaderPaths lists the devices the readers at the other places have open.
func (a *API) otherReaderPaths(slot int) []string {
	state := a.rfidLazyInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	var paths []string
	for i := range state.slots {
		if reader := state.slots[i].reader; i != slot && reader != nil {
			if info := reader.Info(); info.Status == rfid.ReaderStatusConnected {
				paths = append(paths, info.DevicePath)
			}
		}
	}
	return paths
}

// StartRFIDReader opens devicePath as the first reader, persists the
// selection (so the admin portal can show "which reader" across restarts)
// -- including a freshly (re)computed DeviceIdentity for devicePath, so
// every explicit selection (an admin picking a candidate, or a successful
// migration fallback in StartRFIDReaderFromSettings) keeps the stored
// identity in sync with reality -- and starts consuming its tag events in
// the background. Replaces the reader that was open at this place.
//
// devicePath is trusted here: this is called either with a path the admin
// just picked from DetectCandidateReaders' own live scan, or with a path
// StartRFIDReaderFromSettings itself just re-resolved from a stored
// identity -- never with an unvalidated raw path from settings.
func (a *API) StartRFIDReader(devicePath, name string) (rfid.ReaderInfo, error) {
	return a.StartRFIDReaderWithType(rfid.ReaderTypeHIDKeyboardWedge, devicePath, name)
}

// StartRFIDReaderWithType opens the first reader through the given transport.
// The type is persisted so the same transport is restored after a reboot.
func (a *API) StartRFIDReaderWithType(readerType rfid.ReaderType, devicePath, name string) (rfid.ReaderInfo, error) {
	return a.startReader(store.RFIDExtraReader{Slot: 1, Type: string(readerType), DevicePath: devicePath, Name: name})
}

// startReader opens the reader of one place (Slot 1..3) and remembers it.
func (a *API) startReader(want store.RFIDExtraReader) (rfid.ReaderInfo, error) {
	readerType, slot := normalizeRFIDReaderType(rfid.ReaderType(want.Type)), want.Slot-1
	want.Type = string(readerType)
	switch readerType {
	case rfid.ReaderTypeHIDKeyboardWedge, rfid.ReaderTypePN532UART, rfid.ReaderTypeRC522SPI, rfid.ReaderTypePN532SPI,
		rfid.ReaderTypePN532GPIOUART, rfid.ReaderTypePN532I2C, rfid.ReaderTypePN5180SPI:
	default:
		return rfid.ReaderInfo{}, fmt.Errorf("unsupported rfid reader type %q", readerType)
	}
	if slot < 0 || slot >= store.MaxRFIDReaders {
		return rfid.ReaderInfo{}, errors.New("unknown reader place")
	}
	if readerType == rfid.ReaderTypeHIDKeyboardWedge && a.Store != nil {
		if r, err := a.Store.LoadRemoteSettings(); err == nil && a.inputOwnedBy(r.Address, want.DevicePath) {
			return rfid.ReaderInfo{}, errors.New("this device is the selected remote control")
		}
	}

	state := a.rfidLazyInit()
	state.setupMu.Lock()
	defer state.setupMu.Unlock()
	settings, ok, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		return rfid.ReaderInfo{}, err
	}
	readerID := "reader-" + string(readerType) + "-" + want.DevicePath
	if slot > 0 {
		readerID = fmt.Sprintf("reader%d-%s-%s", want.Slot, readerType, want.DevicePath)
	}
	fail := func(err error) (rfid.ReaderInfo, error) {
		attempted := rfid.ReaderInfo{
			ReaderID: readerID, Type: readerType, DevicePath: want.DevicePath,
			Name: want.Name, Status: rfid.ReaderStatusDisconnected,
		}
		state.mu.Lock()
		state.slots[slot].lastConnectError = err
		state.slots[slot].lastAttempt = &attempted
		state.mu.Unlock()
		return rfid.ReaderInfo{}, err
	}
	for _, path := range a.otherReaderPaths(slot) {
		if sameDeviceNode(path, want.DevicePath) {
			return fail(errRFIDSharedPort)
		}
	}
	if slot == 0 {
		want.BusyPin, want.ResetPin = settings.RFID.BusyPin, settings.RFID.ResetPin
		if ok && readerType == rfid.ReaderTypePN5180SPI {
			// Its two lines come from the box settings: check them once more
			// before touching GPIOs.
			check := settings
			check.RFID.Enabled = true
			check.RFID.SelectedReaderType = string(readerType)
			check.RFID.SelectedReaderDevicePath = want.DevicePath
			if err := store.ValidateBoxSettings(check); err != nil {
				return fail(err)
			}
		}
	} else if err := a.checkReaderPins(settings, want); err != nil {
		return fail(err)
	}

	// The same device, or a PN5180 with its exclusively held GPIO lines,
	// cannot be opened a second time: let go of the old reader first.
	state.mu.Lock()
	var held rfid.Reader
	if old := state.slots[slot].reader; old != nil {
		if info := old.Info(); info.DevicePath == want.DevicePath || info.Type == rfid.ReaderTypePN5180SPI {
			held, state.slots[slot].reader = old, nil
		}
	}
	state.mu.Unlock()
	if held != nil {
		_ = held.Close()
	}
	reader, err := a.rfidReaderFactory(readerType, want.BusyPin, want.ResetPin)(readerID, want.DevicePath, want.Name, settings.RFID.DebounceMS)
	if err != nil {
		return fail(err)
	}
	if reporter, can := reader.(rfid.RemovalReporter); can {
		reporter.ReportRemovals(func() bool { return a.rfidRemoveAction() != "" })
	}

	state.mu.Lock()
	old := state.slots[slot].reader
	state.slots[slot] = rfidSlot{reader: reader}
	state.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	a.runBackground(func(ctx context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case ev, chOk := <-reader.Events():
				if !chOk {
					return
				}
				ev.Slot = slot
				a.handleRFIDTag(ev)
			}
		}
	})

	// Only USB keyboard readers need an identity. The other paths are stable
	// themselves, and an evdev identity must never leak across when switching
	// reader types.
	want.Identity = store.RFIDReaderIdentity{}
	if readerType == rfid.ReaderTypeHIDKeyboardWedge {
		if identity, found := rfid.IdentityForDevicePath(a.rfidSysfsRoot(), a.rfidByIDRoot(), want.DevicePath); found {
			want.Identity = store.RFIDReaderIdentity(identity)
		}
	}
	if a.Store != nil && slot > 0 {
		if err := a.Store.SaveRFIDExtraReader(want); err != nil {
			log.Printf("card reader %d is not remembered: %v", want.Slot, err)
		}
	} else if ok && a.Store != nil {
		settings.RFID.SelectedReaderID = readerID
		settings.RFID.SelectedReaderType = want.Type
		settings.RFID.SelectedReaderDevicePath = want.DevicePath
		settings.RFID.SelectedReaderName = want.Name
		settings.RFID.SelectedReaderIdentity = want.Identity
		_ = a.Store.SaveBoxSettings(settings)
	}
	return reader.Info(), nil
}

// StartRFIDReaderFromSettings restores the first reader. HID readers keep
// their stable evdev identity/re-resolution. PN532 USB/UART uses the persisted
// serial path; candidate detection prefers /dev/serial/by-id so that path
// remains stable across ttyUSB renumbering.
func (a *API) StartRFIDReaderFromSettings(settings store.RFIDSettings) (rfid.ReaderInfo, error) {
	return a.startSavedReader(savedFirstReader(settings))
}

func savedFirstReader(settings store.RFIDSettings) store.RFIDExtraReader {
	return store.RFIDExtraReader{Slot: 1, Type: settings.SelectedReaderType, DevicePath: settings.SelectedReaderDevicePath,
		Name: settings.SelectedReaderName, Identity: settings.SelectedReaderIdentity, BusyPin: settings.BusyPin, ResetPin: settings.ResetPin}
}

// StartRFIDReaders restores every reader. One that is missing or broken does
// not keep the others from starting; the earlier place wins a shared port.
func (a *API) StartRFIDReaders(settings store.RFIDSettings) {
	if first := savedFirstReader(settings); first.DevicePath != "" || !rfid.DeviceIdentity(first.Identity).Empty() {
		if _, err := a.startSavedReader(first); err != nil {
			log.Printf("rfid reader unavailable, continuing without it: %v", err)
		}
	}
	if a.Store == nil {
		return
	}
	readers, err := a.Store.LoadRFIDExtraReaders()
	if err != nil {
		log.Printf("further card readers: %v", err)
		return
	}
	for _, r := range readers {
		if _, err := a.startSavedReader(r); err != nil {
			log.Printf("card reader %d unavailable, continuing without it: %v", r.Slot, err)
		}
	}
}

func (a *API) startSavedReader(saved store.RFIDExtraReader) (rfid.ReaderInfo, error) {
	state, slot := a.rfidLazyInit(), saved.Slot-1
	failed := func(err error) (rfid.ReaderInfo, error) {
		state.mu.Lock()
		state.slots[slot].lastConnectError = err
		state.mu.Unlock()
		return rfid.ReaderInfo{}, err
	}
	readerType := normalizeRFIDReaderType(rfid.ReaderType(saved.Type))
	if identity := rfid.DeviceIdentity(saved.Identity); readerType == rfid.ReaderTypeHIDKeyboardWedge && !identity.Empty() {
		resolved, found, err := rfid.ResolveDeviceIdentity(a.rfidSysfsRoot(), a.rfidByIDRoot(), identity, a.otherReaderPaths(slot)...)
		if err != nil {
			return failed(err)
		}
		if !found {
			return failed(errRFIDReaderNotPresent)
		}
		saved.DevicePath = resolved
	}
	if saved.DevicePath == "" {
		return rfid.ReaderInfo{}, errRFIDReaderNotPresent
	}
	if readerType != rfid.ReaderTypeHIDKeyboardWedge {
		if err := checkRFIDReaderPath(readerType, saved.DevicePath); err != nil {
			return failed(err)
		}
	}
	info, err := a.startReader(saved)
	if err != nil && readerType != rfid.ReaderTypeHIDKeyboardWedge && errors.Is(err, os.ErrNotExist) {
		return failed(errRFIDReaderNotPresent)
	}
	return info, err
}

// StopRFIDReader closes the first reader, if any.
func (a *API) StopRFIDReader() { a.stopReader(0) }

// StopRFIDReaders closes all of them.
func (a *API) StopRFIDReaders() {
	for slot := range store.MaxRFIDReaders {
		a.stopReader(slot)
	}
}

func (a *API) stopReader(slot int) {
	state := a.rfidLazyInit()
	state.setupMu.Lock()
	defer state.setupMu.Unlock()
	state.mu.Lock()
	reader := state.slots[slot].reader
	state.slots[slot].reader = nil
	state.mu.Unlock()
	if reader != nil {
		_ = reader.Close()
	}
}

type rfidStatusResponse struct {
	Enabled         bool             `json:"enabled"`
	Reader          *rfid.ReaderInfo `json:"reader,omitempty"`
	AttemptedReader *rfid.ReaderInfo `json:"attempted_reader,omitempty"`
	// LastError surfaces the most recent (re)connect failure -- in
	// particular "multiple devices match" (rfid.ErrAmbiguousReader),
	// which the admin must resolve by reselecting explicitly rather than
	// have it silently retried. Never set for the normal "not currently
	// connected" case (errRFIDReaderNotPresent) -- an absent reader is not
	// an error, see docs "Reader temporär abwesend -> klarer Status".
	LastError string `json:"last_error,omitempty"`
	// Readers lists every place in use, the first one always.
	Readers    []rfidReaderView `json:"readers"`
	MaxReaders int              `json:"max_readers"`
}

type rfidReaderView struct {
	Slot int `json:"slot"`
	// Saved is what this place is set to; absent if nothing is.
	Saved           *store.RFIDExtraReader `json:"saved,omitempty"`
	Reader          *rfid.ReaderInfo       `json:"reader,omitempty"`
	AttemptedReader *rfid.ReaderInfo       `json:"attempted_reader,omitempty"`
	LastError       string                 `json:"last_error,omitempty"`
}

func (a *API) rfidStatus() rfidStatusResponse {
	settings, _, _ := a.currentBoxSettingsOrDefault()
	saved := map[int]store.RFIDExtraReader{}
	if first := savedFirstReader(settings.RFID); first.DevicePath != "" {
		saved[1] = first
	}
	if a.Store != nil {
		readers, err := a.Store.LoadRFIDExtraReaders()
		if err != nil {
			log.Printf("further card readers: %v", err)
		}
		for _, r := range readers {
			saved[r.Slot] = r
		}
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	slots := state.slots
	state.mu.Unlock()
	// Cards can be bound and used with the wireless reader alone as well.
	resp := rfidStatusResponse{Enabled: settings.RFID.Enabled || slots[bleSlot].reader != nil, MaxReaders: store.MaxRFIDReaders}
	for i, slot := range slots[:store.MaxRFIDReaders] {
		view := rfidReaderView{Slot: i + 1}
		if r, ok := saved[view.Slot]; ok {
			view.Saved = &r
		}
		if slot.reader != nil {
			info := slot.reader.Info()
			view.Reader = &info
		}
		if slot.lastConnectError != nil && !errors.Is(slot.lastConnectError, errRFIDReaderNotPresent) {
			view.LastError = slot.lastConnectError.Error()
			view.AttemptedReader = slot.lastAttempt
		}
		if i == 0 {
			resp.Reader, resp.AttemptedReader, resp.LastError = view.Reader, view.AttemptedReader, view.LastError
		} else if view.Saved == nil && view.Reader == nil && view.LastError == "" {
			continue
		}
		resp.Readers = append(resp.Readers, view)
	}
	return resp
}

func (a *API) registerRFIDReaderRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/rfid/status", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.rfidStatus())
	})
	// Without slot this is the first reader, whose BUSY and RST lines are
	// part of the box settings.
	mux.HandleFunc("POST /api/admin/rfid/reader", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Slot       int             `json:"slot"`
			DevicePath string          `json:"device_path"`
			Name       string          `json:"name"`
			ReaderType rfid.ReaderType `json:"reader_type"`
			BusyPin    int             `json:"busy_pin"`
			ResetPin   int             `json:"reset_pin"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.DevicePath == "" {
			problem(w, http.StatusBadRequest, errors.New("device_path is required"))
			return
		}
		if input.Slot == 0 {
			input.Slot = 1
		}
		if input.Slot < 1 || input.Slot > store.MaxRFIDReaders {
			problem(w, http.StatusBadRequest, errors.New("unknown reader place"))
			return
		}
		readerType := normalizeRFIDReaderType(input.ReaderType)
		if err := checkRFIDReaderPath(readerType, input.DevicePath); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		info, err := a.startReader(store.RFIDExtraReader{Slot: input.Slot, Type: string(readerType), DevicePath: input.DevicePath,
			Name: input.Name, BusyPin: input.BusyPin, ResetPin: input.ResetPin})
		switch {
		case errors.Is(err, errRFIDSharedPort):
			problem(w, http.StatusConflict, err)
		case err != nil:
			problem(w, http.StatusBadGateway, err)
		default:
			jsonResponse(w, http.StatusOK, info)
		}
	})
	mux.HandleFunc("POST /api/admin/rfid/reader/disconnect", func(w http.ResponseWriter, r *http.Request) {
		a.StopRFIDReader()
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	// The second and third reader can be taken away again.
	mux.HandleFunc("DELETE /api/admin/rfid/readers/{slot}", func(w http.ResponseWriter, r *http.Request) {
		slot, err := strconv.Atoi(r.PathValue("slot"))
		if err != nil || slot < 2 || slot > store.MaxRFIDReaders || a.Store == nil {
			problem(w, http.StatusBadRequest, errors.New("unknown reader place"))
			return
		}
		if err := a.Store.DeleteRFIDExtraReader(slot); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.stopReader(slot - 1)
		state := a.rfidLazyInit()
		state.mu.Lock()
		state.slots[slot-1] = rfidSlot{}
		state.mu.Unlock()
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
}
