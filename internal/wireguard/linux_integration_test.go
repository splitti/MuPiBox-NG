package wireguard

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Run only inside a dedicated disposable network namespace. A real kernel
// peer on a veth verifies encryption, host routing, counters and rollback.
func TestLinuxKernelPeer(t *testing.T) {
	if os.Getenv("MUPI_WG_NETNS_TEST") != "1" {
		t.Skip("requires isolated Linux network namespace")
	}
	ifaces, err := os.ReadDir("/sys/class/net")
	if err != nil {
		t.Fatal(err)
	}
	// /sys may reflect the host mount namespace; check kernel interface list.
	raw, err := exec.Command("ip", "-o", "link", "show").Output()
	if err != nil || len(strings.Split(strings.TrimSpace(string(raw)), "\n")) != 1 || !strings.Contains(string(raw), ": lo:") {
		t.Fatal("refusing test outside a fresh network namespace", len(ifaces))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	run := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s operation failed: %v: %s", name, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	peer := exec.CommandContext(ctx, "unshare", "-n", "sleep", "60")
	if err = peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peer.Process.Kill(); _ = peer.Wait() }()
	pid := fmt.Sprint(peer.Process.Pid)
	currentNS, _ := os.Readlink("/proc/self/ns/net")
	for i := 0; i < 100; i++ {
		ns, _ := os.Readlink("/proc/" + pid + "/ns/net")
		if ns != "" && ns != currentNS {
			break
		}
		if i == 99 {
			t.Fatal("peer namespace not ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	remote := func(args ...string) string { return run("nsenter", append([]string{"-t", pid, "-n"}, args...)...) }
	run("ip", "link", "set", "lo", "up")
	run("ip", "link", "add", "ethwgtest", "type", "veth", "peer", "name", "ethpeer")
	run("ip", "link", "set", "ethpeer", "netns", pid)
	run("ip", "addr", "add", "198.18.0.1/24", "dev", "ethwgtest")
	run("ip", "link", "set", "ethwgtest", "up")
	run("ip", "route", "add", "default", "via", "198.18.0.2")
	remote("ip", "link", "set", "lo", "up")
	remote("ip", "addr", "add", "198.18.0.2/24", "dev", "ethpeer")
	remote("ip", "link", "set", "ethpeer", "up")
	remote("ip", "addr", "add", "192.0.2.42/32", "dev", "lo")
	key := run("wg", "genkey")
	remoteKey := run("wg", "genkey")
	pub := func(key string) string {
		cmd := exec.CommandContext(ctx, "wg", "pubkey")
		cmd.Stdin = strings.NewReader(key + "\n")
		b, e := cmd.Output()
		if e != nil {
			t.Fatal("key generation failed")
		}
		return strings.TrimSpace(string(b))
	}
	remote("ip", "link", "add", "wgpeer", "type", "wireguard")
	f, err := os.CreateTemp(t.TempDir(), "peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("[Interface]\nPrivateKey = " + remoteKey + "\nListenPort = 51820\n[Peer]\nPublicKey = " + pub(key) + "\nAllowedIPs = 10.77.0.2/32\n"); err != nil {
		t.Fatal("write peer configuration failed")
	}
	f.Close()
	remote("wg", "setconf", "wgpeer", f.Name())
	remote("ip", "addr", "add", "10.77.0.1/24", "dev", "wgpeer")
	remote("ip", "link", "set", "wgpeer", "up")
	rawConfig := "[Interface]\nPrivateKey = " + key + "\nAddress = 10.77.0.2/24\n[Peer]\nPublicKey = " + pub(remoteKey) + "\nAllowedIPs = 192.0.2.0/24\nEndpoint = 198.18.0.2:51820\n"
	c, err := Parse(rawConfig)
	if err != nil {
		t.Fatal(err)
	}
	d := LinuxDriver{}
	if !d.Available() {
		t.Fatal("missing wg or ip")
	}
	n, err := d.Network(ctx)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := c.NASRoutes([]netip.Addr{netip.MustParseAddr("192.0.2.42")})
	if err != nil {
		t.Fatal(err)
	}
	// Listen on a standard NAS TCP port on the peer, reachable directly via
	// the underlying network, and verify that roaming firewall blocks direct
	// access until the tunnel exists.
	listener := exec.CommandContext(ctx, "nsenter", "-t", pid, "-n", "python3", "-c", `import socket
s=socket.socket()
s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
s.bind(('192.0.2.42',445))
s.listen()
while True:
 c,a=s.accept()
 c.close()
`)
	if err = listener.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Process.Kill(); _ = listener.Wait() }()
	dial := func() bool {
		conn, e := net.DialTimeout("tcp", "192.0.2.42:445", 700*time.Millisecond)
		if e != nil {
			return false
		}
		conn.Close()
		return true
	}
	for i := 0; i < 20 && !dial(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !dial() {
		t.Fatal("direct NAS test listener unreachable")
	}
	if err = d.SetNASGuard(ctx, routes); err != nil {
		t.Fatal(err)
	}
	defer d.SetNASGuard(context.Background(), nil)
	if dial() {
		t.Fatal("direct NAS traffic escaped firewall")
	}
	if err = d.Up(ctx, c, routes, n); err != nil {
		t.Fatal(err)
	}
	defer d.Down(context.Background())
	// The owned interface is excluded, while an external interface with
	// the same real kernel key is reported (the checker is read-only).
	names, conflict, err := d.ExternalInterfaces(ctx, c)
	if err != nil || conflict || len(names) != 0 {
		t.Fatal("managed interface reported as foreign", err)
	}
	run("ip", "link", "add", "wgexternal", "type", "wireguard")
	defer run("ip", "link", "del", "wgexternal")
	ext := exec.CommandContext(ctx, "wg", "set", "wgexternal", "private-key", "/dev/stdin")
	ext.Stdin = strings.NewReader(key + "\n")
	if err = ext.Run(); err != nil {
		t.Fatal("external key setup failed")
	}
	run("ip", "link", "set", "wgexternal", "up")
	names, conflict, err = d.ExternalInterfaces(ctx, c)
	if err != nil || !conflict || len(names) != 1 || names[0] != "wgexternal" {
		t.Fatal("real duplicate key not detected", err)
	}
	if !strings.Contains(run("ip", "route", "get", "192.0.2.42"), "dev mupiwg0") {
		t.Fatal("NAS traffic does not use tunnel")
	}
	if !strings.Contains(run("ip", "route", "get", "192.0.2.43"), "dev ethwgtest") {
		t.Fatal("unrelated traffic redirected")
	}
	// Real UDP/ICMP encrypted exchange, not a mock.
	run("ping", "-c", "3", "-W", "2", "192.0.2.42")
	if !dial() {
		t.Fatal("NAS traffic through tunnel was blocked")
	}
	if err = d.RefreshEndpoint(ctx, c); err != nil {
		t.Fatal(err)
	}
	stats, err := d.Stats(ctx)
	if err != nil || stats.Handshake == 0 || stats.Received == 0 || stats.Sent == 0 {
		t.Fatal("missing real handshake or traffic", err)
	}
	if err = d.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run("ip", "route", "get", "192.0.2.42"), "dev ethwgtest") {
		t.Fatal("route did not restore")
	}
	if dial() {
		t.Fatal("NAS traffic escaped after tunnel teardown")
	}
	if err = d.SetNASGuard(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if !dial() {
		t.Fatal("direct NAS access did not restore at home")
	}
	// Conflict must roll back only the interface we created.
	run("ip", "route", "add", "192.0.2.42/32", "via", "198.18.0.2")
	if err = d.Up(ctx, c, routes, n); err == nil {
		t.Fatal("existing host route overwritten")
	}
	if _, err = exec.Command("ip", "link", "show", "dev", iface).Output(); err == nil {
		t.Fatal("failed setup left a tunnel")
	}
	if !strings.Contains(run("ip", "route", "get", "192.0.2.42"), "dev ethwgtest") {
		t.Fatal("unrelated route deleted")
	}
	// An external interface with our reserved name must not be deleted.
	run("ip", "link", "add", "dev", iface, "type", "wireguard")
	if err = d.Down(ctx); err == nil {
		t.Fatal("external link treated as owned")
	}
	run("ip", "link", "del", "dev", iface)
}
