package connectivity

import (
	"net/netip"
	"strconv"
	"strings"
)

// CIFSMount is a read-only SMB share as /proc/self/mountinfo lists it.
type CIFSMount struct {
	ID   string
	Addr netip.Addr // server address, zero if the kernel does not name it
}

// ReadOnlyCIFSMount finds the read-only SMB share mounted at target.
//
// Services with ProtectSystem=strict see one host mount several times: below /
// and below every writable bind mount that contains it. Those copies share the
// file system, the source and the propagation master, and none of them lies on
// top of another. The newest one is the visible one. Everything else at the
// same place is ambiguous and is refused.
func ReadOnlyCIFSMount(raw, target string) (CIFSMount, bool) {
	var mount CIFSMount
	var identity string
	newest := -1
	ids, parents := map[string]bool{}, map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		l, r := strings.Fields(left), strings.Fields(right)
		if len(l) < 6 || l[4] != target {
			continue
		}
		if len(r) < 3 || r[0] != "cifs" || !strings.Contains(","+l[5]+",", ",ro,") {
			return CIFSMount{}, false
		}
		number, err := strconv.Atoi(l[0])
		if err != nil {
			return CIFSMount{}, false
		}
		var addr netip.Addr
		for _, option := range strings.Split(r[2], ",") {
			if value, ok := strings.CutPrefix(option, "addr="); ok {
				addr, _ = netip.ParseAddr(value)
			}
		}
		master := ""
		for _, field := range l[6:] {
			if strings.HasPrefix(field, "master:") {
				master = field
			}
		}
		current := strings.Join([]string{l[2], l[3], r[1], addr.String(), master}, " ")
		if newest >= 0 && (master == "" || current != identity) {
			return CIFSMount{}, false
		}
		identity = current
		ids[l[0]], parents[l[1]] = true, true
		if number > newest {
			newest, mount = number, CIFSMount{ID: l[0], Addr: addr}
		}
	}
	for id := range ids {
		if parents[id] {
			return CIFSMount{}, false // stacked, not copied
		}
	}
	return mount, newest >= 0
}
