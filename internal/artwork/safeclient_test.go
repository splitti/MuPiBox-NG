package artwork

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDisallowLocalAndPrivate(t *testing.T) {
	blocked := []string{
		"127.0.0.1",       // IPv4 loopback
		"127.53.0.1",      // IPv4 loopback (whole 127.0.0.0/8, not just .1)
		"10.0.0.5",        // RFC1918
		"172.16.0.5",      // RFC1918
		"192.168.1.1",     // RFC1918
		"169.254.169.254", // link-local (cloud metadata endpoints live here)
		"0.0.0.0",         // unspecified
		"224.0.0.1",       // multicast
		"::1",             // IPv6 loopback
		"fe80::1",         // IPv6 link-local unicast
		"ff02::1",         // IPv6 link-local multicast
		"::",              // IPv6 unspecified
		"100.64.0.1", "198.18.0.1", "240.0.0.1", "192.0.2.1", "64:ff9b::7f00:1", "2002:7f00:1::", "2001:db8::1",
		"::ffff:127.0.0.1",   // IPv4-mapped IPv6 loopback
		"::ffff:10.1.2.3",    // IPv4-mapped IPv6 private
		"::ffff:169.254.1.1", // IPv4-mapped IPv6 link-local
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("test bug: %q does not parse as an IP", raw)
		}
		if err := DisallowLocalAndPrivate(ip); err == nil {
			t.Errorf("expected %q to be rejected", raw)
		}
	}

	allowed := []string{
		"8.8.8.8",
		"1.1.1.1",
		"93.184.216.34",
		"2606:4700:4700::1111", // public IPv6 (Cloudflare)
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("test bug: %q does not parse as an IP", raw)
		}
		if err := DisallowLocalAndPrivate(ip); err != nil {
			t.Errorf("expected %q to be allowed, got %v", raw, err)
		}
	}
}

func TestSafeClientRejectsDialToDisallowedIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	client := NewSafeClient(DisallowLocalAndPrivate, 2*time.Second)
	resp, err := client.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected a request to a loopback-bound test server to be rejected")
	}
}

func TestSafeClientAllowsDialWhenPolicyPermitsIt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	allowAll := func(net.IP) error { return nil }
	client := NewSafeClient(allowAll, 2*time.Second)
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected the request to succeed under an allow-all policy, got %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
}

// TestSafeClientRejectsHostnameThatResolvesToPrivateAddress is the actual
// DNS-rebinding-relevant case: the URL's host string is not itself an IP
// literal (so a string-only check would let it through), but it resolves
// to a loopback address -- this must still be rejected because the
// rejection happens against the resolved address that is about to be
// dialed, not against the original hostname string.
func TestSafeClientRejectsHostnameThatResolvesToPrivateAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	// srv.URL is http://127.0.0.1:<port>; "localhost" is expected to
	// resolve to 127.0.0.1 (or ::1) on any sane test host.
	u := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	client := NewSafeClient(DisallowLocalAndPrivate, 2*time.Second)
	resp, err := client.Get(u)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected a hostname resolving to a loopback address to be rejected")
	}
}

// TestSafeClientRejectsNumericIPEncodingBypass covers a real bypass this
// code is specifically exposed to: this binary is built with
// CGO_ENABLED=1 (required for mattn/go-sqlite3), and on Linux the cgo
// resolver's getaddrinfo silently resolves decimal/octal/hex-encoded
// "hostnames" like "2130706433" or "0x7f000001" straight to 127.0.0.1 via
// classic inet_aton-style numeric-host parsing -- net.ParseIP does not
// recognize any of these forms, so without forcing Go's own resolver
// (PreferGo: true in NewSafeClient) they would sail past the IP check
// entirely. None of these must ever resolve to a usable address here.
func TestSafeClientRejectsNumericIPEncodingBypass(t *testing.T) {
	allowAll := func(net.IP) error { return nil } // isolate resolver behavior from the IP policy
	client := NewSafeClient(allowAll, 2*time.Second)
	for _, host := range []string{"2130706433", "017700000001", "0x7f000001", "127.1"} {
		resp, err := client.Get("http://" + host + "/")
		if err == nil {
			resp.Body.Close()
			t.Errorf("expected numeric-encoded host %q to fail to resolve, got a response", host)
		}
	}
}

func TestSafeClientCheckRedirectRejectsNonHTTPS(t *testing.T) {
	client := NewSafeClient(DisallowLocalAndPrivate, time.Second)
	req, err := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(req, nil); err == nil {
		t.Fatal("expected a redirect to a non-https url to be rejected")
	}
}

func TestSafeClientCheckRedirectAllowsHTTPSWithinLimit(t *testing.T) {
	client := NewSafeClient(DisallowLocalAndPrivate, time.Second)
	req, err := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(req, nil); err != nil {
		t.Fatalf("expected a plain https redirect to be allowed, got %v", err)
	}
}

func TestSafeClientCheckRedirectStopsRedirectLoops(t *testing.T) {
	client := NewSafeClient(DisallowLocalAndPrivate, time.Second)
	req, err := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	via := make([]*http.Request, maxRedirects)
	for i := range via {
		via[i] = req
	}
	if err := client.CheckRedirect(req, via); err == nil {
		t.Fatal("expected the redirect count limit to produce a clean error")
	}
}

// Only a connection to a public address proves that the internet works.
func TestLastPublicConnectionIgnoresTheHomeNetwork(t *testing.T) {
	publicConnection.Store(0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	resp, err := NewSafeClient(func(net.IP) error { return nil }, 2*time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, ip := range []string{"192.168.1.20", "10.0.0.1", "fd00::1", "169.254.1.1", "64:ff9b::1.2.3.4"} {
		notePublicConnection(net.ParseIP(ip))
	}
	if got := LastPublicConnection(); !got.IsZero() {
		t.Fatalf("a local connection counts as internet: %s", got)
	}
	before := time.Now()
	notePublicConnection(net.ParseIP("9.9.9.9"))
	if got := LastPublicConnection(); got.Before(before) || got.After(time.Now()) {
		t.Fatalf("last public connection %s, want now", got)
	}
}
