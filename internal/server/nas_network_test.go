package server

import (
	"context"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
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
	// The service's own view: one host mount, copied below two parents.
	copies := strings.Replace(line, "ro,relatime", "ro,relatime shared:76 master:62", 1)
	copies += "\n" + strings.Replace(copies, "42 17 ", "43 18 ", 1)
	if peer, ok := readSMBMountPeer(copies, target); !ok || peer.mountID != "43" || peer.addr != netip.MustParseAddr("192.0.2.50") {
		t.Fatalf("share inside the protected service: %v %v", peer, ok)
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
	old := smbRouteSnapshot{peer: peer, key: "wlan0|main"}
	for _, tc := range []struct {
		current smbRouteSnapshot
		want    bool
	}{
		{smbRouteSnapshot{peer: peer, key: "wg0|51820"}, true},
		{smbRouteSnapshot{peer: peer, key: "wlan0|main"}, false},
		{smbRouteSnapshot{peer: peer, key: ""}, false},
		{smbRouteSnapshot{peer: smbMountPeer{"43", peer.addr}, key: "wg0|51820"}, false},
		{smbRouteSnapshot{peer: smbMountPeer{"42", netip.MustParseAddr("192.0.2.51")}, key: "wg0|51820"}, false},
		{smbRouteSnapshot{peer: peer, key: "wlan0|main|vpn:new"}, true},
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

// Run only in a freshly isolated network namespace, see above. A phone
// hotspot answered the first packets after 1.4 to 1.9 seconds.
func TestSMBPeerReachableOnSlowLink(t *testing.T) {
	if os.Getenv("MUPI_SMB_NETNS_TEST") != "1" {
		t.Skip("requires isolated network namespace")
	}
	for _, args := range [][]string{
		{"ip", "link", "set", "lo", "up"},
		{"tc", "qdisc", "add", "dev", "lo", "root", "netem", "delay", "950ms"},
	} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	defer exec.Command("tc", "qdisc", "del", "dev", "lo", "root").Run()
	peer := netip.MustParseAddr("127.0.0.1")
	if smbPeerReachable(context.Background(), peer) {
		t.Fatal("nothing listens on the SMB port yet")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:445")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	start := time.Now()
	if !smbPeerReachable(context.Background(), peer) {
		t.Fatalf("a server with a round trip of 1.9 s counts as unreachable after %s", time.Since(start))
	}
	if took := time.Since(start); took < 1500*time.Millisecond {
		t.Fatalf("the link was not slow (%s)", took)
	}
}

func TestSMBRouteWaitIsLoggedOncePerReason(t *testing.T) {
	var out strings.Builder
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	peer := smbMountPeer{"42", netip.MustParseAddr("192.0.2.50")}
	previous := map[string]smbRouteSnapshot{"music": {peer: peer, key: "wlan0|main"}}
	for _, reason := range []string{"no answer", "no answer", "detaching failed", "detaching failed", "no answer"} {
		noteSMBRouteWait(previous, "music", reason)
	}
	if n := strings.Count(out.String(), "\n"); n != 3 {
		t.Errorf("%d lines, want one per change of the reason:\n%s", n, out.String())
	}
	// The remembered route must survive, otherwise the change is forgotten.
	old := previous["music"]
	if old.key != "wlan0|main" || old.peer != peer || !smbRouteChanged(old, smbRouteSnapshot{peer: peer, key: "wg0|51820"}) {
		t.Errorf("the old route was lost: %+v", old)
	}
}
