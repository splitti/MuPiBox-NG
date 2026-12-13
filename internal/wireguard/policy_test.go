package wireguard

import (
	"strings"
	"testing"
)

func TestFullTunnelNoSilentBypass(t *testing.T) {
	c, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Routes(FullTunnel, nil); err == nil {
		t.Fatal("partial routes accepted")
	}
	full := strings.Replace(sample(), "192.168.178.0/24, fd00::/64", "0.0.0.0/0, ::/0", 1)
	c, err = Parse(full)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := c.Routes(FullTunnel, nil)
	if err != nil || len(routes) != 2 {
		t.Fatal("full route plan rejected")
	}
	c, err = Parse(strings.Replace(full, "DNS = 192.168.178.1\n", "", 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Routes(FullTunnel, nil); err == nil {
		t.Fatal("missing home DNS accepted")
	}
}
func TestDesiredUp(t *testing.T) {
	for _, tc := range []struct {
		a                 Activation
		ready, home, want bool
	}{
		{Disabled, true, false, false}, {Always, true, true, true}, {Automatic, true, true, false},
		{Automatic, true, false, true}, {Always, false, false, false}, {Automatic, false, false, false},
		{Activation("invalid"), true, false, false},
	} {
		if got := DesiredUp(tc.a, tc.ready, tc.home); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
}
