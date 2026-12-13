package server

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestSMBRouteIdentity(t *testing.T) {
	a := smbRouteIdentity([]byte(`[{"dev":"wlan0","gateway":"192.0.2.1","prefsrc":"192.0.2.2","cache":["expires 5sec"]}]`))
	b := smbRouteIdentity([]byte(`[{"dev":"wlan0","gateway":"192.0.2.1","src":"192.0.2.2","table":254,"cache":["expires 1sec"]}]`))
	c := smbRouteIdentity([]byte(`[{"dev":"wg0","prefsrc":"198.51.100.2","table":"51820"}]`))
	d := smbRouteIdentity([]byte(`[{"dev":"wlan0","gateway":"192.0.2.1","prefsrc":"192.0.2.3"}]`))
	e := smbRouteIdentity([]byte(`[{"dev":"wg0","prefsrc":"198.51.100.2","table":51820}]`))
	f := smbRouteIdentity([]byte(`[{"dev":"wg0","prefsrc":"198.51.100.2","table":51821}]`))
	if a == "" || a != b || a == c || a == d || c != e || c == f {
		t.Fatalf("unexpected route identities: %q %q %q %q %q %q", a, b, c, d, e, f)
	}
	for _, raw := range []string{"[]", "broken", `[{"type":"unreachable","dev":"wg0"}]`, `[{"dev":"wg0"},{"dev":"wlan0"}]`} {
		if smbRouteIdentity([]byte(raw)) != "" {
			t.Fatalf("accepted invalid route %s", raw)
		}
	}
}

func TestReadSMBMountPeer(t *testing.T) {
	target := "/var/lib/mupibox-ng/mounts/nas/test"
	line := "42 17 0:44 / " + target + " ro,relatime - cifs //nas/music ro,vers=3.1.1,addr=192.0.2.50,nosharesock"
	peer, ok := readSMBMountPeer(line, target)
	if !ok || peer.mountID != "42" || peer.addr != netip.MustParseAddr("192.0.2.50") {
		t.Fatalf("unexpected mount peer: %v %v", peer, ok)
	}
	v6, ok := readSMBMountPeer(strings.ReplaceAll(line, "192.0.2.50", "2001:db8::50"), target)
	if !ok || v6.addr != netip.MustParseAddr("2001:db8::50") {
		t.Fatalf("unexpected IPv6 peer: %v", v6)
	}
	for _, raw := range []string{
		strings.Replace(line, " ro,relatime ", " rw,relatime ", 1),
		strings.Replace(line, " - cifs ", " - fuse.davfs ", 1),
		strings.Replace(line, "addr=192.0.2.50,", "", 1),
		strings.Replace(line, "192.0.2.50", "0.0.0.0", 1),
		strings.Replace(line, target, target+"-other", 1),
		line + "\n" + line,
	} {
		if _, ok := readSMBMountPeer(raw, target); ok {
			t.Fatalf("accepted unsafe or ambiguous mount %q", raw)
		}
	}
}

func TestSMBRouteChanged(t *testing.T) {
	peer := smbMountPeer{"42", netip.MustParseAddr("192.0.2.50")}
	old := smbRouteSnapshot{peer, "wlan0|main"}
	for _, tc := range []struct {
		current smbRouteSnapshot
		want    bool
	}{
		{smbRouteSnapshot{peer, "wg0|51820"}, true},
		{smbRouteSnapshot{peer, "wlan0|main"}, false},
		{smbRouteSnapshot{peer, ""}, false},
		{smbRouteSnapshot{smbMountPeer{"43", peer.addr}, "wg0|51820"}, false},
		{smbRouteSnapshot{smbMountPeer{"42", netip.MustParseAddr("192.0.2.51")}, "wg0|51820"}, false},
		{smbRouteSnapshot{peer, "wlan0|main|vpn:new"}, true},
	} {
		if got := smbRouteChanged(old, tc.current); got != tc.want {
			t.Errorf("route comparison %+v: %v", tc, got)
		}
	}
}

// Run only in a freshly isolated network namespace. The dummy devices model
// wg-quick policy routing without touching the host or needing VPN credentials.
func TestSMBPolicyRoutingKernel(t *testing.T) {
	if os.Getenv("MUPI_SMB_NETNS_TEST") != "1" {
		t.Skip("requires isolated network namespace")
	}
	raw, err := exec.Command("ip", "-o", "link", "show").Output()
	if err != nil || len(strings.Split(strings.TrimSpace(string(raw)), "\n")) != 1 || !strings.Contains(string(raw), ": lo:") {
		t.Fatal("refusing test outside a fresh network namespace")
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("ip %v: %v %s", args, err, out)
		}
	}
	run("link", "set", "lo", "up")
	run("link", "add", "wlan0", "type", "dummy")
	run("addr", "add", "192.0.2.2/24", "dev", "wlan0")
	run("link", "set", "wlan0", "up")
	run("route", "add", "default", "dev", "wlan0")
	peer := netip.MustParseAddr("198.51.100.10")
	route, home := smbPeerRoute(context.Background(), peer)
	if route.Dev != "wlan0" || home == "" {
		t.Fatalf("home route: %s %s", route.Dev, home)
	}
	run("link", "add", "wg0", "type", "dummy")
	run("addr", "add", "203.0.113.2/24", "dev", "wg0")
	run("link", "set", "wg0", "up")
	run("route", "add", "default", "dev", "wg0", "table", "51820")
	run("rule", "add", "pref", "100", "not", "fwmark", "51820", "table", "51820")
	route, vpn := smbPeerRoute(context.Background(), peer)
	if route.Dev != "wg0" || !strings.HasSuffix(vpn, "|51820") || vpn == home {
		t.Fatalf("policy route: %s %s", route.Dev, vpn)
	}
	run("rule", "del", "pref", "100")
	_, back := smbPeerRoute(context.Background(), peer)
	if back != home {
		t.Fatalf("return route: %s != %s", back, home)
	}
}
