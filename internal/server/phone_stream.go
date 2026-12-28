package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"mupibox/internal/phone"
	"mupibox/internal/store"
)

// The phone stream: a phone plays through the box over Bluetooth
// (internal/phone). For the rest of the box it is one more player with the
// provider ID "phone". It is off until the parents switch it on.

const phoneProvider = "phone"

type phoneRuntime struct {
	once    sync.Once
	manager *phone.Manager
	mu      sync.Mutex // serialises changes of the settings
}

func (a *API) phoneStream() *phone.Manager {
	a.phones.once.Do(func() {
		if a.phones.manager == nil {
			a.phones.manager = phone.New(phoneHost{a})
		}
	})
	return a.phones.manager
}

// StartPhoneStream applies the stored settings.
func (a *API) StartPhoneStream() error {
	if a.Store == nil {
		return nil
	}
	a.phones.mu.Lock()
	defer a.phones.mu.Unlock()
	return a.applyPhoneStream()
}

// applyPhoneStream needs phones.mu.
func (a *API) applyPhoneStream() error {
	v, err := a.Store.LoadPhoneStream()
	for err == nil {
		phones := make([]phone.Phone, 0, len(v.Phones))
		for _, p := range v.Phones {
			phones = append(phones, phone.Phone(p))
		}
		a.phoneStream().Configure(v.Enabled, phones)
		// A phone may have been paired meanwhile.
		applied := v.Phones
		if v, err = a.Store.LoadPhoneStream(); err == nil && slices.Equal(applied, v.Phones) {
			a.phonesAreNoOutputs(v)
			return nil
		}
	}
	return err
}

// A phone or notebook is never the loudspeaker of the box.
func (a *API) phonesAreNoOutputs(v store.PhoneStreamSettings) {
	if a.Connectivity == nil {
		return
	}
	addresses := make(map[string]bool, len(v.Phones))
	for _, p := range v.Phones {
		addresses[p.Address] = true
	}
	a.Connectivity.SetNoOutputs(addresses)
}

// phoneHost is the box as the phone stream sees it.
type phoneHost struct{ a *API }

func (h phoneHost) Claim(ctx context.Context) error {
	a := h.a
	if a.StandbyActive() {
		return errors.New("the box is in standby")
	}
	if a.alarmRinging() {
		return errors.New("the alarm rings")
	}
	if err := a.parentalPlaybackAllowed(phoneProvider); err != nil {
		return err
	}
	return a.pauseBoxPlayers(ctx)
}

func (h phoneHost) Others() (playing phone.Sources) {
	a := h.a
	if a.Player != nil {
		if state, _, _, _, _ := a.Player.MediaIdentity(); state == "playing" {
			playing |= 1
		}
	}
	if a.Spotify != nil && a.Spotify.Status().Playing() {
		playing |= 2
	}
	if state, _, active := a.sendspinPlaybackSnapshot(); active && (state == "playing" || state == "buffering") {
		playing |= 4
	}
	return playing
}

func (h phoneHost) Volume() int { return h.a.clampBoxVolume(h.a.currentBoxVolume()) }

func (h phoneHost) Paired(p phone.Phone) error {
	a := h.a
	if a.Store == nil {
		return errors.New("store unavailable")
	}
	// Not under phones.mu: whoever holds it may wait for the phone stream.
	if err := a.Store.AddPhone(store.PhoneDevice(p)); err != nil {
		return err
	}
	if v, err := a.Store.LoadPhoneStream(); err == nil {
		a.phonesAreNoOutputs(v)
	}
	return nil
}

// phoneNowPlaying is the phone as the active source. It has no length: the
// box can neither seek in it nor know when its album ends.
func (a *API) phoneNowPlaying() (nowPlayingResponse, bool) {
	s := a.phoneStream().Status()
	if s.State != "playing" && s.State != "paused" {
		return nowPlayingResponse{}, false
	}
	return nowPlayingResponse{Source: phoneProvider, State: s.State, Provider: phoneProvider,
		Title: firstText(s.Title, s.Name), Artist: s.Artist, Album: s.Album, Live: true}, true
}

// controlPhone passes a transport command on. The rules of the parents are
// checked by the caller and again when the phone starts to play.
func (a *API) controlPhone(ctx context.Context, cmd TransportCommand) error {
	switch cmd {
	case CommandPlayPause:
		return a.phoneStream().Command(ctx, "toggle")
	case CommandStop:
		return a.phoneStream().Command(ctx, "stop")
	case CommandNext, CommandPrevious, CommandShuffle, CommandRepeat:
		return a.phoneStream().Command(ctx, string(cmd))
	}
	return phone.ErrNoControl
}

