package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"mupibox/internal/wireguard"
)

var wireGuardController = wireguard.NewController("/var/lib/mupibox-wireguard", wireguard.LinuxDriver{})

func handleWireGuard(input request) (string, error) {
	var s wireguard.Status
	var err error
	switch input.Action {
	case "wireguard-status":
		s = wireGuardController.Status()
	case "wireguard-update":
		if input.WireGuardSettings == nil {
			return "", errors.New("missing WireGuard settings")
		}
		s, err = wireGuardController.Update(*input.WireGuardSettings)
	case "wireguard-forget":
		s, err = wireGuardController.Forget()
	case "wireguard-trust", "wireguard-untrust":
		index := -1
		if input.Action == "wireguard-untrust" {
			if input.WireGuardHomeIndex == nil || *input.WireGuardHomeIndex < 0 {
				return "", errors.New("invalid trusted network index")
			}
			index = *input.WireGuardHomeIndex
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		s, err = wireGuardController.Trust(ctx, index)
	default:
		return "", errors.New("invalid WireGuard action")
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(s)
	return string(b), err
}

// Never pass stored NAS credentials to a managed address while its VPN is
// waiting, failed or reconnecting. The targeted kernel firewall additionally
// protects already-open standard-port connections during route changes.
func wireGuardNASAccess(input request) error {
	s := wireGuardController.Status()
	if s.Activation == wireguard.Disabled {
		return nil
	}
	host := input.NASServer
	if strings.EqualFold(input.NASProtocol, "webdav") {
		if u, e := url.Parse(input.NASURL); e == nil {
			host = u.Hostname()
		}
	}
	ip, e := netip.ParseAddr(strings.Trim(host, "[]"))
	if e != nil {
		return nil
	}
	for _, target := range s.Targets {
		a, e := netip.ParseAddr(target)
		if e == nil && a.Unmap() == ip.Unmap() && s.State != "home" && s.State != "connected" {
			return errors.New("NAS VPN not connected")
		}
	}
	return nil
}
