package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mupibox/internal/connectivity"
)

func currentIPv4(name string) string {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, _ := iface.Addrs()
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil && ipnet.IP.IsGlobalUnicast() {
			return ipnet.IP.String()
		}
	}
	return ""
}

func gatewayFromDHCPLease(name, currentIP string) string {
	raw, err := os.ReadFile(filepath.Join("/var/lib/dhcp", "dhclient."+name+".leases"))
	if err != nil {
		return ""
	}
	return gatewayFromDHCPLeaseText(string(raw), currentIP)
}

func gatewayFromDHCPLeaseText(raw, currentIP string) string {
	match := false
	gateway := ""
	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "fixed-address ") {
			ip := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(line, "fixed-address ")), ";")
			match = currentIP != "" && ip == currentIP
			continue
		}
		if match && strings.HasPrefix(line, "option routers ") {
			value := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(line, "option routers ")), ";")
			if ip := net.ParseIP(value); ip != nil && ip.To4() != nil {
				gateway = ip.String()
			}
		}
	}
	return gateway
}

// wpaClientSocketDir is the agent's RuntimeDirectory (see
// deploy/mupibox-system-agent.service).
var wpaClientSocketDir = "/run/mupibox-system-agent"

func activeWiFiProfileGateway(ctx context.Context, name string) string {
	// The agent runs with PrivateTmp, and wpa_cli puts its reply socket in
	// /tmp by default, where wpa_supplicant (outside the sandbox) cannot
	// reach it: every reply was lost, static Wi-Fi profiles had "no gateway
	// known" and a working preferred adapter was treated as broken. The
	// agent's runtime directory is visible to both.
	out, err := exec.CommandContext(ctx, "wpa_cli", "-s", wpaClientSocketDir, "-i", name, "status").Output()
	if err != nil {
		return ""
	}
	ssid := ""
	id := ""
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "ssid=") {
			ssid, _ = connectivity.DecodeWPASSID(strings.TrimPrefix(strings.TrimSuffix(line, "\r"), "ssid="))
		}
		if strings.HasPrefix(line, "id_str=") {
			id = strings.TrimSpace(strings.TrimPrefix(line, "id_str="))
		}
	}
	if id == "" && ssid != "" {
		id = connectivity.WiFiProfileID(ssid)
	}
	if id == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(connectivity.DefaultInterfacesDir, wifiProfilesFile))
	if err != nil {
		return ""
	}
	inProfile := false
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "iface ") {
			fields := strings.Fields(line)
			inProfile = len(fields) >= 4 && fields[1] == id && fields[2] == "inet" && fields[3] == "static"
			continue
		}
		if inProfile && strings.HasPrefix(line, "gateway ") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "gateway "))
			if ip := net.ParseIP(value); ip != nil && ip.To4() != nil {
				return ip.String()
			}
		}
	}
	return ""
}

func gatewayForInterface(ctx context.Context, name string) string {
	routes, _ := exec.CommandContext(ctx, "ip", "-4", "route", "show", "default", "dev", name).Output()
	if gateway := defaultGatewayFromRoutes(string(routes), name); gateway != "" {
		return gateway
	}
	if gateway := gatewayFromDHCPLease(name, currentIPv4(name)); gateway != "" {
		return gateway
	}
	if wifiInterfaceIn("/sys/class/net", name) == nil {
		return activeWiFiProfileGateway(ctx, name)
	}
	return ""
}

func ensureDefaultRoute(ctx context.Context, name string) error {
	routes, _ := exec.CommandContext(ctx, "ip", "-4", "route", "show", "default", "dev", name).Output()
	if defaultGatewayFromRoutes(string(routes), name) != "" {
		return nil
	}
	gateway := gatewayForInterface(ctx, name)
	if gateway == "" {
		return fmt.Errorf("no gateway known for %s", name)
	}
	if out, err := exec.CommandContext(ctx, "ip", "-4", "route", "replace", "default", "via", gateway, "dev", name).CombinedOutput(); err != nil {
		return fmt.Errorf("set default route via %s on %s: %s", gateway, name, strings.TrimSpace(string(out)))
	}
	return nil
}
