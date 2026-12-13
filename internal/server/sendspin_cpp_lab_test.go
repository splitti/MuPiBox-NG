package server

import (
	"context"
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestCppLabStatusStrictAndRedacted(t *testing.T) {
	valid := "version=1\nclient_id=synthetic-local\nconnected=1\ntrust=paired\nplayer_volume=30\nplayer_muted=1\noutput=null\npairing_code=synthetic-ignored\ntitle=synthetic\n"
	s, err := parseCppLabStatus(valid)
	if err != nil || !s.Connected || !s.Paired || cppEffectiveVolume(s) != 0 {
		t.Fatalf("invalid result: %v", err)
	}
	pw, err := parseCppLabStatus(strings.Replace(valid, "output=null", "output=pipewire:mupibox_audio_bus", 1))
	if err != nil || pw.Output != "pipewire:mupibox_audio_bus" {
		t.Fatal("named PipeWire bus rejected")
	}
	for _, value := range []string{
		strings.Replace(valid, "output=null", "output=pipewire", 1),
		strings.Replace(valid, "player_volume=30", "player_volume=101", 1),
		strings.Replace(valid, "player_muted=1", "player_muted=maybe", 1),
		valid + "client_id=duplicate\n",
		strings.Replace(valid, "client_id=synthetic-local", "client_id=", 1),
	} {
		if _, err := parseCppLabStatus(value); err == nil {
			t.Fatal("invalid status accepted")
		}
	}
	s, err = parseCppLabStatus(strings.Replace(valid, "trust=paired", "trust=unpaired", 1))
	if err != nil || s.Paired {
		t.Fatal("unpaired receiver marked paired")
	}
	var b cppBoundedOutput
	if _, err = b.Write(make([]byte, 65537)); err == nil {
		t.Fatal("oversized output accepted")
	}
}

func TestSelectPairedCppPlayer(t *testing.T) {
	s := cppLabStatus{ClientID: "synthetic-local", Connected: true, Paired: true}
	wrapper := `{"player_id":"wrapper","provider":"universal_player","available":true,"type":"player","output_protocols":[{"protocol_domain":"sendspin","output_protocol_id":"synthetic-local","available":true}]}`
	cases := []struct {
		name, raw string
		want      int
	}{
		{"wrapper", "[" + wrapper + "]", 0},
		{"duplicates", "[" + wrapper + "," + wrapper + "]", -1},
		{"wrong child", "[" + strings.Replace(wrapper, "synthetic-local", "wrong", 1) + "]", -1},
		{"wrong protocol", "[" + strings.Replace(wrapper, "sendspin", "airplay", 1) + "]", -1},
		{"grouped", "[" + strings.Replace(wrapper, "\"type\":\"player\"", "\"type\":\"player\",\"active_group\":\"group\"", 1) + "]", -1},
		{"alternate route", "[" + strings.Replace(wrapper, "\"output_protocols\":[", "\"output_protocols\":[{\"protocol_domain\":\"airplay\",\"available\":true},", 1) + "]", -1},
		{"raw local", `[{"player_id":"synthetic-local","provider":"sendspin","available":true}]`, 0},
		{"unrelated local ID", `[{"player_id":"synthetic-local","provider":"sonos","available":true}]`, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p []map[string]any
			if err := json.Unmarshal([]byte(tc.raw), &p); err != nil {
				t.Fatal(err)
			}
			if got := selectPairedCppPlayer(p, s); got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
			unpaired := s
			unpaired.Paired = false
			if selectPairedCppPlayer(p, unpaired) != -1 {
				t.Fatal("unpaired player selected")
			}
		})
	}
}

func TestCppPairingCodeOnlyDuringUnpairedWindow(t *testing.T) {
	valid := "version=1\nclient_id=synthetic-local\nconnected=1\ntrust=unpaired\nplayer_volume=0\nplayer_muted=1\noutput=null\npairing_code=123456\npairing_window=1\n"
	code, err := cppPairingCode(valid)
	if err != nil || code != "123456" {
		t.Fatal("valid synthetic pairing code not shown")
	}
	for _, v := range []string{
		strings.Replace(valid, "trust=unpaired", "trust=paired", 1),
		strings.Replace(valid, "connected=1", "connected=0", 1),
		strings.Replace(valid, "pairing_window=1", "pairing_window=0", 1),
		strings.Replace(valid, "123456", "abcdef", 1),
		valid + "pairing_code=654321\n",
	} {
		if _, err := cppPairingCode(v); err == nil {
			t.Fatal("unsafe PIN exposure")
		}
	}
}
func TestCppPairingCodeRequiresAuthenticatedAdmin(t *testing.T) {
	api := &API{}
	mux := http.NewServeMux()
	api.registerSendspinRoutes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/admin/sendspin/pairing-code", nil))
	if w.Code != http.StatusUnauthorized || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("unauthenticated pairing code endpoint not protected")
	}
}

func TestCppCeilingRequiresLocalReadback(t *testing.T) {
	valid := "version=1\nclient_id=synthetic-local\nconnected=1\ntrust=paired\nplayer_volume=10\nplayer_muted=0\noutput=null\nplayer_cap=20\n"
	for _, tc := range []struct {
		name, status string
		want         bool
	}{
		{"exact", valid, true}, {"stricter", strings.Replace(valid, "player_cap=20", "player_cap=15", 1), true},
		{"over ceiling", strings.Replace(valid, "player_cap=20", "player_cap=21", 1), false},
		{"unknown", strings.Replace(valid, "player_cap=20\n", "", 1), false},
		{"unsafe level", strings.Replace(valid, "player_volume=10", "player_volume=30", 1), false},
		{"duplicate", valid + "player_cap=20\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls [][]string
			_, err := cppSetCeiling(context.Background(), 20, func(_ context.Context, args ...string) (string, error) {
				calls = append(calls, args)
				return tc.status, nil
			})
			if (err == nil) != tc.want {
				t.Fatalf("err=%v", err)
			}
			if !reflect.DeepEqual(calls, [][]string{{"player-cap", "20"}, {"status-kv"}}) {
				t.Fatal(calls)
			}
		})
	}
}
func TestCppPolicyLimit(t *testing.T) {
	s := store.BoxSettings{Audio: store.AudioSettings{MaxVolume: 60, Device: "alsa/dmix:CARD=MAX98357A,DEV=0"}, Output: store.OutputSettings{TargetID: "local"}}
	if cppPolicyLimit(s, "pipewire") != 60 || cppPolicyLimit(s, "unknown") != 0 {
		t.Fatal("unsafe cap")
	}
	for _, target := range []string{"local-headphones", "ma:remote", "bluetooth:remote"} {
		s.Output.TargetID = target
		if cppPolicyLimit(s, "pipewire") != 0 {
			t.Fatal("unsupported target must stay silent")
		}
	}
}
