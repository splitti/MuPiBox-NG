package server

import (
	"context"
	"encoding/json"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// audioOutputStatus describes the physical sink currently connected to the
// MuPiBox bus output stream. It is informational and never changes routing.
type audioOutputStatus struct {
	Available bool   `json:"available"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	// More than one while a pair of Bluetooth headphones plays.
	NodeNames []string `json:"-"`
}

type audioOutputCache struct {
	mu      sync.Mutex
	checked time.Time
	status  audioOutputStatus
}

// parseActiveAudioOutput follows PipeWire's actual output links rather than
// trusting the default sink (the virtual MuPiBox bus) or a selected Bluetooth
// device that may currently be disconnected.
func parseActiveAudioOutput(raw []byte) audioOutputStatus {
	var objects []struct {
		ID   int    `json:"id"`
		Type string `json:"type"`
		Info struct {
			Props        map[string]any `json:"props"`
			OutputNodeID int            `json:"output-node-id"`
			InputNodeID  int            `json:"input-node-id"`
		} `json:"info"`
	}
	if json.Unmarshal(raw, &objects) != nil {
		return audioOutputStatus{}
	}
	outputID := 0
	sinks := make(map[int]map[string]any)
	for _, obj := range objects {
		if !strings.HasSuffix(obj.Type, ":Node") {
			continue
		}
		props := obj.Info.Props
		if props["node.name"] == "mupibox_audio_bus_output" {
			outputID = obj.ID
		}
		if props["media.class"] == "Audio/Sink" && props["node.name"] != "mupibox_audio_bus" {
			sinks[obj.ID] = props
		}
	}
	if outputID == 0 {
		return audioOutputStatus{}
	}
	linked := map[int]bool{}
	for _, obj := range objects {
		if strings.HasSuffix(obj.Type, ":Link") && obj.Info.OutputNodeID == outputID && sinks[obj.Info.InputNodeID] != nil {
			linked[obj.Info.InputNodeID] = true
		}
	}
	status := audioOutputStatus{}
	for _, sink := range slices.Sorted(maps.Keys(linked)) {
		props := sinks[sink]
		nodeName, _ := props["node.name"].(string)
		nodeName = strings.ToLower(strings.TrimSpace(nodeName))
		kind := "speaker"
		switch {
		case strings.HasPrefix(nodeName, "bluez_output."):
			kind = "bluetooth"
		case strings.Contains(nodeName, "hdmi"):
			kind = "hdmi"
		case strings.Contains(nodeName, "usb_"):
			kind = "usb"
		}
		// Node descriptions are human-readable, unlike BlueZ node names
		// which contain a device MAC address. Never show those raw IDs.
		name := ""
		for _, key := range []string{"node.description", "node.nick", "device.description", "alsa.card_name"} {
			if value, ok := props[key].(string); ok && strings.TrimSpace(value) != "" {
				name = strings.TrimSpace(value)
				break
			}
		}
		if name == "" {
			switch kind {
			case "bluetooth":
				name = "Bluetooth"
			case "hdmi":
				name = "HDMI"
			case "usb":
				name = "USB Audio"
			default:
				name = "Audioausgang"
			}
		}
		if status.Available {
			name = status.Name + " + " + name
			kind = status.Kind
		}
		status = audioOutputStatus{Available: true, Name: name, Kind: kind, NodeNames: append(status.NodeNames, nodeName)}
	}
	return status
}

func (a *API) currentAudioOutput(ctx context.Context) audioOutputStatus {
	a.audioOutput.mu.Lock()
	defer a.audioOutput.mu.Unlock()
	if !a.audioOutput.checked.IsZero() && time.Since(a.audioOutput.checked) < 2*time.Second {
		return a.audioOutput.status
	}
	checkCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	raw, err := exec.CommandContext(checkCtx, "pw-dump").Output()
	status := audioOutputStatus{}
	if err == nil {
		status = parseActiveAudioOutput(raw)
	}
	a.audioOutput.status = status
	a.audioOutput.checked = time.Now()
	return status
}
