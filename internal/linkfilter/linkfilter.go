// Package linkfilter is the only way out for the isolated browser of the links
// app: an HTTP proxy on a private socket that opens nothing but encrypted
// connections to the hosts approved for the page that is open.
package linkfilter

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	maxConnections = 64
	maxBlocked     = 40
	headerTime     = 15 * time.Second
	dialTime       = 10 * time.Second
	idleTime       = 5 * time.Minute
)

// special lists networks that netip does not already call private, but that
// never belong to a public web server.
var special = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "::/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "5f00::/16", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Public reports whether an address can belong to a public web server.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if a.Zone() != "" || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range special {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// localNetworks returns the networks of this box. IPv6 devices at home have
// public addresses; providers hand out up to a /48, so all of it counts.
func localNetworks() ([]netip.Prefix, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, addr := range addrs {
		if n, ok := addr.(*net.IPNet); ok {
			if p, ok := homeNetwork(n); ok {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

func homeNetwork(n *net.IPNet) (netip.Prefix, bool) {
	a, ok := netip.AddrFromSlice(n.IP)
	if !ok {
		return netip.Prefix{}, false
	}
	a = a.Unmap()
	bits, size := n.Mask.Size()
	if size != a.BitLen() {
		return netip.Prefix{}, false
	}
	if a.Is6() {
		bits = min(bits, 48)
	}
	p, err := a.Prefix(bits)
	return p, err == nil
}

// Filter serves one open page.
type Filter struct {
	hosts   map[string]bool
	lookup  func(context.Context, string) ([]netip.Addr, error)
	home    func() ([]netip.Prefix, error)
	dial    func(context.Context, netip.AddrPort) (net.Conn, error)
	places  chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	open    map[io.Closer]bool
	closed  bool
	blocked map[string]int
}

// New allows exactly the given host names, in lower case and without a port.
func New(hosts []string) *Filter {
	f := &Filter{hosts: map[string]bool{}, open: map[io.Closer]bool{}, blocked: map[string]int{},
		places: make(chan struct{}, maxConnections), home: localNetworks,
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			// The final dot keeps the search domain of the home network out.
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
		},
		dial: func(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", to.String())
		}}
	for _, host := range hosts {
		f.hosts[host] = true
	}
	f.ctx, f.cancel = context.WithCancel(context.Background())
	return f
}

// Serve answers connections until Close or an error of the listener.
func (f *Filter) Serve(l net.Listener) error {
	if !f.keep(l) {
		return net.ErrClosed
	}
	defer f.drop(l)
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		select {
		case f.places <- struct{}{}:
			go func() {
				defer func() { <-f.places }()
				f.serve(c)
			}()
		default:
			_ = c.Close()
		}
	}
}

// Close cuts every connection at once; nothing opens afterwards.
func (f *Filter) Close() {
	f.cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for c := range f.open {
		_ = c.Close()
	}
	clear(f.open)
}

// Blocked returns the host names that were refused because parents have not
// approved them, with the number of attempts.
func (f *Filter) Blocked() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]int, len(f.blocked))
	for host, n := range f.blocked {
		out[host] = n
	}
	return out
}

func (f *Filter) keep(c io.Closer) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		_ = c.Close()
		return false
	}
	f.open[c] = true
	return true
}

func (f *Filter) drop(c io.Closer) {
	f.mu.Lock()
	delete(f.open, c)
	f.mu.Unlock()
	_ = c.Close()
}

func (f *Filter) refuse(host string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, known := f.blocked[host]; known || len(f.blocked) < maxBlocked {
		f.blocked[host]++
	}
}

// address resolves an approved name and returns the address to connect to.
func (f *Filter) address(ctx context.Context, name string) (netip.Addr, error) {
	host := strings.TrimSuffix(strings.ToLower(name), ".")
	if !f.hosts[host] {
		if ValidHost(host) {
			f.refuse(host)
		}
		return netip.Addr{}, errors.New("host not approved")
	}
	home, err := f.home()
	if err != nil {
		return netip.Addr{}, err
	}
	found, err := f.lookup(ctx, host)
	if err != nil {
		return netip.Addr{}, err
	}
	var best netip.Addr
	for _, a := range found {
		a = a.Unmap()
		// One address inside the home network makes the whole name suspicious.
		if !Public(a) {
			return netip.Addr{}, errors.New("address is not public")
		}
		for _, p := range home {
			if p.Contains(a) {
				return netip.Addr{}, errors.New("address belongs to the home network")
			}
		}
		if !best.IsValid() || a.Is4() && !best.Is4() {
			best = a
		}
	}
	if !best.IsValid() {
		return netip.Addr{}, errors.New("no address")
	}
	return best, nil
}

func (f *Filter) serve(c net.Conn) {
	if !f.keep(c) {
		return
	}
	defer f.drop(c)
	_ = c.SetDeadline(time.Now().Add(headerTime))
	r := bufio.NewReaderSize(io.LimitReader(c, 16<<10), 16<<10)
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	answer := func(status string) {
		_, _ = io.WriteString(c, "HTTP/1.1 "+status+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
	}
	host, port, err := net.SplitHostPort(req.Host)
	if req.Method != http.MethodConnect || err != nil || port != "443" {
		answer("403 Forbidden")
		return
	}
	ctx, cancel := context.WithTimeout(f.ctx, dialTime)
	defer cancel()
	a, err := f.address(ctx, host)
	if err != nil {
		answer("403 Forbidden")
		return
	}
	// The checked address is dialled, never the name a second time.
	target, err := f.dial(ctx, netip.AddrPortFrom(a, 443))
	if err != nil {
		answer("502 Bad Gateway")
		return
	}
	if !f.keep(target) {
		return
	}
	defer f.drop(target)
	early := make([]byte, r.Buffered())
	_, _ = io.ReadFull(r, early)
	if _, err := io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n"); err != nil {
		return
	}
	if _, err := target.Write(early); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		copyIdle(target, c)
		if t, ok := target.(interface{ CloseWrite() error }); ok {
			_ = t.CloseWrite()
		}
		close(done)
	}()
	copyIdle(c, target)
	_ = c.Close()
	<-done
}

// copyIdle copies until the end or until nothing has moved for a while.
func copyIdle(to, from net.Conn) {
	buf := make([]byte, 16<<10)
	for {
		_ = from.SetReadDeadline(time.Now().Add(idleTime))
		n, err := from.Read(buf)
		if n > 0 {
			_ = to.SetWriteDeadline(time.Now().Add(idleTime))
			if _, werr := to.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// ValidHost accepts a full DNS name in lower case: no address, no port, no
// name that only exists at home.
func ValidHost(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			if c := label[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return false
			}
		}
	}
	switch last := labels[len(labels)-1]; last {
	case "local", "localhost", "internal", "lan", "home", "arpa", "test", "invalid", "example", "onion", "alt":
		return false
	default:
		// The last label of an address in any spelling starts with a digit.
		return last[0] < '0' || last[0] > '9'
	}
}
