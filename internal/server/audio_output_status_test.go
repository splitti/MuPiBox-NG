package server

import (
	"encoding/json"
	"testing"
)

func TestParseActiveAudioOutputFollowsPhysicalLink(t *testing.T) {
	graph := `[
		{"id":39,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-hdmi.stereo-fallback","node.description":"HDMI Audio"}}},
		{"id":49,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-soc_sound.stereo-fallback","node.description":"MuPiHAT Stereo"}}},
		{"id":60,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"mupibox_audio_bus","node.description":"MuPiBox Audio Bus"}}},
		{"id":61,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Stream/Output/Audio","node.name":"mupibox_audio_bus_output"}}},
		{"id":68,"type":"PipeWire:Interface:Link","info":{"output-node-id":61,"input-node-id":49}},
		{"id":69,"type":"PipeWire:Interface:Link","info":{"output-node-id":61,"input-node-id":49}}
	]`
	got := parseActiveAudioOutput([]byte(graph))
	if !got.Available || got.Name != "MuPiHAT Stereo" || got.Kind != "speaker" {
		t.Fatalf("physical output: %#v", got)
	}
}

func TestParseActiveAudioOutputTracksBluetoothHandoffAndDisconnect(t *testing.T) {
	type node struct {
		ID   int            `json:"id"`
		Type string         `json:"type"`
		Info map[string]any `json:"info"`
	}
	nodes := []node{
		{ID: 30, Type: "PipeWire:Interface:Node", Info: map[string]any{"props": map[string]string{"media.class": "Audio/Sink", "node.name": "bluez_output.AA_BB_CC_DD_EE_FF.1", "node.description": "iClever"}}},
		{ID: 61, Type: "PipeWire:Interface:Node", Info: map[string]any{"props": map[string]string{"node.name": "mupibox_audio_bus_output"}}},
		{ID: 68, Type: "PipeWire:Interface:Link", Info: map[string]any{"output-node-id": 61, "input-node-id": 30}},
	}
	raw, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	got := parseActiveAudioOutput(raw)
	if !got.Available || got.Kind != "bluetooth" || got.Name != "iClever" {
		t.Fatalf("bluetooth output: %#v", got)
	}
	nodes = nodes[:2] // Bluetooth is still listed, but the stream has no active link.
	raw, _ = json.Marshal(nodes)
	if got := parseActiveAudioOutput(raw); got.Available || got.Name != "" {
		t.Fatalf("disconnected output must not be shown as active: %#v", got)
	}
}

func TestParseActiveAudioOutputDoesNotExposeBlueZMAC(t *testing.T) {
	raw := `[
		{"id":30,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"bluez_output.AA_BB_CC_DD_EE_FF.1"}}},
		{"id":61,"type":"PipeWire:Interface:Node","info":{"props":{"node.name":"mupibox_audio_bus_output"}}},
		{"id":68,"type":"PipeWire:Interface:Link","info":{"output-node-id":61,"input-node-id":30}}
	]`
	got := parseActiveAudioOutput([]byte(raw))
	if !got.Available || got.Kind != "bluetooth" || got.Name != "Bluetooth" {
		t.Fatalf("unexpected bluetooth fallback: %#v", got)
	}
}

func TestParseActiveAudioOutputUnavailable(t *testing.T) {
	for _, graph := range []string{"", "{bad", "[]", `[{"id":42,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.example"}}}]`} {
		if got := parseActiveAudioOutput([]byte(graph)); got.Available {
			t.Fatalf("unavailable graph %q incorrectly reports output: %#v", graph, got)
		}
	}
}
