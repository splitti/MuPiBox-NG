package wireguard

import (
	"errors"
	"net/netip"
)

// Routes returns the permitted cryptokey routing plan. A full tunnel must
// have both address families and home DNS; never silently bypass IPv6.
func (c Config) Routes(mode Mode, nas []netip.Addr) ([]netip.Prefix, error) {
	switch mode {
	case NASOnly:
		return c.NASRoutes(nas)
	case FullTunnel:
		v4 := netip.MustParsePrefix("0.0.0.0/0")
		v6 := netip.MustParsePrefix("::/0")
		var has4, has6 bool
		for _, p := range c.allowed {
			has4 = has4 || p == v4
			has6 = has6 || p == v6
		}
		if !has4 || !has6 || len(c.dns) == 0 {
			return nil, errors.New("full tunnel requires IPv4 and IPv6 default routes and home DNS")
		}
		return []netip.Prefix{v4, v6}, nil
	default:
		return nil, errors.New("invalid WireGuard mode")
	}
}

type Activation string

const (
	Disabled  Activation = "off"
	Always    Activation = "always"
	Automatic Activation = "auto"
)

// DesiredUp is a pure policy decision; the caller must derive trustedHome
// from the physical network, never from a reachable port on an unknown host
// or a probe routed over the tunnel itself.
func DesiredUp(activation Activation, ready, trustedHome bool) bool {
	if !ready {
		return false
	}
	switch activation {
	case Always:
		return true
	case Automatic:
		return !trustedHome
	default:
		return false
	}
}
