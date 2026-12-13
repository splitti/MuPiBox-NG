package server

import (
	"strings"
	"testing"
)

func TestDefaultIPv4RoutesSortedByMetric(t *testing.T) {
	table := `Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT
wlan0 00000000 0102A8C0 0003 0 0 600 00000000 0 0 0
eth0 00000000 0102A8C0 0003 0 0 100 00000000 0 0 0
tun0 00000000 00000000 0001 0 0 25 00000000 0 0 0
eth0 0002A8C0 00000000 0001 0 0 100 00FFFFFF 0 0 0
down0 00000000 00000000 0000 0 0 1 00000000 0 0 0
`
	routes := defaultIPv4Routes(strings.NewReader(table))
	if len(routes) != 3 || routes[0].Interface != "tun0" ||
		routes[1].Interface != "eth0" || routes[2].Interface != "wlan0" {
		t.Fatalf("unexpected routes: %#v", routes)
	}
}

func TestChooseActiveNetworkPrefersDefaultRoute(t *testing.T) {
	candidates := []NetworkStatus{
		{Connected: true, Type: "wifi", Interface: "wlan0", IPv4: "192.168.249.10"},
		{Connected: true, Type: "ethernet", Interface: "eth0", IPv4: "192.168.249.11"},
	}
	cases := []struct {
		name   string
		routes []networkRoute
		want   string
	}{
		{"ethernet preferred", []networkRoute{{Interface: "eth0", Metric: 100}, {Interface: "wlan0", Metric: 600}}, "eth0"},
		{"wifi preferred", []networkRoute{{Interface: "wlan0", Metric: 100}, {Interface: "eth0", Metric: 600}}, "wlan0"},
		{"vpn route ignored", []networkRoute{{Interface: "tun0", Metric: 1}, {Interface: "eth0", Metric: 100}}, "eth0"},
		{"no default route uses ethernet", nil, "eth0"},
		{"missing interface falls back to ethernet", []networkRoute{{Interface: "enp1s0", Metric: 5}}, "eth0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := chooseActiveNetwork(candidates, tc.routes)
			if !got.Connected || got.Interface != tc.want {
				t.Fatalf("got %#v, want %q", got, tc.want)
			}
		})
	}
}

func TestChooseActiveNetworkLANOnlyAndOffline(t *testing.T) {
	lan := NetworkStatus{Connected: true, Type: "ethernet", Interface: "eth0", IPv4: "10.0.0.25"}
	got := chooseActiveNetwork([]NetworkStatus{lan}, nil)
	if got != lan {
		t.Fatalf("LAN-only: got %#v", got)
	}
	if got := chooseActiveNetwork(nil, nil); got.Connected || got.IPv4 != "" {
		t.Fatalf("offline: got %#v", got)
	}
}

func TestNetworkInterfaceType(t *testing.T) {
	cases := map[string]string{
		"eth0": "ethernet", "enp1s0": "ethernet",
		"wlan0": "wifi", "wlp2s0": "wifi",
		"tun0": "", "br0": "", "docker0": "",
	}
	for name, want := range cases {
		if got := networkInterfaceType(name, "wlan0"); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
