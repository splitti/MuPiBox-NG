package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type gatewayPingExit int

func (e gatewayPingExit) Error() string { return "ping failed" }
func (e gatewayPingExit) ExitCode() int { return int(e) }

func TestProbeIPv4Gateway(t *testing.T) {
	const ip = "192.0.2.1"
	const good = ip + " dev wlan0 lladdr 02:98:00:00:00:01 REACHABLE"
	for _, tt := range []struct {
		name      string
		ping      error
		neigh     string
		neighErr  error
		wantOK    bool
		wantNeigh bool
	}{
		{"icmp success", nil, "", nil, true, false},
		{"icmp blocked", gatewayPingExit(1), good, nil, true, true},
		{"filtered ip output", gatewayPingExit(1), ip + " lladdr 02:98:00:00:00:01 REACHABLE", nil, true, true},
		{"wrong interface", gatewayPingExit(1), ip + " dev eth0 lladdr 02:98:00:00:00:01 REACHABLE", nil, false, true},
		{"wrong gateway", gatewayPingExit(1), "192.0.2.2 dev wlan0 lladdr 02:98:00:00:00:01 REACHABLE", nil, false, true},
		{"stale", gatewayPingExit(1), ip + " lladdr 02:98:00:00:00:01 STALE", nil, false, true},
		{"delay", gatewayPingExit(1), ip + " lladdr 02:98:00:00:00:01 DELAY", nil, false, true},
		{"probe", gatewayPingExit(1), ip + " lladdr 02:98:00:00:00:01 PROBE", nil, false, true},
		{"permanent", gatewayPingExit(1), ip + " lladdr 02:98:00:00:00:01 PERMANENT", nil, false, true},
		{"incomplete", gatewayPingExit(1), ip + " INCOMPLETE", nil, false, true},
		{"failed", gatewayPingExit(1), ip + " FAILED", nil, false, true},
		{"missing mac", gatewayPingExit(1), ip + " dev wlan0 REACHABLE", nil, false, true},
		{"bad mac", gatewayPingExit(1), ip + " lladdr 00:00:00:00:00:00 REACHABLE", nil, false, true},
		{"no neighbour", gatewayPingExit(1), "", nil, false, true},
		{"neighbour command failure", gatewayPingExit(1), good, errors.New("ip failed"), false, true},
		{"ping execution failure", gatewayPingExit(2), good, nil, false, false},
		{"missing ping", errors.New("not found"), good, nil, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls [][]string
			err := probeIPv4Gateway(context.Background(), "wlan0", ip, func(_ context.Context, cmd string, args ...string) ([]byte, error) {
				calls = append(calls, append([]string{cmd}, args...))
				if cmd == "ping" {
					return nil, tt.ping
				}
				return []byte(tt.neigh), tt.neighErr
			})
			if (err == nil) != tt.wantOK {
				t.Fatalf("got %v, want success %t", err, tt.wantOK)
			}
			want := [][]string{{"ping", "-I", "wlan0", "-c", "2", "-W", "2", ip}}
			if tt.wantNeigh {
				want = append(want, []string{"ip", "-4", "neigh", "show", "to", ip, "dev", "wlan0"})
			}
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("calls %v, want %v", calls, want)
			}
		})
	}
}

func TestProbeIPv4GatewayCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	err := probeIPv4Gateway(ctx, "wlan0", "192.0.2.1", func(context.Context, string, ...string) ([]byte, error) {
		calls++
		return nil, gatewayPingExit(1)
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}
