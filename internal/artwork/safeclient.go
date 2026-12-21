package artwork

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"
)

// maxRedirects bounds how many redirect hops NewSafeClient will follow
// before giving up -- both to keep a malicious/broken server from forcing
// unbounded work and to turn a redirect loop into a clean, prompt error
// instead of a hang.
const maxRedirects = 5

// publicConnection is when a safe client last connected to a public address,
// measured from processStart so that setting the clock does not move it.
var (
	processStart     = time.Now()
	publicConnection atomic.Int64
)

func notePublicConnection(ip net.IP) {
	if DisallowLocalAndPrivate(ip) == nil {
		publicConnection.Store(int64(time.Since(processStart)))
	}
}

// LastPublicConnection returns when any safe client last opened a connection
// to a public address, or the zero time. It records no host and no address.
func LastPublicConnection() time.Time {
	after := publicConnection.Load()
	if after == 0 {
		return time.Time{}
	}
	return processStart.Add(time.Duration(after))
}

// IPPolicy decides whether it is acceptable to open a TCP connection to ip.
// A non-nil return rejects that address.
type IPPolicy func(ip net.IP) error

// NewSafeClient returns an http.Client that resolves DNS itself and dials
// straight to the resolved IP after checking it against allow -- for
// every connection the client makes, including ones made to follow a
// redirect.
//
// This is deliberately not "validate the URL string once up front, then
// let the normal resolver run again at dial time": a malicious or
// compromised DNS server can answer a public IP to a validating lookup
// and a private/loopback one to a later lookup made microseconds later
// (classic DNS rebinding), so the only address that is safe to trust is
// the one actually dialed. Resolving and checking inline in DialContext
// closes that gap without needing to reimplement HTTP.
func NewSafeClient(allow IPPolicy, timeout time.Duration) *http.Client {
	// PreferGo forces Go's own resolver instead of the platform (cgo)
	// resolver. This matters here specifically: this binary is built
	// with CGO_ENABLED=1 (required for mattn/go-sqlite3), and on Linux
	// with cgo enabled glibc's getaddrinfo -- via the classic
	// inet_aton-style numeric-host parsing it performs before ever
	// consulting DNS -- happily resolves oddities like the decimal
	// "2130706433", octal "017700000001" or hex "0x7f000001" straight to
	// 127.0.0.1, and "127.1" to the same. net.ParseIP above does not
	// recognize any of those forms as an IP literal, so without PreferGo
	// they would fall through to LookupIPAddr and come back as a
	// "resolved", allowed-looking loopback address -- a classic
	// numeric-IP-encoding SSRF bypass. Go's own resolver has no such
	// special-casing: it treats them as literal hostnames and correctly
	// fails to resolve them.
	resolver := &net.Resolver{PreferGo: true}
	dialer := &net.Dialer{Timeout: timeout}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}

		var candidates []net.IP
		if ip := net.ParseIP(host); ip != nil {
			candidates = []net.IP{ip}
		} else {
			addrs, err := resolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
			for _, a := range addrs {
				candidates = append(candidates, a.IP)
			}
		}
		if len(candidates) == 0 {
			return nil, fmt.Errorf("no addresses resolved for %s", host)
		}

		var lastErr error
		for _, ip := range candidates {
			if err := allow(ip); err != nil {
				lastErr = fmt.Errorf("address %s for %s rejected: %w", ip, host, err)
				continue
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				notePublicConnection(ip)
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}

	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:     dial,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			if req.URL.Scheme != "https" {
				return errors.New("redirect target must use https")
			}
			// The actual host/IP check for req.URL happens in dial above,
			// which every redirected request also goes through -- this
			// CheckRedirect only enforces the scheme and the hop count.
			return nil
		},
	}
}

// DisallowLocalAndPrivate is the IPPolicy shared by every current caller
// that fetches attacker-influenced URLs against the public internet only
// (today: admin-supplied Spotify cover art). It is not automatically the
// right policy for a future consumer with a legitimate reason to reach
// private addresses (e.g. a LAN-hosted internet-radio stream) -- such a
// caller should build its own IPPolicy rather than relax this one.
var nonPublicNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

func DisallowLocalAndPrivate(ip net.IP) error {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return errors.New("invalid address")
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() {
		return errors.New("non-public address")
	}
	for _, p := range nonPublicNetworks {
		if p.Contains(addr) {
			return errors.New("reserved or translated address")
		}
	}
	return nil
}