// openPhonePairing makes the box visible for the time the parents chose.
func (a *API) openPhonePairing(ctx context.Context) error {
	if a.Store == nil {
		return errors.New("store unavailable")
	}
	v, err := a.Store.LoadPhoneStream()
	if err != nil {
		return err
	}
	if len(v.Phones) >= store.MaxPhones {
		return errors.New("too many phones: remove one first")
	}
	return a.phoneStream().OpenPairing(ctx, time.Duration(v.PairMinutes)*time.Minute)
}

// pressPhonePair is the button for it. The display says what to do.
func (a *API) pressPhonePair(ctx context.Context) error {
	german := a.boxLanguage() == "de"
	err := a.openPhonePairing(ctx)
	if err != nil {
		a.publishUIMessage("MuPiBox", smartLocalized(german, "A phone cannot be paired right now.", "Gerade kann kein Handy gekoppelt werden."), 6000, "phone_pair")
		return err
	}
	a.publishUIMessage("MuPiBox", smartLocalized(german, "Choose this box in the Bluetooth settings of the phone.", "Wähle diese Box in den Bluetooth-Einstellungen des Handys."), 10000, "phone_pair")
	return nil
}

type phoneAdminState struct {
	store.PhoneStreamSettings
	BluetoothEnabled bool         `json:"bluetooth_enabled"`
	MaxPhones        int          `json:"max_phones"`
	Status           phone.Status `json:"status"`
}

func (a *API) phoneAdmin() (phoneAdminState, error) {
	if a.Store == nil {
		return phoneAdminState{}, errors.New("store unavailable")
	}
	v, err := a.Store.LoadPhoneStream()
	if err != nil {
		return phoneAdminState{}, err
	}
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		return phoneAdminState{}, err
	}
	return phoneAdminState{PhoneStreamSettings: v, BluetoothEnabled: settings.Bluetooth.Enabled, MaxPhones: store.MaxPhones, Status: a.phoneStream().Status()}, nil
}

func (a *API) registerPhoneRoutes(mux *http.ServeMux) {
	answer := func(w http.ResponseWriter) {
		state, err := a.phoneAdmin()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, state)
	}
	// For the display. Keys go through /api/transport like for every source.
	mux.HandleFunc("GET /api/phone", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.phoneStream().Status())
	})
	mux.HandleFunc("GET /api/admin/phone", func(w http.ResponseWriter, r *http.Request) { answer(w) })
	mux.HandleFunc("PUT /api/admin/phone", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Enabled     *bool `json:"enabled"`
			PairMinutes *int  `json:"pair_minutes"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.PairMinutes != nil && !slices.Contains(store.PhonePairMinutes, *input.PairMinutes) {
			problem(w, http.StatusBadRequest, fmt.Errorf("pair_minutes must be one of %v", store.PhonePairMinutes))
			return
		}
		state, err := a.phoneAdmin()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if input.Enabled != nil && *input.Enabled && !state.BluetoothEnabled {
			problem(w, http.StatusConflict, errors.New("switch Bluetooth on first"))
			return
		}
		a.phones.mu.Lock()
		defer a.phones.mu.Unlock()
		_, err = a.Store.ChangePhoneStream(func(v *store.PhoneStreamSettings) {
			if input.Enabled != nil {
				v.Enabled = *input.Enabled
			}
			if input.PairMinutes != nil {
				v.PairMinutes = *input.PairMinutes
			}
		})
		if err == nil {
			err = a.applyPhoneStream()
		}
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		answer(w)
	})
	mux.HandleFunc("POST /api/admin/phone/pairing", func(w http.ResponseWriter, r *http.Request) {
		if err := a.openPhonePairing(r.Context()); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		answer(w)
	})
	mux.HandleFunc("DELETE /api/admin/phone/pairing", func(w http.ResponseWriter, r *http.Request) {
		a.phoneStream().ClosePairing()
		answer(w)
	})
	mux.HandleFunc("DELETE /api/admin/phone/phones/{address}", func(w http.ResponseWriter, r *http.Request) {
		address := strings.ToUpper(r.PathValue("address"))
		if !phone.ValidAddress(address) || a.Store == nil {
			problem(w, http.StatusBadRequest, errors.New("unknown phone"))
			return
		}
		a.phones.mu.Lock()
		defer a.phones.mu.Unlock()
		v, err := a.Store.LoadPhoneStream()
		if err == nil && !slices.ContainsFunc(v.Phones, func(p store.PhoneDevice) bool { return p.Address == address }) {
			problem(w, http.StatusNotFound, errors.New("unknown phone"))
			return
		}
		if err == nil {
			_, err = a.Store.ChangePhoneStream(func(v *store.PhoneStreamSettings) {
				v.Phones = slices.DeleteFunc(v.Phones, func(p store.PhoneDevice) bool { return p.Address == address })
			})
		}
		if err == nil {
			err = a.applyPhoneStream()
		}
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if err := a.phoneStream().Forget(r.Context(), address); err != nil {
			log.Printf("phone stream: unpairing: %v", err)
		}
		answer(w)
	})
}
