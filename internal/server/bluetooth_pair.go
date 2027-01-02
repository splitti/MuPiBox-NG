package server

import (
	"context"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

// connectFirstBluetooth connects one of the devices. The request that selects
// an output has a limit of 25 seconds, so a pair starts with the headphone
// that answers and ConnectMissingHeadphone fetches the other one.
func (a *API) connectFirstBluetooth(ctx context.Context, addresses []string) error {
	var err error
	for i, address := range addresses {
		attempt, cancel := ctx, context.CancelFunc(func() {})
		if i < len(addresses)-1 {
			attempt, cancel = context.WithTimeout(ctx, 11*time.Second)
		}
		err = a.Connectivity.BluetoothCommand(attempt, "connect", address)
		cancel()
		if err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}

// ConnectMissingHeadphone makes one round to connect the absent headphone of
// the selected pair. There is no repetition while the other one plays: looking for
// a switched-off device disturbs the radio both share, and a headphone
// connects by itself when it is switched on.
func (a *API) ConnectMissingHeadphone() {
	if a.Connectivity == nil || !a.pairConnecting.CompareAndSwap(false, true) {
		return
	}
	defer a.pairConnecting.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	first, second := a.selectedHeadphonePair()
	if second == "" {
		return
	}
	for _, address := range []string{first, second} {
		connected, err := a.Connectivity.SelectedBluetoothAudioConnected(ctx, address)
		if err != nil {
			log.Printf("bluetooth pair: %v", err)
			return
		}
		if connected {
			continue
		}
		if err := a.Connectivity.BluetoothCommand(ctx, "connect", address); err != nil {
			log.Printf("bluetooth pair: a headphone is not reachable, the other one plays alone: %v", err)
			return
		}
		// Another output may have been selected during the attempt. Nobody
		// else would disconnect this headphone then.
		a.cppPolicyMu.Lock()
		if settings, err := a.currentSettings(); err == nil && !strings.EqualFold(settings.Output.TargetID, "bluetooth:"+address) &&
			!strings.EqualFold(settings.Output.BluetoothPartner(), address) {
			_ = a.Connectivity.BluetoothCommand(context.WithoutCancel(ctx), "disconnect", address)
		}
		a.cppPolicyMu.Unlock()
	}
}

// releaseHeadphones disconnects what a settings save took out of the playing
// pair. It would stay connected without sound, and no other speaker or phone
// could use it. Bluetooth can take seconds to answer, so cppPolicyMu is not
// held: choosing another output must not wait for it.
func (a *API) releaseHeadphones(before store.OutputSettings) {
	partner := before.BluetoothPartner()
	if partner == "" || a.Connectivity == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dropped := func(address string) bool {
		settings, err := a.currentSettings()
		return err == nil && !strings.EqualFold(settings.Output.TargetID, "bluetooth:"+address) &&
			!strings.EqualFold(settings.Output.BluetoothPartner(), address)
	}
	for _, address := range []string{before.BluetoothPair[0], partner} {
		if !dropped(address) {
			continue
		}
		if connected, err := a.Connectivity.SelectedBluetoothAudioConnected(ctx, address); err != nil || !connected || !dropped(address) {
			continue
		}
		if err := a.Connectivity.BluetoothCommand(ctx, "disconnect", address); err != nil {
			log.Printf("bluetooth pair: a headphone stays connected: %v", err)
		} else if !dropped(address) { // selected again meanwhile
			_ = a.Connectivity.BluetoothCommand(ctx, "connect", address)
		}
	}
}

// forgetHeadphonePair clears the configured pair if the device is part of it.
func (a *API) forgetHeadphonePair(address string) error {
	a.cppPolicyMu.Lock()
	defer a.cppPolicyMu.Unlock()
	settings, err := a.currentSettings()
	if err != nil || a.Store == nil || !slices.ContainsFunc(settings.Output.BluetoothPair, func(member string) bool { return strings.EqualFold(member, address) }) {
		return err
	}
	settings.Output.BluetoothPair, settings.Output.BluetoothPairActive = nil, false
	return a.Store.SaveBoxSettings(settings)
}

// keepHeadphonePair: whether the pair plays is chosen on the box. A settings
// form that was loaded earlier must not end it while target and pair are as
// they are stored.
func keepHeadphonePair(current store.BoxSettings, next *store.BoxSettings) {
	if next.Output.TargetID == current.Output.TargetID && slices.Equal(next.Output.BluetoothPair, current.Output.BluetoothPair) {
		next.Output.BluetoothPairActive = current.Output.BluetoothPairActive
	}
}

// selectedHeadphonePair returns two empty strings unless a pair is selected.
func (a *API) selectedHeadphonePair() (string, string) {
	settings, err := a.currentSettings()
	if err != nil || !settings.Bluetooth.Enabled || a.StandbyActive() {
		return "", ""
	}
	partner := settings.Output.BluetoothPartner()
	if partner == "" {
		return "", ""
	}
	return settings.Output.BluetoothPair[0], partner
}

// bluetoothPairSource lets the Bluetooth monitor treat a pair like one device:
// it is there as long as one of the two headphones is.
type bluetoothPairSource struct {
	*connectivity.Manager
	api      *API
	attempts atomic.Uint32
}

// BluetoothMonitorSource is the device view of the Bluetooth monitor.
func (a *API) BluetoothMonitorSource() *bluetoothPairSource {
	return &bluetoothPairSource{Manager: a.Connectivity, api: a}
}

func (s *bluetoothPairSource) partner(address string) string {
	first, second := s.api.selectedHeadphonePair()
	if !strings.EqualFold(first, address) {
		return ""
	}
	return second
}

func (s *bluetoothPairSource) either(address string, check func(string) (bool, error)) (bool, error) {
	ok, err := check(address)
	if ok || err != nil {
		return ok, err
	}
	if partner := s.partner(address); partner != "" {
		return check(partner)
	}
	return false, nil
}

func (s *bluetoothPairSource) SelectedBluetoothAudioConnected(ctx context.Context, address string) (bool, error) {
	return s.either(address, func(a string) (bool, error) { return s.Manager.SelectedBluetoothAudioConnected(ctx, a) })
}

func (s *bluetoothPairSource) BluetoothAudioSinkReady(ctx context.Context, address string) (bool, error) {
	return s.either(address, func(a string) (bool, error) { return s.Manager.BluetoothAudioSinkReady(ctx, a) })
}

// ConnectBluetoothAudio runs only while both are absent and takes turns.
func (s *bluetoothPairSource) ConnectBluetoothAudio(ctx context.Context, address string) error {
	if partner := s.partner(address); partner != "" && s.attempts.Add(1)%2 == 0 {
		address = partner
	}
	return s.Manager.ConnectBluetoothAudio(ctx, address)
}
