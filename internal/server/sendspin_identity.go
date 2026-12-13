package server

import (
	"crypto/sha1"
	"fmt"
	"net"
	"os"
	"strings"

	"mupibox/internal/store"
)

// legacySendspinClientID mirrors scripts/run-sendspin.sh. A name is a
// display preference, not an identifier. UUIDv5 SHA-1 is used only for the
// existing non-security identifier format, never for authentication.
func legacySendspinClientID(settings store.BoxSettings) string {
	if mac := normalizeSendspinMAC(settings.WiFi.PrimaryMAC); mac != "" {
		return mac
	}
	raw, err := os.ReadFile("/etc/machine-id")
	seed := strings.TrimSpace(string(raw))
	if err != nil {
		seed, _ = os.Hostname()
		seed = strings.TrimSpace(seed)
		if seed == "" {
			seed = "mupibox"
		}
	}
	return legacySendspinUUID(seed)
}

func legacySendspinUUID(seed string) string {
	// RFC UUID namespace DNS, also used by Python uuid.NAMESPACE_DNS.
	ns := []byte{0x6b, 0xa7, 0xb8, 0x10, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.New()
	h.Write(ns)
	h.Write([]byte("mupibox-sendspin:" + seed))
	id := h.Sum(nil)[:16]
	id[6] = (id[6] & 0x0f) | 0x50
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func normalizeSendspinMAC(s string) string {
	// Use the same colon-separated 48-bit format as the existing launcher.
	s = strings.TrimSpace(s)
	if len(s) != 17 || strings.Count(s, ":") != 5 {
		return ""
	}
	mac, err := net.ParseMAC(s)
	if err != nil || len(mac) != 6 {
		return ""
	}
	return strings.ToLower(mac.String())
}

// selectLocalSendspinPlayer accepts a client identity from the local receiver
// (currently the deterministic legacy launcher ID). The modern MA API exposes
// an underlying protocol player ID on a universal-player wrapper. Prefer
// this exact association over MAC-only legacy matching, and never fall back
// to the human-readable name. An ambiguous association fails closed.
// A future encrypted receiver must supply its real locally obtained client ID;
// its pairing/authorization remains the receiver's responsibility.
func selectLocalSendspinPlayer(players []map[string]any, clientID string) int {
	if clientID == "" {
		return -1
	}
	mac := normalizeSendspinMAC(clientID)
	strong, weak := []int{}, []int{}
	for i, p := range players {
		id, _ := p["player_id"].(string)
		kind, _ := p["type"].(string)
		if id == "" || kind == "group" {
			continue
		}
		info, _ := p["device_info"].(map[string]any)
		reported, _ := info["mac_address"].(string)
		if reported == "" {
			identifiers, _ := info["identifiers"].(map[string]any)
			reported, _ = identifiers["mac_address"].(string)
		}
		reportedMAC := normalizeSendspinMAC(reported)
		if mac != "" && reported != "" && reportedMAC != mac {
			continue
		}
		// A raw receiver ID is valid for legacy API responses. A wrapper is
		// valid only when it explicitly exposes the Sendspin protocol child.
		exact := id == clientID || (mac != "" && normalizeSendspinMAC(id) == mac)
		if protocols, ok := p["output_protocols"].([]any); ok {
			for _, entry := range protocols {
				protocol, _ := entry.(map[string]any)
				child, _ := protocol["output_protocol_id"].(string)
				domain, _ := protocol["protocol_domain"].(string)
				if domain == "sendspin" && (child == clientID || (mac != "" && normalizeSendspinMAC(child) == mac)) {
					exact = true
				}
			}
		}
		if exact {
			strong = append(strong, i)
			continue
		}
		if mac != "" && reportedMAC == mac {
			// Older MA servers may omit protocol links. Restrict the MAC fallback
			// to the legacy receiver or wrapper, not arbitrary speaker providers.
			provider, _ := p["provider"].(string)
			if provider == "" || provider == "sendspin" || strings.HasPrefix(provider, "sendspin--") || provider == "universal_player" {
				weak = append(weak, i)
			}
		}
	}
	if len(strong) == 1 {
		return strong[0]
	}
	if len(strong) == 0 && len(weak) == 1 {
		return weak[0]
	}
	return -1
}
