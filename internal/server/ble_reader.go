package server

// The wireless card reader of MuPiBox Classic, next to the wired ones. Its
// cards do what every card does.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"

	"mupibox/internal/blereader"
	"mupibox/internal/store"
)

// bleSlot is its place behind the wired readers.
const bleSlot = store.MaxRFIDReaders

type bleService struct {
	mu     sync.Mutex
	reader *blereader.Reader
	root   context.Context
	start  func(key string) *blereader.Reader // test seam
}

// StartBLEReader starts listening if the parents switched it on.
func (a *API) StartBLEReader(ctx context.Context) {
	a.ble.mu.Lock()
	a.ble.root = ctx
	a.ble.mu.Unlock()
	a.applyBLEReader()
}

// stopBLEReader ends it for good.
func (a *API) stopBLEReader() {
	a.ble.mu.Lock()
	a.ble.root = nil
	a.ble.mu.Unlock()
	a.applyBLEReader()
}

// applyBLEReader replaces the running reader by what the settings say now.
func (a *API) applyBLEReader() {
	a.ble.mu.Lock()
	defer a.ble.mu.Unlock()
	state := a.rfidLazyInit()
	if a.ble.reader != nil {
		_ = a.ble.reader.Close()
		a.ble.reader = nil
		state.mu.Lock()
		state.slots[bleSlot] = rfidSlot{}
		state.mu.Unlock()
	}
	if a.ble.root == nil || a.ble.root.Err() != nil || a.Store == nil {
		return
	}
	settings, err := a.Store.BLEReader()
	if err != nil {
		log.Printf("wireless card reader: %v", err)
		return
	}
	if !settings.Enabled || blereader.CheckKey(settings.Key) != nil {
		return
	}
	start := a.ble.start
	if start == nil {
		start = blereader.Start
	}
	reader := start(settings.Key)
	reader.ReportRemovals(func() bool { return a.rfidRemoveAction() != "" })
	a.ble.reader = reader
	state.mu.Lock()
	state.slots[bleSlot] = rfidSlot{reader: reader}
	state.mu.Unlock()
	root := a.ble.root
	a.runBackground(func(ctx context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case <-root.Done():
				_ = reader.Close()
				return
			case ev, ok := <-reader.Events():
				if !ok {
					return
				}
				ev.Slot = bleSlot
				a.handleRFIDTag(ev)
			}
		}
	})
}

type bleReaderStatus struct {
	Enabled bool `json:"enabled"`
	KeySet  bool `json:"key_set"`
	blereader.State
}

func (a *API) bleReaderStatus() (bleReaderStatus, error) {
	settings, err := a.Store.BLEReader()
	if err != nil {
		return bleReaderStatus{}, err
	}
	out := bleReaderStatus{Enabled: settings.Enabled, KeySet: settings.Key != ""}
	a.ble.mu.Lock()
	reader := a.ble.reader
	a.ble.mu.Unlock()
	if reader != nil {
		out.State = reader.State()
	}
	return out, nil
}

func (a *API) registerBLEReaderRoutes(mux *http.ServeMux) {
	status := func(w http.ResponseWriter) {
		out, err := a.bleReaderStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, out)
	}
	mux.HandleFunc("GET /api/admin/rfid/ble", func(w http.ResponseWriter, _ *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		status(w)
	})
	mux.HandleFunc("PUT /api/admin/rfid/ble", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input store.BLEReaderSettings
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid input"))
			return
		}
		saved, err := a.Store.BLEReader()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		// An empty field keeps the key.
		if input.Key == "" {
			input.Key = saved.Key
		} else if err := blereader.CheckKey(input.Key); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Enabled && input.Key == "" {
			problem(w, http.StatusBadRequest, blereader.ErrNoKey)
			return
		}
		if err := a.Store.SaveBLEReader(input); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.applyBLEReader()
		status(w)
	})
}
