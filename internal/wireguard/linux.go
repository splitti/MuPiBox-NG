package wireguard

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

const iface = "mupiwg0"
const owner = "mupibox-wireguard-v1"

type LinuxDriver struct{}

func (LinuxDriver) Available() bool {
	_, e := exec.LookPath("wg")
	_, ie := exec.LookPath("ip")
	_, ne := exec.LookPath("nft")
	return e == nil && ie == nil && ne == nil
}
func command(ctx context.Context, input, name string, args ...string) (string, error) {
	// Never return stderr, which can include configuration input.
	bounded, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(bounded, name, args...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New(name + " operation failed")
	}
	return strings.TrimSpace(string(out)), nil
}

type route struct {
	Dev     string `json:"dev"`
	Gateway string `json:"gateway"`
	Metric  int    `json:"metric"`
	PrefSrc string `json:"prefsrc"`
}

func physical(dev string) bool {
	return dev != "" && dev != iface && (strings.HasPrefix(dev, "eth") || strings.HasPrefix(dev, "en") || strings.HasPrefix(dev, "wl"))
}
func (LinuxDriver) Network(ctx context.Context) (Network, error) {
	var choices []route
	for _, family := range []string{"-4", "-6"} {
		out, e := command(ctx, "", "ip", "-j", family, "route", "show", "default")
		if e != nil {
			continue
		}
		var rs []route
		if json.Unmarshal([]byte(out), &rs) == nil {
			for _, r := range rs {
				if physical(r.Dev) {
					choices = append(choices, r)
				}
			}
		}
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].Metric < choices[j].Metric })
	for _, r := range choices {
		nic, e := net.InterfaceByName(r.Dev)
		if e != nil || nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagRunning == 0 {
			continue
		}
		ips, e := nic.Addrs()
		if e != nil {
			continue
		}
		var addrs []string
		for _, a := range ips {
			p, e := netip.ParsePrefix(a.String())
			if e == nil && p.Addr().IsGlobalUnicast() && !p.Addr().IsLinkLocalUnicast() {
				addrs = append(addrs, p.String())
			}
		}
		if len(addrs) == 0 {
			continue
		}
		sort.Strings(addrs)
		gateway, e := netip.ParseAddr(r.Gateway)
		if e != nil {
			continue
		}
		ssid := ""
		if strings.HasPrefix(r.Dev, "wl") {
			w, e := command(ctx, "", "wpa_cli", "-s", "/var/lib/mupibox-wireguard", "-i", r.Dev, "status")
			if e != nil {
				w = ""
			}
			completed := false
			for _, line := range strings.Split(w, "\n") {
				if line == "wpa_state=COMPLETED" {
					completed = true
				}
				if strings.HasPrefix(line, "ssid=") {
					ssid = strings.TrimPrefix(line, "ssid=")
				}
			}
			if !completed {
				ssid = ""
			}
		}
		mac := ""
		out, _ := command(ctx, "", "ip", "-j", "neigh", "show", "to", gateway.String(), "dev", r.Dev)
		if out == "" || out == "[]" {
			// Populate the link-layer neighbor cache without touching the NAS.
			// IPv6 link-local gateways need the interface scope.
			_, _ = command(ctx, "", "ping", "-I", r.Dev, "-c", "1", "-W", "1", gateway.String())
			out, _ = command(ctx, "", "ip", "-j", "neigh", "show", "to", gateway.String(), "dev", r.Dev)
		}
		var neigh []struct {
			MAC   string   `json:"lladdr"`
			State []string `json:"state"`
		}
		if json.Unmarshal([]byte(out), &neigh) == nil {
			for _, entry := range neigh {
				if m, e := net.ParseMAC(entry.MAC); e == nil && len(m) == 6 {
					mac = m.String()
					break
				}
			}
		}
		home := Home{SSID: ssid, Gateway: gateway.String(), MAC: mac}
		if strings.HasPrefix(r.Dev, "wl") && ssid == "" {
			home = Home{}
		}
		return Network{Fingerprint: strings.Join(append([]string{r.Dev, gateway.String(), ssid, mac}, addrs...), "|"), Home: home, Device: r.Dev, Gateway: gateway}, nil
	}
	return Network{}, errors.New("no physical network")
}
func (LinuxDriver) Down(ctx context.Context) error {
	if _, err := net.InterfaceByName(iface); err != nil {
		return nil
	}
	raw, err := command(ctx, "", "ip", "-j", "-d", "link", "show", "dev", iface)
	var links []struct {
		Alias string `json:"ifalias"`
		Info  struct {
			Kind string `json:"info_kind"`
		} `json:"linkinfo"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &links) != nil || len(links) != 1 || links[0].Alias != owner || links[0].Info.Kind != "wireguard" {
		return errors.New("reserved WireGuard interface is not owned by MuPiBox")
	}
	_, err = command(ctx, "", "ip", "link", "del", "dev", iface)
	return err
}
func (c Config) renderPeer(endpoint string, routes []netip.Prefix) string {
	var r []string
	for _, p := range routes {
		r = append(r, p.String())
	}
	out := "[Interface]\nPrivateKey = " + c.privateKey + "\n[Peer]\nPublicKey = " + c.publicKey + "\n"
	if c.presharedKey != "" {
		out += "PresharedKey = " + c.presharedKey + "\n"
	}
	return out + "AllowedIPs = " + strings.Join(r, ", ") + "\nEndpoint = " + endpoint + "\nPersistentKeepalive = " + strconv.Itoa(int(c.keepalive)) + "\n"
}

// Resolve an endpoint before bringing up the tunnel, or periodically while
// NAS-only routing is active. DNS remains physical; never select an address
// whose route currently goes through this or another VPN.
func physicalEndpoint(ctx context.Context, endpoint string, prefer netip.Addr) (netip.AddrPort, error) {
	host, port, e := net.SplitHostPort(endpoint)
	if e != nil {
		return netip.AddrPort{}, errors.New("invalid peer endpoint")
	}
	n, e := strconv.ParseUint(port, 10, 16)
	if e != nil || n == 0 {
		return netip.AddrPort{}, errors.New("invalid peer port")
	}
	resolve, cancel := context.WithTimeout(ctx, 4*time.Second)
	addresses, e := net.DefaultResolver.LookupNetIP(resolve, "ip", host)
	cancel()
	if e != nil {
		return netip.AddrPort{}, errors.New("peer endpoint DNS resolution failed")
	}
	var selected netip.Addr
	for _, a := range addresses {
		a = a.Unmap()
		out, e := command(ctx, "", "ip", "-j", "route", "get", a.String())
		var rs []route
		if e == nil && json.Unmarshal([]byte(out), &rs) == nil && len(rs) > 0 && physical(rs[0].Dev) {
			if a == prefer {
				return netip.AddrPortFrom(a, uint16(n)), nil
			}
			if !selected.IsValid() {
				selected = a
			}
		}
	}
	if !selected.IsValid() {
		return netip.AddrPort{}, errors.New("peer endpoint has no physical route")
	}
	return netip.AddrPortFrom(selected, uint16(n)), nil
}

// Inspect only public interface keys; never read wg dump or private keys.
func (LinuxDriver) ExternalInterfaces(ctx context.Context, c Config) ([]string, bool, error) {
	out, err := command(ctx, "", "wg", "show", "all", "public-key")
	if err != nil {
		return nil, false, err
	}
	// The reserved interface can also be created by an administrator.
	// Verify ownership using the same namespace-aware link query as Down.
	owned := false
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == iface {
			raw, e := command(ctx, "", "ip", "-j", "-d", "link", "show", "dev", iface)
			var links []struct {
				Alias string `json:"ifalias"`
				Info  struct {
					Kind string `json:"info_kind"`
				} `json:"linkinfo"`
			}
			if e != nil || json.Unmarshal([]byte(raw), &links) != nil || len(links) != 1 {
				return nil, false, errors.New("cannot verify WireGuard interface ownership")
			}
			owned = links[0].Alias == owner && links[0].Info.Kind == "wireguard"
			break
		}
	}
	return externalInterfaces(out, c, func(name string) bool { return name == iface && owned })
}

func externalInterfaces(out string, c Config, owned func(string) bool) ([]string, bool, error) {
	var ownKey string
	if c.privateKey != "" {
		raw, e := base64.StdEncoding.DecodeString(c.privateKey)
		if e != nil {
			return nil, false, errors.New("invalid local key")
		}
		key, e := ecdh.X25519().NewPrivateKey(raw)
		if e != nil {
			return nil, false, errors.New("invalid local key")
		}
		ownKey = base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	}
	var names []string
	duplicate := false
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 2 {
			return nil, false, errors.New("invalid interface key status")
		}
		if owned(f[0]) {
			continue
		}
		names = append(names, f[0])
		if ownKey != "" && f[1] == ownKey {
			duplicate = true
		}
	}
	sort.Strings(names)
	return names, duplicate, nil
}

func (LinuxDriver) RefreshEndpoint(ctx context.Context, c Config) error {
	output, e := command(ctx, "", "wg", "show", iface, "endpoints")
	if e != nil {
		return e
	}
	fields := strings.Fields(output)
	if len(fields) != 2 {
		return errors.New("invalid peer endpoint status")
	}
	previous, _ := netip.ParseAddrPort(fields[1])
	next, e := physicalEndpoint(ctx, c.endpoint, previous.Addr())
	if e != nil {
		return e
	}
	if next == previous {
		log.Printf("wireguard: endpoint %q re-resolved (unchanged)", c.endpoint)
		return nil
	}
	_, e = command(ctx, "", "wg", "set", iface, "peer", c.publicKey, "endpoint", next.String())
	if e == nil {
		log.Printf("wireguard: endpoint %q re-resolved (updated)", c.endpoint)
	}
	return e
}
func (LinuxDriver) Up(ctx context.Context, c Config, routes []netip.Prefix, n Network) (err error) {
	if _, e := net.InterfaceByName(iface); e == nil {
		return errors.New("reserved WireGuard interface already exists")
	}
	peer, e := physicalEndpoint(ctx, c.endpoint, netip.Addr{})
	if e != nil {
		log.Print("wireguard: initial endpoint resolution failed")
		return e
	}
	log.Printf("wireguard: endpoint %q resolved", c.endpoint)
	endpoint := peer.Addr()

	local := map[netip.Addr]bool{n.Gateway: true, endpoint: true}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		as, _ := i.Addrs()
		for _, a := range as {
			if p, e := netip.ParsePrefix(a.String()); e == nil {
				local[p.Addr().Unmap()] = true
			}
		}
	}
	// Protect every active default gateway, including a different address family.
	for _, fam := range []string{"-4", "-6"} {
		out, e := command(ctx, "", "ip", "-j", fam, "route", "show", "default")
		var rs []route
		if e == nil && json.Unmarshal([]byte(out), &rs) == nil {
			for _, r := range rs {
				if a, e := netip.ParseAddr(r.Gateway); e == nil {
					local[a] = true
				}
			}
		}
	}
	resolv, _ := os.ReadFile("/etc/resolv.conf")
	for _, line := range strings.Split(string(resolv), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" {
			if a, e := netip.ParseAddr(f[1]); e == nil {
				local[a] = true
			}
		}
	}
	for _, r := range routes {
		if local[r.Addr()] {
			return errors.New("NAS target conflicts with local address, gateway, DNS or peer endpoint")
		}
		if r.Bits() != r.Addr().BitLen() {
			return errors.New("only host routes supported")
		}
	}
	for _, p := range c.addresses {
		if local[p.Addr()] {
			return errors.New("tunnel address conflicts with local networking")
		}
	}
	if _, err = command(ctx, "", "ip", "link", "add", "dev", iface, "type", "wireguard"); err != nil {
		return errors.New("kernel WireGuard unavailable or interface creation failed")
	}
	// The link was created by this call. Roll back even if tagging or configuration fails.
	defer func() {
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if _, e := command(cleanup, "", "ip", "link", "del", "dev", iface); e != nil {
				err = errors.New("WireGuard setup and rollback failed")
			}
		}
	}()
	if _, err = command(ctx, "", "ip", "link", "set", "dev", iface, "alias", owner); err != nil {
		return
	}
	if _, err = command(ctx, c.renderPeer(peer.String(), routes), "wg", "setconf", iface, "/dev/stdin"); err != nil {
		return
	}
	for _, p := range c.addresses {
		// Prevent a connected prefix from implicitly redirecting the entire home LAN.
		if _, err = command(ctx, "", "ip", "addr", "add", p.String(), "dev", iface, "noprefixroute"); err != nil {
			return
		}
	}
	mtu := c.mtu
	if mtu == 0 {
		mtu = 1280
	}
	if _, err = command(ctx, "", "ip", "link", "set", "dev", iface, "mtu", strconv.Itoa(int(mtu)), "up"); err != nil {
		return
	}
	for _, p := range routes {
		if _, err = command(ctx, "", "ip", "route", "add", p.String(), "dev", iface); err != nil {
			return errors.New("NAS host route conflicts or cannot be installed")
		}
	}
	return nil
}
func (LinuxDriver) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	hs, e := command(ctx, "", "wg", "show", iface, "latest-handshakes")
	if e != nil {
		return s, e
	}
	f := strings.Fields(hs)
	if len(f) != 2 {
		return s, errors.New("invalid WireGuard handshake status")
	}
	s.Handshake, e = strconv.ParseInt(f[1], 10, 64)
	if e != nil {
		return Stats{}, errors.New("invalid handshake")
	}
	tr, e := command(ctx, "", "wg", "show", iface, "transfer")
	if e != nil {
		return s, e
	}
	f = strings.Fields(tr)
	if len(f) != 3 {
		return s, errors.New("invalid WireGuard traffic status")
	}
	s.Received, e = strconv.ParseUint(f[1], 10, 64)
	if e != nil {
		return Stats{}, fmt.Errorf("invalid traffic counter")
	}
	s.Sent, e = strconv.ParseUint(f[2], 10, 64)
	if e != nil {
		return Stats{}, fmt.Errorf("invalid traffic counter")
	}
	return s, nil
}
