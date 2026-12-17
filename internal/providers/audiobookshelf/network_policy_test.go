package audiobookshelf

import (
	"net/netip"
	"testing"
)

func TestRejectsReservedAndTranslatedAddresses(t *testing.T) {
	for _, raw := range []string{"192.0.2.1", "198.51.100.1", "203.0.113.1", "64:ff9b::a00:1", "2002:a00:1::1", "2001:db8::1"} {
		if allowedAddress(netip.MustParseAddr(raw), false) {
			t.Errorf("accepted reserved address %s", raw)
		}
	}
	if !allowedAddress(netip.MustParseAddr("192.168.1.1"), true) || !allowedAddress(netip.MustParseAddr("8.8.8.8"), false) {
		t.Fatal("valid destinations rejected")
	}
}
