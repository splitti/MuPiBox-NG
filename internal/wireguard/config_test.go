package wireguard

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

func sampleKey(b byte) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(b), 32)))
}
func sample() string {
	return "[Interface]\nPrivateKey = " + sampleKey('a') + "\nAddress = 10.77.0.2/32, fd00::2/128\nDNS = 192.168.178.1\n[Peer]\nPublicKey = " + sampleKey('b') + "\nPresharedKey = " + sampleKey('c') + "\nAllowedIPs = 192.168.178.0/24, fd00::/64\nEndpoint = example.net:51820\n"
}
func TestParseAndMetadata(t *testing.T) {
	c, err := Parse(strings.ReplaceAll(sample(), "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Metadata() != (Metadata{2, 1, 1, 25}) {
		t.Fatal("wrong metadata")
	}
	for _, value := range []any{c, c.Metadata(), fmt.Sprintf("%+v %#v", c, c)} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{sampleKey('a'), sampleKey('c')} {
			if strings.Contains(string(raw), key) {
				t.Fatal("secret leaked")
			}
		}
	}
}
func TestRejectUnsafe(t *testing.T) {
	for _, extra := range []string{"PostUp = touch /tmp/unsafe", "PreDown = false", "SaveConfig = true", "Table = 123", "[Peer]", "Endpoint = other.net:1", "PublicKey = " + sampleKey('d')} {
		_, err := Parse(sample() + extra + "\n")
		if err == nil || strings.Contains(err.Error(), sampleKey('d')) {
			t.Errorf("unsafe or leaking error: %q", extra)
		}
	}
	for _, raw := range []string{strings.Replace(sample(), "example.net:51820", "example.net;id:51820", 1), strings.Replace(sample(), sampleKey('a'), "bad-secret", 1), strings.Repeat("x", MaxConfigBytes+1), strings.Replace(sample(), "10.77.0.2/32", "0.0.0.0/0", 1)} {
		_, err := Parse(raw)
		if err == nil || strings.Contains(err.Error(), "bad-secret") {
			t.Fatal("invalid configuration accepted or leaked")
		}
	}
}
func TestNASRoutes(t *testing.T) {
	c, err := Parse(sample())
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("192.168.178.42")
	routes, err := c.NASRoutes([]netip.Addr{ip, ip, netip.MustParseAddr("fd00::3")})
	if err != nil || len(routes) != 2 || routes[0].String() != "192.168.178.42/32" || routes[1].String() != "fd00::3/128" {
		t.Fatalf("routes: %v %v", routes, err)
	}
	for _, bad := range []string{"192.168.179.42", "127.0.0.1", "0.0.0.0", "ff02::1"} {
		if _, err := c.NASRoutes([]netip.Addr{netip.MustParseAddr(bad)}); err == nil {
			t.Fatal("accepted invalid NAS target")
		}
	}
}

func TestFritzBoxDNSSearchDomain(t *testing.T) {
	raw := strings.Replace(sample(), "DNS = 192.168.178.1", "DNS = 192.168.178.1, fritz.box", 1)
	c, err := Parse(raw)
	if err != nil || c.Metadata().DNSCount != 1 {
		t.Fatal("valid FritzBox DNS search domain rejected")
	}
}
