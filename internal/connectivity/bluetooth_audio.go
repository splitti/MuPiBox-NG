package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

func bluetoothDeviceAddresses(output string) []string {
	var out []string
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "Device" && bluetoothAddress.MatchString(fields[1]) {
			out = append(out, strings.ToUpper(fields[1]))
		}
	}
	return out
}

// isAudioSink reports whether `bluetoothctl info` lists the A2DP "Audio Sink"
// service, i.e. the device can play audio sent from this box.
func isAudioSink(info string) bool {
	return strings.Contains(info, "Audio Sink") || strings.Contains(strings.ToLower(info), "0000110b-")
}

// SetNoOutputs names the devices that play to the box. Many notebooks could
// also play what the box sends; they are never chosen as its loudspeaker.
func (m *Manager) SetNoOutputs(addresses map[string]bool) {
	m.btMu.Lock()
	m.noOutputs = addresses
	m.btMu.Unlock()
	m.invalidateBluetoothCache()
}

// audioOutput reports whether the box can play to this device.
func (m *Manager) audioOutput(address, info string) bool {
	m.btMu.Lock()
	defer m.btMu.Unlock()
	return isAudioSink(info) && !m.noOutputs[address]
}

// ConnectedBluetoothAudio returns the address of a connected A2DP headset or speaker, or "" if there is none.
func (m *Manager) ConnectedBluetoothAudio(ctx context.Context) (string, error) {
	r := m.runner()
	if _, err := r.LookPath("bluetoothctl"); err != nil {
		return "", errors.New("bluetoothctl is not installed")
	}
	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	devices, err := r.Run(runCtx, "", "bluetoothctl", "devices", "Connected")
	if err != nil {
		return "", err
	}
	for _, address := range bluetoothDeviceAddresses(devices) {
		info, infoErr := r.Run(runCtx, "", "bluetoothctl", "info", address)
		if infoErr == nil && m.audioOutput(address, info) {
			return address, nil
		}
	}
	return "", nil
}

// SelectedBluetoothAudioConnected checks the chosen device, not simply the
// first connected speaker. Other paired speakers must not cause a false
// disconnect/fallback when the selected speaker is still connected.
func (m *Manager) SelectedBluetoothAudioConnected(ctx context.Context, address string) (bool, error) {
	r := m.runner()
	if _, err := r.LookPath("bluetoothctl"); err != nil {
		return false, errors.New("bluetoothctl is not installed")
	}
	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	devices, err := r.Run(runCtx, "", "bluetoothctl", "devices", "Connected")
	if err != nil {
		return false, err
	}
	address = strings.ToUpper(strings.TrimSpace(address))
	found := false
	for _, connected := range bluetoothDeviceAddresses(devices) {
		if connected == address {
			found = true
			break
		}
	}
	if !found {
		return false, nil
	}
	info, err := r.Run(runCtx, "", "bluetoothctl", "info", address)
	if err != nil {
		return false, err
	}
	return isAudioSink(info) && parseBluetoothBool(info, "Connected"), nil
}

// ConnectBluetoothAudio connects one explicitly selected Bluetooth audio device.
func (m *Manager) ConnectBluetoothAudio(ctx context.Context, address string) error {
	return m.BluetoothCommand(ctx, "connect", address)
}

// ConnectTrustedBluetoothAudio tries to connect the first paired and trusted
// audio device that answers (a headset that is switched off simply fails).
func (m *Manager) ConnectTrustedBluetoothAudio(ctx context.Context) error {
	r := m.runner()
	if _, err := r.LookPath("bluetoothctl"); err != nil {
		return errors.New("bluetoothctl is not installed")
	}
	listCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	devices, err := r.Run(listCtx, "", "bluetoothctl", "devices", "Paired")
	cancel()
	if err != nil {
		return err
	}
	for _, address := range bluetoothDeviceAddresses(devices) {
		infoCtx, infoCancel := context.WithTimeout(ctx, 5*time.Second)
		info, infoErr := r.Run(infoCtx, "", "bluetoothctl", "info", address)
		infoCancel()
		if infoErr != nil || !m.audioOutput(address, info) || !parseBluetoothBool(info, "Trusted") || parseBluetoothBool(info, "Connected") {
			continue
		}
		connectCtx, connectCancel := context.WithTimeout(ctx, 12*time.Second)
		output, connectErr := r.Run(connectCtx, "", "bluetoothctl", "--timeout", "10", "connect", address)
		connectCancel()
		if connectErr == nil && !strings.Contains(strings.ToLower(output), "failed to connect") {
			return nil
		}
	}
	return errors.New("no trusted Bluetooth audio device reachable")
}

// pipeWireRuntimeDir is the private runtime directory of mupibox-pipewire.service.
const pipeWireRuntimeDir = "/run/mupibox-pipewire"

// MaxDefaultSinkVolume sets PipeWire's default output (the Bluetooth sink once one is
// connected) to 100 % and unmutes it. A new Bluetooth sink starts at about 40 %, which
// makes the box's own volume scale far too quiet.
func (m *Manager) MaxDefaultSinkVolume(ctx context.Context) error {
	r := m.runner()
	if _, err := r.LookPath("wpctl"); err != nil {
		return errors.New("wpctl is not installed")
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	env := "XDG_RUNTIME_DIR=" + pipeWireRuntimeDir
	if _, err := r.Run(runCtx, "", "env", env, "wpctl", "set-volume", "@DEFAULT_AUDIO_SINK@", "1.0"); err != nil {
		return err
	}
	_, err := r.Run(runCtx, "", "env", env, "wpctl", "set-mute", "@DEFAULT_AUDIO_SINK@", "0")
	return err
}

// BluetoothAudioSinkReady waits for the actual WirePlumber A2DP Audio/Sink.
// bluetoothctl Connected: yes alone can precede bluez_output by seconds.
// Routing the central bus before that point silently falls back to ALSA.
func (m *Manager) BluetoothAudioSinkReady(ctx context.Context, address string) (bool, error) {
	r := m.runner()
	if _, err := r.LookPath("pw-dump"); err != nil {
		return false, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := r.Run(runCtx, "", "env", "XDG_RUNTIME_DIR="+pipeWireRuntimeDir, "PIPEWIRE_RUNTIME_DIR="+pipeWireRuntimeDir, "pw-dump")
	if err != nil {
		return false, err
	}
	return bluetoothAudioSinkInDump([]byte(data), address)
}

func bluetoothAudioSinkInDump(data []byte, address string) (bool, error) {
	var objects []struct {
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal(data, &objects); err != nil {
		return false, err
	}
	token := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(address)), ":", "_")
	if token == "" {
		return false, nil
	}
	for _, object := range objects {
		props := object.Info.Props
		if props["media.class"] != "Audio/Sink" {
			continue
		}
		name, _ := props["node.name"].(string)
		if strings.Contains(strings.ToLower(name), "bluez_output.") && strings.Contains(strings.ToLower(name), token) {
			return true, nil
		}
	}
	return false, nil
}
