package server

import (
	"context"
	"errors"
	"log"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/remote"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

// remoteDefaultKeys are the media keys every Bluetooth remote sends for these
// actions: KEY_PLAYPAUSE, KEY_PLAYCD, KEY_PAUSECD, KEY_NEXTSONG,
// KEY_PREVIOUSSONG, KEY_VOLUMEUP, KEY_VOLUMEDOWN.
var remoteDefaultKeys = map[string]string{
	"164": "play_pause", "200": "play_pause", "201": "play_pause", "163": "next",
	"165": "previous", "115": "volume_up", "114": "volume_down",
}

const remoteLearnTimeout = 60 * time.Second

type remoteRuntime struct {
	mu       sync.Mutex // serialises start and stop
	listener *remote.Listener
	sysDir   string // test overrides
	devDir   string
}

// remoteKeys merges the saved overrides into the defaults.
func remoteKeys(overrides map[string]string) map[string]string {
	keys := maps.Clone(remoteDefaultKeys)
	maps.Copy(keys, overrides)
	return keys
}

// StartRemote (re)starts reading the selected remote control; without one it
// only stops.
func (a *API) StartRemote() error {
	a.remote.mu.Lock()
	defer a.remote.mu.Unlock()
	if a.remote.listener != nil {
		a.remote.listener.Close()
		a.remote.listener = nil
	}
	if a.Store == nil {
		return nil
	}
	settings, err := a.Store.LoadRemoteSettings()
	if err != nil || settings.Address == "" {
		return err
	}
	keys := remoteKeys(settings.Keys)
	listener, err := remote.Start(remote.Options{
		Address: settings.Address, SysDir: a.remote.sysDir, DevDir: a.remote.devDir,
		OnKey: func(code uint16, repeat bool) { a.onRemoteKey(keys[strconv.Itoa(int(code))], repeat) },
	})
	if err != nil {
		return err
	}
	a.remote.listener = listener
	return nil
}

// onRemoteKey treats a key like the hardware button with the same action.
func (a *API) onRemoteKey(name string, repeat bool) {
	if remoteRuns(name, repeat) {
		a.inputDone("remote "+name, a.runInputAction(store.InputAction{Do: name}, "remote control"))
	}
}

// remoteButton says whether a key event runs an action; a held key only
// repeats the volume.
func remoteRuns(name string, repeat bool) bool {
	return slices.Contains(store.ControlActions, name) && (!repeat || name == "volume_up" || name == "volume_down")
}

func (a *API) remoteListener() *remote.Listener {
	a.remote.mu.Lock()
	defer a.remote.mu.Unlock()
	return a.remote.listener
}

// inputOwnedBy reports whether an input device path belongs to the Bluetooth
// address, so that one device is never both RFID reader and remote.
func (a *API) inputOwnedBy(address, devicePath string) bool {
	if address == "" || devicePath == "" {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(devicePath); err == nil {
		devicePath = resolved
	}
	for _, event := range remote.EventsOf(a.remote.sysDir, address) {
		if filepath.Base(devicePath) == event {
			return true
		}
	}
	return false
}

// rfidInputPaths is where the card readers are now: the open reader, else the
// stored identity resolved again. The stored event number may be stale.
func (a *API) rfidInputPaths(settings store.RFIDSettings) []string {
	saved := []store.RFIDExtraReader{savedFirstReader(settings)}
	if a.Store != nil {
		readers, err := a.Store.LoadRFIDExtraReaders()
		if err != nil {
			log.Printf("further card readers: %v", err)
		}
		saved = append(saved, readers...)
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	slots := state.slots
	state.mu.Unlock()
	var paths []string
	for _, r := range saved {
		if reader := slots[r.Slot-1].reader; reader != nil {
			paths = append(paths, reader.Info().DevicePath)
			continue
		}
		identity := rfid.DeviceIdentity(r.Identity)
		if identity.Empty() {
			paths = append(paths, r.DevicePath)
			continue
		}
		if path, found, err := rfid.ResolveDeviceIdentity(a.rfidSysfsRoot(), a.rfidByIDRoot(), identity, a.otherReaderPaths(r.Slot-1)...); err == nil && found {
			paths = append(paths, path)
		}
	}
	return paths
}

func (a *API) registerRemoteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/remote", a.getRemote)
	mux.HandleFunc("PUT /api/admin/remote", a.putRemote)
	mux.HandleFunc("POST /api/admin/remote/learn", a.learnRemoteKey)
}

func (a *API) getRemote(w http.ResponseWriter, _ *http.Request) {
	if a.Store == nil {
		problem(w, 503, errors.New("persistent store unavailable"))
		return
	}
	settings, err := a.Store.LoadRemoteSettings()
	if err != nil {
		problem(w, 500, err)
		return
	}
	var status remote.Status
	if l := a.remoteListener(); l != nil {
		status = l.Status()
	}
	jsonResponse(w, 200, map[string]any{
		"settings": settings, "keys": remoteKeys(settings.Keys), "status": status,
		"devices": remote.Devices(a.remote.sysDir), "actions": store.RemoteActions,
	})
}

func (a *API) putRemote(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		problem(w, 503, errors.New("persistent store unavailable"))
		return
	}
	var v store.RemoteSettings
	if err := decode(w, r, &v); err != nil {
		problem(w, 400, err)
		return
	}
	v, err := v.Normalize()
	if err != nil {
		problem(w, 400, errors.New("remote_error_invalid"))
		return
	}
	box, _, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		problem(w, 500, err)
		return
	}
	if box.RFID.Enabled && slices.ContainsFunc(a.rfidInputPaths(box.RFID), func(path string) bool { return a.inputOwnedBy(v.Address, path) }) {
		problem(w, 409, errors.New("remote_error_rfid"))
		return
	}
	// A default needs no override of its own.
	for code, action := range v.Keys {
		if remoteDefaultKeys[code] == action {
			delete(v.Keys, code)
		}
	}
	if err := a.Store.SaveRemoteSettings(v); err != nil {
		problem(w, 500, err)
		return
	}
	if err := a.StartRemote(); err != nil {
		log.Printf("remote control: %v", err)
		problem(w, 502, errors.New("remote_error_start"))
		return
	}
	a.getRemote(w, r)
}

func (a *API) learnRemoteKey(w http.ResponseWriter, r *http.Request) {
	l := a.remoteListener()
	if l == nil || !l.Status().Connected {
		problem(w, 409, errors.New("remote_error_not_connected"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), remoteLearnTimeout)
	defer cancel()
	code, err := l.Learn(ctx)
	if err != nil {
		message := "remote_error_no_key"
		if strings.Contains(err.Error(), "already") {
			message = "remote_error_busy"
		}
		problem(w, 409, errors.New(message))
		return
	}
	jsonResponse(w, 200, map[string]int{"code": int(code)})
}
