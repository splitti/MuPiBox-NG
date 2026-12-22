package server

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/wireguard"
)

// Only stable route identity fields matter: cache flags and expiry times
// must not cause a healthy mount to be detached.
type smbRoute struct {
	Dev     string          `json:"dev"`
	Gateway string          `json:"gateway"`
	Source  string          `json:"prefsrc"`
	Src     string          `json:"src"`
	Table   json.RawMessage `json:"table"`
	Type    string          `json:"type"`
}

func parseSMBRoute(raw []byte) (smbRoute, string) {
	var routes []smbRoute
	if json.Unmarshal(raw, &routes) != nil || len(routes) != 1 || routes[0].Dev == "" {
		return smbRoute{}, ""
	}
	r := routes[0]
	if r.Type != "" && r.Type != "unicast" {
		return smbRoute{}, ""
	}
	// iproute2 can emit numeric or named tables and omit the main table.
	table := strings.Trim(string(r.Table), "\"")
	if table == "" || table == "null" || table == "254" {
		table = "main"
	}
	source := r.Source
	if source == "" {
		source = r.Src
	}
	return r, strings.Join([]string{r.Dev, r.Gateway, source, table}, "|")
}

func smbRouteIdentity(raw []byte) string {
	_, key := parseSMBRoute(raw)
	return key
}

type smbMountPeer struct {
	mountID string
	addr    netip.Addr
}

// Read the actual CIFS peer from the kernel mount record, not from a fresh
// DNS lookup. Multi-address DNS, mDNS failures and DNS order changes must
// never detach a healthy share. Never stat a possibly blocked filesystem.
func readSMBMountPeer(raw, target string) (smbMountPeer, bool) {
	var peer smbMountPeer
	found := false
	for _, line := range strings.Split(raw, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		l, r := strings.Fields(left), strings.Fields(right)
		if len(l) < 6 || l[4] != target {
			continue
		}
		if found || len(r) < 3 || r[0] != "cifs" || !strings.Contains(","+l[5]+",", ",ro,") {
			return smbMountPeer{}, false
		}
		found = true
		peer.mountID = l[0]
		for _, opt := range strings.Split(r[2], ",") {
			if addr, ok := strings.CutPrefix(opt, "addr="); ok {
				peer.addr, _ = netip.ParseAddr(addr)
			}
		}
	}
	return peer, found && peer.addr.IsValid() && !peer.addr.IsUnspecified() && !peer.addr.IsMulticast()
}

type smbRouteSnapshot struct {
	peer  smbMountPeer
	key   string
	noted string // last logged reason why a changed route is still waiting
}

// noteSMBRouteWait tells once per reason why a share stays on its old route.
// Without it, a box that never remounts cannot be told apart from one that
// never noticed the change.
func noteSMBRouteWait(previous map[string]smbRouteSnapshot, id, reason string) {
	old := previous[id]
	if old.noted == reason {
		return
	}
	old.noted = reason
	previous[id] = old
	log.Printf("NAS: effective SMB route changed for mount %s, keeping the old connection: %s", id, reason)
}

func smbPeerRoute(parent context.Context, peer netip.Addr) (smbRoute, string) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	// mount.cifs is run by the root system agent. Query the effective
	// policy route for an unmarked SMB TCP connection, not the main table
	// or a lookup with the backend service user's UID.
	raw, err := exec.CommandContext(ctx, "ip", "-j", "route", "get", peer.String(), "uid", "0", "ipproto", "tcp", "dport", "445").Output()
	if err != nil {
		return smbRoute{}, ""
	}
	return parseSMBRoute(raw)
}

// Only unmounted shares use DNS to notice a newly available route. A
// mounted share is always tracked by its kernel peer, never by DNS.
func smbUnmountedRoute(parent context.Context, server string) string {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, server)
	if err != nil {
		return ""
	}
	var keys []string
	for _, addr := range addrs {
		peer, ok := netip.AddrFromSlice(addr.IP)
		if !ok {
			continue
		}
		peer = peer.Unmap()
		_, key := smbPeerRoute(ctx, peer)
		if key != "" {
			keys = append(keys, peer.String()+"|"+key)
		}
	}
	sort.Strings(keys)
	return strings.Join(keys, ";")
}

