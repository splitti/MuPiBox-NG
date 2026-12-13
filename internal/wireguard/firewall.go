package wireguard

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
)

const guardTable = "mupibox_wireguard"

// SetNASGuard owns exactly one marked nftables table. A transaction replaces
// its contents atomically; no flush of foreign tables or host firewall rules.
// Protect standard SMB/WebDAV TCP ports on explicitly selected targets when
// roaming, including the period before a handshake or after a lost tunnel.
func (LinuxDriver) SetNASGuard(ctx context.Context, routes []netip.Prefix) error {
	raw, err := command(ctx, "", "nft", "-j", "list", "tables")
	if err != nil {
		if len(routes) == 0 {
			return nil
		} // optional tools absent on disabled boxes
		return errors.New("NAS protection firewall unavailable")
	}
	var list struct {
		NFT []struct {
			Table *struct {
				Family  string `json:"family"`
				Name    string `json:"name"`
				Comment string `json:"comment"`
			} `json:"table"`
		} `json:"nftables"`
	}
	if json.Unmarshal([]byte(raw), &list) != nil {
		return errors.New("invalid firewall status")
	}
	exists := false
	for _, item := range list.NFT {
		if item.Table == nil || item.Table.Family != "inet" || item.Table.Name != guardTable {
			continue
		}
		if item.Table.Comment != owner {
			if len(routes) == 0 {
				return nil
			}
			return errors.New("reserved firewall table is not owned by MuPiBox")
		}
		exists = true
	}
	var rules strings.Builder
	if exists {
		rules.WriteString("delete table inet " + guardTable + "\n")
	}
	if len(routes) > 0 {
		rules.WriteString("add table inet " + guardTable + " { comment \"" + owner + "\"; }\n")
		rules.WriteString("add chain inet " + guardTable + " output { type filter hook output priority -5; policy accept; }\n")
		for _, family := range []string{"ip", "ip6"} {
			var ips []string
			for _, p := range routes {
				if !p.IsValid() || p.Bits() != p.Addr().BitLen() {
					return errors.New("invalid NAS firewall target")
				}
				if (family == "ip") == p.Addr().Is4() {
					ips = append(ips, p.Addr().String())
				}
			}
			if len(ips) > 0 {
				rules.WriteString("add rule inet " + guardTable + " output " + family + " daddr { " + strings.Join(ips, ", ") + " } oifname != \"" + iface + "\" tcp dport { 80, 139, 443, 445 } reject\n")
			}
		}
	}
	if rules.Len() == 0 {
		return nil
	}
	if _, err = command(ctx, rules.String(), "nft", "-f", "-"); err != nil {
		return errors.New("NAS protection firewall update failed")
	}
	return nil
}
