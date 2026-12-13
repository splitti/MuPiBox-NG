package server

import (
	"encoding/json"
	"testing"
)

func TestSelectLocalSendspinPlayer(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	const cryptoID = "ss-test-cryptographic-id"
	cases := []struct {
		name, id, players string
		want              int
	}{
		{"same name without identity", mac, `[{"player_id":"other","name":"MuPiBox"}]`, -1},
		{"known MAC preferred to name", mac, `[{"player_id":"other","name":"MuPiBox"},{"player_id":"local","name":"Different name","device_info":{"mac_address":"02:00:00:00:00:01"}}]`, 1},
		{"two MAC matches", mac, `[{"player_id":"old","available":false,"device_info":{"mac_address":"02:00:00:00:00:01"}},{"player_id":"new","available":true,"device_info":{"mac_address":"02:00:00:00:00:01"}}]`, -1},
		{"modern nested MAC", mac, `[{"player_id":"wrapper","provider":"universal_player","device_info":{"identifiers":{"mac_address":"02:00:00:00:00:01"}}}]`, 0},
		{"legacy exact ID", mac, `[{"player_id":"02:00:00:00:00:01","provider":"sendspin"}]`, 0},
		{"legacy conflicting MAC", mac, `[{"player_id":"02:00:00:00:00:01","device_info":{"mac_address":"02:00:00:00:00:99"}}]`, -1},
		{"legacy unrelated provider", mac, `[{"player_id":"other","provider":"sonos","device_info":{"mac_address":"02:00:00:00:00:01"}}]`, -1},
		{"encrypted wrapper link", cryptoID, `[{"player_id":"old","name":"MuPiBox"},{"player_id":"wrapper","provider":"universal_player","output_protocols":[{"protocol_domain":"sendspin","output_protocol_id":"ss-test-cryptographic-id"}]}]`, 1},
		{"encrypted wrong protocol", cryptoID, `[{"player_id":"wrapper","output_protocols":[{"protocol_domain":"airplay","output_protocol_id":"ss-test-cryptographic-id"}]}]`, -1},
		{"encrypted ambiguous link", cryptoID, `[{"player_id":"a","output_protocols":[{"protocol_domain":"sendspin","output_protocol_id":"ss-test-cryptographic-id"}]},{"player_id":"b","output_protocols":[{"protocol_domain":"sendspin","output_protocol_id":"ss-test-cryptographic-id"}]}]`, -1},
		{"group is not local receiver", cryptoID, `[{"player_id":"ss-test-cryptographic-id","type":"group"}]`, -1},
		{"missing identity", "", `[{"player_id":"one","name":"MuPiBox"}]`, -1},
		{"exact wrapper preferred", mac, `[{"player_id":"old","device_info":{"mac_address":"02:00:00:00:00:01"}},{"player_id":"wrapper","output_protocols":[{"protocol_domain":"sendspin","output_protocol_id":"02:00:00:00:00:01"}]}]`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var players []map[string]any
			if err := json.Unmarshal([]byte(tc.players), &players); err != nil {
				t.Fatal(err)
			}
			if got := selectLocalSendspinPlayer(players, tc.id); got != tc.want {
				t.Fatalf("selected %d, want %d", got, tc.want)
			}
		})
	}
}

func TestLegacySendspinUUIDMatchesLauncher(t *testing.T) {
	if got := legacySendspinUUID("synthetic-test-machine"); got != "50ef002d-edf5-594b-91d7-15d76162ac8c" {
		t.Fatalf("UUID differs from Python launcher: %s", got)
	}
}
