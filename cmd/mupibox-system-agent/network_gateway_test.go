package main

import "testing"

func TestGatewayFromDHCPLeaseUsesMatchingLeaseWithoutNetworkAssumptions(t *testing.T) {
	raw := `
lease {
  interface "wlan0";
  fixed-address 192.168.50.23;
  option routers 192.168.50.1;
}
lease {
  interface "wlan0";
  fixed-address 10.42.7.91;
  option routers 10.42.7.254;
}
lease {
  interface "wlan0";
  fixed-address 172.20.8.44;
  option routers 172.20.8.1;
}
`
	cases := map[string]string{
		"192.168.50.23": "192.168.50.1",
		"10.42.7.91":    "10.42.7.254",
		"172.20.8.44":   "172.20.8.1",
	}
	for ip, want := range cases {
		if got := gatewayFromDHCPLeaseText(raw, ip); got != want {
			t.Fatalf("gateway for %s: got %q, want %q", ip, got, want)
		}
	}
	if got := gatewayFromDHCPLeaseText(raw, "192.0.2.10"); got != "" {
		t.Fatalf("unexpected gateway for unmatched lease: %q", got)
	}
}
