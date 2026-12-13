package server

import (
	"bufio"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
)

// NetworkStatus describes the interface used to reach the box locally. Unlike
// WiFiStatus it also works on boxes installed and operated using Ethernet.
type NetworkStatus struct {
	Connected bool   `json:"connected"`
	Type      string `json:"type,omitempty"`
	Interface string `json:"interface,omitempty"`
	IPv4      string `json:"ipv4,omitempty"`
}

type networkRoute struct {
	Interface string
	Metric    uint64
}

// The active default route wins when both LAN and WLAN have an address.
// /proc/net/route is available on the DietPi/Linux target and needs no agent.
func defaultIPv4Routes(reader io.Reader) []networkRoute {
	var routes []networkRoute
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 8 || fields[1] != "00000000" || fields[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(fields[3], 16, 32)
		if err != nil || flags&1 == 0 { // RTF_UP
			continue
		}
		metric, err := strconv.ParseUint(fields[6], 10, 64)
		if err != nil {
			continue
		}
		routes = append(routes, networkRoute{Interface: fields[0], Metric: metric})
	}
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].Metric < routes[j].Metric })
	return routes
}

func networkInterfaceType(name, wifiInterface string) string {
	if name == wifiInterface || strings.HasPrefix(name, "wl") {
		return "wifi"
	}
	if strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "en") {
		return "ethernet"
	}
	return "" // do not advertise bridges, VPNs or virtual interfaces as LAN
}

func chooseActiveNetwork(candidates []NetworkStatus, routes []networkRoute) NetworkStatus {
	// A default route can point to a VPN/tunnel; choose the underlying
	// physical LAN/WLAN interface rather than an unreachable tunnel address.
	for _, route := range routes {
		for _, candidate := range candidates {
			if candidate.Interface == route.Interface && candidate.IPv4 != "" {
				return candidate
			}
		}
	}
	// No default route (e.g. a box on a local-only network): still provide
	// the reachable interface IP, prioritizing a plugged-in Ethernet cable.
	for _, kind := range []string{"ethernet", "wifi"} {
		for _, candidate := range candidates {
			if candidate.Type == kind && candidate.IPv4 != "" {
				return candidate
			}
		}
	}
	return NetworkStatus{}
}

func readNetworkStatus(wifi WiFiStatus) NetworkStatus {
	interfaces, err := net.Interfaces()
	if err != nil {
		return NetworkStatus{}
	}
	var candidates []NetworkStatus
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		kind := networkInterfaceType(iface.Name, wifi.Interface)
		if kind == "" {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		address := firstIPv4Address(addresses)
		ip := net.ParseIP(address)
		if ip == nil || ip.IsLinkLocalUnicast() {
			continue
		}
		candidates = append(candidates, NetworkStatus{Connected: true, Type: kind, Interface: iface.Name, IPv4: address})
	}
	var routes []networkRoute
	if file, err := os.Open("/proc/net/route"); err == nil {
		routes = defaultIPv4Routes(file)
		_ = file.Close()
	}
	return chooseActiveNetwork(candidates, routes)
}
