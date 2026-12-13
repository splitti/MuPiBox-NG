// Package wireguard validates imported single-peer client configurations.
// It deliberately does not execute commands or change the host network.
package wireguard

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

const MaxConfigBytes = 32 * 1024

type Mode string

const (
	NASOnly    Mode = "nas"
	FullTunnel Mode = "full"
)

// Secrets are not exported or serialized. Never log the input or rendered config.
type Config struct {
	privateKey, publicKey, presharedKey string
	addresses, allowed                  []netip.Prefix
	dns                                 []netip.Addr
	endpoint                            string
	keepalive                           uint16
	mtu                                 uint16
}

// String and GoString prevent accidental disclosure in fmt-based diagnostics.
func (c Config) String() string   { return "WireGuard configuration (redacted)" }
func (c Config) GoString() string { return c.String() }

// Parse accepts a single Interface and Peer; all unknown keys (including
// wg-quick hooks, Table, SaveConfig and PostUp) are rejected, not ignored.
func Parse(raw string) (Config, error) {
	var c Config
	if len(raw) == 0 || len(raw) > MaxConfigBytes {
		return c, errors.New("invalid configuration size")
	}
	if strings.ContainsAny(raw, "\x00\r") {
		raw = strings.ReplaceAll(raw, "\r\n", "\n")
		if strings.ContainsAny(raw, "\x00\r") {
			return c, errors.New("invalid configuration characters")
		}
	}
	section := ""
	seen := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for line := 1; scanner.Scan(); line++ {
		v := strings.TrimSpace(strings.SplitN(scanner.Text(), "#", 2)[0])
		if v == "" {
			continue
		}
		fail := func() (Config, error) {
			return Config{}, fmt.Errorf("invalid or unsupported WireGuard configuration at line %d", line)
		}
		if v == "[Interface]" || v == "[Peer]" {
			if seen[v] || (v == "[Peer]" && section != "[Interface]") || (v == "[Interface]" && section != "") {
				return fail()
			}
			seen[v] = true
			section = v
			continue
		}
		k, value, ok := strings.Cut(v, "=")
		k, value = strings.TrimSpace(k), strings.TrimSpace(value)
		if !ok || value == "" || seen[section+k] {
			return fail()
		}
		seen[section+k] = true
		var err error
		switch section + k {
		case "[Interface]PrivateKey":
			if !validKey(value) {
				return fail()
			}
			c.privateKey = value
		case "[Interface]Address":
			c.addresses, err = prefixes(value)
		case "[Interface]DNS":
			for _, item := range strings.Split(value, ",") {
				value := strings.TrimSpace(item)
				ip, e := netip.ParseAddr(value)
				if e != nil {
					if strings.Contains(value, ".") && validEndpoint(value+":53") {
						continue
					}
					return fail()
				}
				if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
					return fail()
				}
				c.dns = append(c.dns, ip)
			}
		case "[Interface]MTU":
			n, e := strconv.ParseUint(value, 10, 16)
			if e != nil || n < 1280 || n > 9000 {
				return fail()
			}
			c.mtu = uint16(n)
		case "[Peer]PublicKey":
			if !validKey(value) {
				return fail()
			}
			c.publicKey = value
		case "[Peer]PresharedKey":
			if !validKey(value) {
				return fail()
			}
			c.presharedKey = value
		case "[Peer]AllowedIPs":
			c.allowed, err = prefixes(value)
		case "[Peer]Endpoint":
			if !validEndpoint(value) {
				return fail()
			}
			c.endpoint = value
		case "[Peer]PersistentKeepalive":
			n, e := strconv.ParseUint(value, 10, 16)
			if e != nil {
				return fail()
			}
			c.keepalive = uint16(n)
		default:
			return fail()
		}
		if err != nil {
			return fail()
		}
	}
	if scanner.Err() != nil {
		return Config{}, errors.New("unable to read WireGuard configuration")
	}
	if c.privateKey == "" || c.publicKey == "" || c.endpoint == "" || len(c.addresses) == 0 || len(c.allowed) == 0 {
		return Config{}, errors.New("required WireGuard configuration fields missing")
	}
	if c.privateKey == c.publicKey {
		return Config{}, errors.New("interface and peer keys must differ")
	}
	for _, p := range c.addresses {
		if p.Bits() == 0 || p.Addr().IsUnspecified() || p.Addr().IsMulticast() || p.Addr().IsLoopback() {
			return Config{}, errors.New("invalid tunnel address")
		}
	}
	if c.keepalive == 0 {
		c.keepalive = 25
	}
	return c, nil
}

func validKey(s string) bool {
	decoded, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(decoded) != 32 || base64.StdEncoding.EncodeToString(decoded) != s {
		return false
	}
	for _, b := range decoded {
		if b != 0 {
			return true
		}
	}
	return false
}

func prefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, token := range strings.Split(s, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(token))
		if err != nil || p.Addr().Is4In6() || len(out) >= 128 {
			return nil, errors.New("invalid prefix")
		}
		out = append(out, p)
	}
	return out, nil
}

func validEndpoint(s string) bool {
	host, port, err := net.SplitHostPort(s)
	if err != nil || host == "" {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return false
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		return ip.Zone() == "" && !ip.IsUnspecified() && !ip.IsMulticast() && !ip.IsLoopback()
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

// NASRoutes returns explicit host routes only. Hostnames must be resolved by
// the caller in a trusted context before entering this function. Do not route
// addresses outside the peer's imported AllowedIPs without explicit consent.
func (c Config) NASRoutes(targets []netip.Addr) ([]netip.Prefix, error) {
	if len(targets) == 0 || len(targets) > 128 {
		return nil, errors.New("invalid number of NAS targets")
	}
	var routes []netip.Prefix
	seen := map[netip.Addr]bool{}
	for _, ip := range targets {
		if !ip.IsValid() || ip.Zone() != "" || ip.Is4In6() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			return nil, errors.New("invalid NAS target")
		}
		covered := false
		for _, p := range c.allowed {
			if p.Contains(ip) {
				covered = true
				break
			}
		}
		if !covered {
			return nil, errors.New("NAS target outside imported AllowedIPs")
		}
		if !seen[ip] {
			routes = append(routes, netip.PrefixFrom(ip, ip.BitLen()))
			seen[ip] = true
		}
	}
	return routes, nil
}

// Metadata is safe to expose in the authenticated admin UI. In particular it
// contains neither the imported text nor the private/pre-shared key.
type Metadata struct {
	AddressCount int    `json:"address_count"`
	PeerCount    int    `json:"peer_count"`
	DNSCount     int    `json:"dns_count"`
	Keepalive    uint16 `json:"keepalive_seconds"`
}

func (c Config) Metadata() Metadata {
	peers := 0
	if c.publicKey != "" {
		peers = 1
	}
	return Metadata{len(c.addresses), peers, len(c.dns), c.keepalive}
}