func smbRouteChanged(old, current smbRouteSnapshot) bool {
	return old.key != "" && current.key != "" && old.peer == current.peer && old.key != current.key
}

// The first packets through a phone hotspot or a new tunnel can take almost
// two seconds each way. The limit stays below the five seconds between two
// route checks.
const smbReachableTimeout = 4 * time.Second

func smbPeerReachable(parent context.Context, peer netip.Addr) bool {
	ctx, cancel := context.WithTimeout(parent, smbReachableTimeout)
	defer cancel()
	// No credentials or SMB requests: a short TCP connect only. If the
	// tunnel is not ready, retain the old mount and retry on the next poll.
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(peer.String(), "445"))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// The cache belongs exclusively to the NAS manager goroutine. A missing
// route or transient agent error is not proof of a route change. Keep the
// last known route and compare again when the destination becomes reachable.
func (a *API) observeSMBRoutes(ctx context.Context, previous map[string]smbRouteSnapshot, allowDetach bool) bool {
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return false
	}
	active := make(map[string]bool)
	for _, mount := range mounts {
		if mount.Enabled && !strings.EqualFold(mount.Protocol, "webdav") {
			active[mount.ID] = true
		}
	}
	for id := range previous {
		if !active[id] {
			delete(previous, id)
		}
	}
	if len(active) == 0 {
		return false
	}
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	changed := false
	var vpn wireguard.Status
	var vpnErr error
	vpnRead := false
	reachable := make(map[netip.Addr]bool) // several shares of one server wait only once
	for _, mount := range mounts {
		if !active[mount.ID] {
			continue
		}
		target, err := connectivity.NASMountPath(mount.ID)
		if err != nil {
			continue
		}
		peer, ok := readSMBMountPeer(string(raw), target)
		old := previous[mount.ID]
		if !ok {
			mounted, err := connectivity.NASMounted(mount.ID)
			if err != nil {
				continue
			}
			if mounted {
				// No safe peer: never detach an ambiguous or unsupported mount.
				continue
			}
			if !allowDetach {
				continue
			}
			key := smbUnmountedRoute(ctx, mount.Server)
			if key == "" {
				continue
			}
			if old.key != "" && (old.peer.mountID != "" || old.key != key) {
				changed = true
			}
			previous[mount.ID] = smbRouteSnapshot{key: key}
			continue
		}
		if !allowDetach && old.key != "" && old.peer == peer {
			continue
		}
		route, key := smbPeerRoute(ctx, peer.addr)
		if key == "" {
			continue
		}
		if route.Dev == "mupiwg0" {
			if !vpnRead && a.Connectivity != nil {
				check, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
				vpn, vpnErr = a.Connectivity.WireGuard(check, "wireguard-status", nil, nil)
				cancel()
				vpnRead = true
			}
			// A temporary agent failure or an unauthenticated tunnel is
			// not a new route. Do not detach until the tunnel is ready.
			if !vpnRead || vpnErr != nil || vpn.State != "connected" || vpn.Generation == "" {
				continue
			}
			key += "|vpn:" + vpn.Generation
		}
		current := smbRouteSnapshot{peer: peer, key: key}
		if smbRouteChanged(old, current) {
			if !allowDetach {
				continue
			}
			answers, checked := reachable[peer.addr]
			if !checked {
				answers = smbPeerReachable(ctx, peer.addr)
				reachable[peer.addr] = answers
			}
			if !answers {
				noteSMBRouteWait(previous, mount.ID, "the server does not answer on the new route yet")
				continue
			}
			detachCtx, cancel := context.WithTimeout(ctx, 9*time.Second)
			err := a.Connectivity.DetachSMBNAS(detachCtx, mount.ID)
			cancel()
			if err != nil {
				noteSMBRouteWait(previous, mount.ID, "detaching failed: "+err.Error())
				continue // retry on the next poll
			}
			log.Printf("NAS: effective SMB route changed for mount %s; detached for recovery", mount.ID)
			changed = true
			delete(previous, mount.ID) // a new mount gets its own baseline
			continue
		}
		previous[mount.ID] = current
	}
	return changed
}

func (a *API) recoverSMBRouteChanges(ctx context.Context, previous map[string]smbRouteSnapshot) bool {
	return a.observeSMBRoutes(ctx, previous, true)
}
