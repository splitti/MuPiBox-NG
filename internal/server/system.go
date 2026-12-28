package server

import (
	"bufio"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type WiFiStatus struct {
	Connected      bool   `json:"connected"`
	Interface      string `json:"interface,omitempty"`
	IPv4           string `json:"ipv4,omitempty"`
	SignalDBM      int    `json:"signal_dbm,omitempty"`
	QualityPercent int    `json:"quality_percent,omitempty"`
}

type BatteryStatus struct {
	Available bool `json:"available"`
	Percent   int  `json:"percent,omitempty"`
	Charging  bool `json:"charging,omitempty"`
}

type SystemStatus struct {
	Online bool `json:"online"` // a network interface is up with an address
	// Internet: this box reached the internet on its last check.
	Internet bool `json:"internet"`
	// SpotifyReady: internet and a Spotify player that can play; with
	// Soloist that means it has logged in.
	SpotifyReady bool `json:"spotify_ready"`
	// TIDALReady requires a reachable, authenticated local bridge.
	TIDALReady bool `json:"tidal_ready"`
	// AudibleReady becomes true after the account and library have actually
	// synchronized, not merely because saved login files exist.
	AudibleReady bool          `json:"audible_ready"`
	WiFi         WiFiStatus    `json:"wifi"`
	Network      NetworkStatus `json:"network"`
	VPNConnected bool          `json:"vpn_connected,omitempty"`
	Battery      BatteryStatus `json:"battery"`
	Power        *PowerStatus  `json:"power,omitempty"`
	PoweringOff  bool          `json:"powering_off,omitempty"`
}

func (a *API) currentSystemStatus() SystemStatus {
	var status SystemStatus
	if a.System != nil {
		status = a.System()
	} else {
		status = readSystemStatus()
	}
	status.Internet = a.internetAvailable(status.Online)
	status.SpotifyReady = status.Internet && a.spotifyPlayerReady()
	status.AudibleReady = status.Internet && a.audibleReady.Load() && a.audibleProviderEnabled() && a.audibleAuthPresent()
	status.TIDALReady = status.Internet && a.tidalPlayerReady()
	status.VPNConnected = a.wireGuardConnected()
	status.PoweringOff = a.poweringOff.Load()
	if status.Power == nil {
		status.Power = a.power.status(time.Now())
	}
	return status
}

func readHostStatus() SystemStatus {
	status := SystemStatus{Online: networkAvailable(), Battery: readBatteryStatus("/sys/class/power_supply")}
	if file, err := os.Open("/proc/net/wireless"); err == nil {
		status.WiFi = parseWiFiStatus(file)
		_ = file.Close()
	}
	if status.WiFi.Connected && status.WiFi.Interface != "" {
		status.WiFi.IPv4 = interfaceIPv4Address(status.WiFi.Interface)
	}
	status.Network = readNetworkStatus(status.WiFi)
	return status
}

func networkAvailable() bool {
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err == nil && len(addresses) > 0 {
			return true
		}
	}
	return false
}

func firstIPv4Address(addresses []net.Addr) string {
	for _, address := range addresses {
		var ip net.IP
		switch value := address.(type) {
		case *net.IPNet:
			ip = value.IP
		case *net.IPAddr:
			ip = value.IP
		}
		if ip == nil || ip.IsLoopback() {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ""
}

func interfaceIPv4Address(name string) string {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addresses, err := iface.Addrs()
	if err != nil {
		return ""
	}
	return firstIPv4Address(addresses)
}

func parseWiFiStatus(reader io.Reader) WiFiStatus {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		colon := strings.IndexByte(line, ':')
		if colon < 1 {
			continue
		}
		name := strings.TrimSpace(line[:colon])
		fields := strings.Fields(line[colon+1:])
		if len(fields) < 3 {
			continue
		}
		link, linkErr := strconv.ParseFloat(strings.TrimSuffix(fields[1], "."), 64)
		level, levelErr := strconv.ParseFloat(strings.TrimSuffix(fields[2], "."), 64)
		if linkErr != nil || levelErr != nil {
			continue
		}
		quality := int(math.Round(link / 70 * 100))
		if quality < 0 {
			quality = 0
		} else if quality > 100 {
			quality = 100
		}
		return WiFiStatus{Connected: true, Interface: name, SignalDBM: int(math.Round(level)), QualityPercent: quality}
	}
	return WiFiStatus{}
}

func readBatteryStatus(root string) BatteryStatus {
	entries, err := os.ReadDir(root)
	if err != nil {
		return BatteryStatus{}
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		kind, err := os.ReadFile(filepath.Join(dir, "type"))
		if err != nil || strings.TrimSpace(string(kind)) != "Battery" {
			continue
		}
		rawCapacity, err := os.ReadFile(filepath.Join(dir, "capacity"))
		if err != nil {
			continue
		}
		percent, err := strconv.Atoi(strings.TrimSpace(string(rawCapacity)))
		if err != nil {
			continue
		}
		if percent < 0 {
			percent = 0
		} else if percent > 100 {
			percent = 100
		}
		charging := false
		if rawStatus, readErr := os.ReadFile(filepath.Join(dir, "status")); readErr == nil {
			charging = strings.EqualFold(strings.TrimSpace(string(rawStatus)), "Charging")
		}
		return BatteryStatus{Available: true, Percent: percent, Charging: charging}
	}
	return BatteryStatus{}
}
