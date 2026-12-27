package linkfilter

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPublicAddresses(t *testing.T) {
	for _, s := range []string{"93.184.216.34", "8.8.8.8", "2a00:1450:4001:82a::200e"} {
		if !Public(netip.MustParseAddr(s)) {
			t.Errorf("%s refused", s)
		}
	}
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.178.1", "169.254.169.254", "100.64.1.1", "0.0.0.0", "0.1.2.3",
		"224.0.0.1", "255.255.255.255", "240.0.0.1", "::", "::1", "::ffff:192.168.178.1", "::ffff:127.0.0.1", "::192.168.178.1", "fe80::1", "fd00::1", "ff02::1",
		"64:ff9b::c0a8:201", "2002:c0a8:201::1", "2001:db8::1"} {
		if Public(netip.MustParseAddr(s)) {
			t.Errorf("%s accepted", s)
		}
	}
}

func TestValidHost(t *testing.T) {
	for _, s := range []string{"klexikon.zum.de", "images.kika.de", "xn--mller-kva.de", "a_b.example.org"} {
		if !ValidHost(s) {
			t.Errorf("%s refused", s)
		}
	}
	for _, s := range []string{"", "localhost", "fritz.box.local", "router.lan", "nas.home.arpa", "192.168.178.1", "::1", "0x7f.1", "1.2.3.4.", "Klexikon.de",
		"*.kika.de", "a..de", "-a.de", "a-.de", "kika.de:443", "kika.de/x", "ki ka.de", "müller.de", strings.Repeat("a", 64) + ".de"} {
		if ValidHost(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestHomeNetworkCoversTheWholeIPv6Delegation(t *testing.T) {
	_, n6, _ := net.ParseCIDR("2a02:8109:1234:5678::/64")
	n6.IP = net.ParseIP("2a02:8109:1234:5678::83")
	p, ok := homeNetwork(n6)
	if !ok || !p.Contains(netip.MustParseAddr("2a02:8109:1234:ffff::1")) || p.Contains(netip.MustParseAddr("2a02:8109:1235::1")) {
		t.Fatalf("prefix %v %v", p, ok)
	}
	p, ok = homeNetwork(&net.IPNet{IP: net.ParseIP("203.0.113.7"), Mask: net.CIDRMask(24, 32)})
	if !ok || p.String() != "203.0.113.0/24" {
		t.Fatalf("prefix %v %v", p, ok)
	}
}

// start runs a filter whose names and targets are all made up.
func start(t *testing.T, names map[string][]string) (*Filter, func() net.Conn, *[]string) {
	t.Helper()
	web, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { web.Close() })
	go func() {
		for {
			c, err := web.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	dialled := &[]string{}
	f := New([]string{"site.example.org", "cdn.example.org"})
	f.home = func() ([]netip.Prefix, error) {
		return []netip.Prefix{netip.MustParsePrefix("2a02:8109:1234::/48")}, nil
	}
	f.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, s := range names[host] {
			out = append(out, netip.MustParseAddr(s))
		}
		if out == nil {
			return nil, errors.New("no such host")
		}
		return out, nil
	}
	f.dial = func(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
		*dialled = append(*dialled, to.String())
		return net.Dial("tcp", web.Addr().String())
	}
	socket := filepath.Join(t.TempDir(), "f")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go f.Serve(l)
	t.Cleanup(f.Close)
	return f, func() net.Conn {
		c, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		return c
	}, dialled
}

func ask(t *testing.T, c net.Conn, request string) (int, *bufio.Reader) {
	t.Helper()
	fmt.Fprint(c, request)
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, &http.Request{Method: "CONNECT"})
	if err != nil {
		t.Fatalf("%q: %v", request, err)
	}
	return res.StatusCode, r
}

func TestOnlyApprovedEncryptedHosts(t *testing.T) {
	f, dial, dialled := start(t, map[string][]string{
		"site.example.org": {"2a00:1450::1", "93.184.216.34"},
		"cdn.example.org":  {"93.184.216.35", "192.168.178.1"},
	})
	c := dial()
	code, r := ask(t, c, "CONNECT site.example.org:443 HTTP/1.1\r\nHost: site.example.org:443\r\n\r\nhello")
	buf := make([]byte, 5)
	if _, err := io.ReadFull(r, buf); code != 200 || err != nil || string(buf) != "hello" {
		t.Fatalf("tunnel: %d %v %q", code, err, buf)
	}
	if len(*dialled) != 1 || (*dialled)[0] != "93.184.216.34:443" {
		t.Fatalf("dialled %v", *dialled)
	}
	for _, req := range []string{
		"CONNECT cdn.example.org:443 HTTP/1.1\r\nHost: x\r\n\r\n", // one address points home
		"CONNECT site.example.org:80 HTTP/1.1\r\nHost: x\r\n\r\n",
		"CONNECT site.example.org:8090 HTTP/1.1\r\nHost: x\r\n\r\n",
		"CONNECT other.example.org:443 HTTP/1.1\r\nHost: x\r\n\r\n",
		"CONNECT evil.site.example.org:443 HTTP/1.1\r\nHost: x\r\n\r\n",
		"CONNECT 127.0.0.1:443 HTTP/1.1\r\nHost: x\r\n\r\n",
		"CONNECT [::1]:443 HTTP/1.1\r\nHost: x\r\n\r\n",
		"GET http://site.example.org/ HTTP/1.1\r\nHost: site.example.org\r\n\r\n",
		"GET http://127.0.0.1:8090/api/status HTTP/1.1\r\nHost: 127.0.0.1:8090\r\n\r\n",
	} {
		if code, _ := ask(t, dial(), req); code != 403 {
			t.Errorf("%q answered %d", req, code)
		}
	}
	if len(*dialled) != 1 {
		t.Fatalf("a refused request was dialled: %v", *dialled)
	}
	blocked := f.Blocked()
	if len(blocked) != 2 || blocked["other.example.org"] != 1 || blocked["evil.site.example.org"] != 1 {
		t.Fatalf("blocked %v", blocked)
	}
}

func TestHomeIPv6AddressIsRefused(t *testing.T) {
	_, dial, dialled := start(t, map[string][]string{"site.example.org": {"2a02:8109:1234:9::1"}})
	if code, _ := ask(t, dial(), "CONNECT site.example.org:443 HTTP/1.1\r\nHost: x\r\n\r\n"); code != 403 || len(*dialled) != 0 {
		t.Fatalf("answered %d, dialled %v", code, *dialled)
	}
}

func TestCloseCutsRunningConnections(t *testing.T) {
	f, dial, _ := start(t, map[string][]string{"site.example.org": {"93.184.216.34"}})
	c := dial()
	if code, _ := ask(t, c, "CONNECT site.example.org:443 HTTP/1.1\r\nHost: x\r\n\r\n"); code != 200 {
		t.Fatal(code)
	}
	f.Close()
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("connection still open: %v", err)
	}
	f.Close()
	if err := f.Serve(stub{}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("serves after the end: %v", err)
	}
}

type stub struct{ net.Listener }

func (stub) Close() error { return nil }

func TestBlockedListIsBounded(t *testing.T) {
	f := New(nil)
	for i := range 3 * maxBlocked {
		f.refuse(fmt.Sprintf("h%d.example.org", i))
	}
	if n := len(f.Blocked()); n != maxBlocked {
		t.Fatalf("%d hosts kept", n)
	}
}
