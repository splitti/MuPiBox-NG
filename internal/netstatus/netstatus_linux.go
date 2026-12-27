// Package netstatus collects the read-only network overview of the Admin. It
// reads sysfs, procfs and the output of ip and iw, changes nothing and sends
// nothing anywhere.
package netstatus

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/connectivity"
)

// Sources names what is read; the zero value of a path means the host's.
type Sources struct {
	SysNet, Route4, Route6, Resolv, Interfaces, InterfacesDir string

	// Run executes a read-only command and returns its output.
	Run func(ctx context.Context, name string, args ...string) (string, error)
	// Ifstate is ifupdown's record of what each interface was brought up as.
	Ifstate string
	// SSID returns the network a Wi-Fi interface is associated with.
	SSID func(ctx context.Context, iface string) string
	// Profiles maps a saved SSID to "dhcp" or "static".
	Profiles map[string]string
}

type Address struct {
	Address string `json:"address"` // with prefix length
	Scope   string `json:"scope"`   // global or link
	Method  string `json:"method"`  // dhcp, static, auto or "" when unknown
}

type WiFi struct {
	SSID      string  `json:"ssid,omitempty"`
	SignalDBM *int    `json:"signal_dbm,omitempty"`
	FreqMHz   int     `json:"freq_mhz,omitempty"`
	Channel   int     `json:"channel,omitempty"`
	Band      string  `json:"band,omitempty"`
	TxMbit    float64 `json:"tx_mbit,omitempty"`
	RxMbit    float64 `json:"rx_mbit,omitempty"`
	// roam is wpa_supplicant's id_str, the section wpa-roam brings up.
	roam string
}

type Adapter struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // wifi, ethernet, vpn, virtual
	Physical bool   `json:"physical"`
	Bus      string `json:"bus,omitempty"`
	// State is disabled, disconnected, no_address or connected.
	State     string    `json:"state"`
	Active    bool      `json:"active"` // carries the default route
	MAC       string    `json:"mac,omitempty"`
	IPv4      []Address `json:"ipv4"`
	IPv6      []Address `json:"ipv6"`
	Gateway   string    `json:"gateway,omitempty"`
	Gateway6  string    `json:"gateway6,omitempty"`
	SpeedMbit int       `json:"speed_mbit,omitempty"`
	MTU       int       `json:"mtu,omitempty"`
	WiFi      *WiFi     `json:"wifi,omitempty"`
}

type Route struct {
	Family    int    `json:"family"`
	Gateway   string `json:"gateway,omitempty"`
	Interface string `json:"interface"`
	Metric    int    `json:"metric"`
}

type Status struct {
	Routes     []Route   `json:"default_routes"`
	DNSServers []string  `json:"dns_servers"`
	DNSSearch  []string  `json:"dns_search"`
	Adapters   []Adapter `json:"adapters"`
	Collected  time.Time `json:"collected_at"`
}

func (s Sources) withDefaults() Sources {
	def := func(v *string, d string) {
		if *v == "" {
			*v = d
		}
	}
	def(&s.SysNet, "/sys/class/net")
	def(&s.Route4, "/proc/net/route")
	def(&s.Route6, "/proc/net/ipv6_route")
	def(&s.Resolv, "/etc/resolv.conf")
	def(&s.Interfaces, connectivity.DefaultInterfacesFile)
	def(&s.InterfacesDir, connectivity.DefaultInterfacesDir)
	def(&s.Ifstate, "/run/network/ifstate")
	return s
}

func read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func lines(path string) []string {
	var out []string
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		out = append(out, sc.Text())
	}
	return out
}

// Collect gathers the overview. A value that cannot be determined stays empty.
func Collect(ctx context.Context, s Sources) Status {
	s = s.withDefaults()
	status := Status{Routes: routes(s), DNSServers: []string{}, DNSSearch: []string{}, Adapters: []Adapter{}, Collected: time.Now()}
	for _, line := range lines(s.Resolv) {
		switch f := strings.Fields(line); {
		case len(f) >= 2 && f[0] == "nameserver":
			status.DNSServers = append(status.DNSServers, f[1])
		case len(f) >= 2 && f[0] == "search":
			status.DNSSearch = append(status.DNSSearch, f[1:]...)
		}
	}
	addresses, known := s.addresses(ctx)
	static := s.configured()
	entries, _ := os.ReadDir(s.SysNet)
	for _, entry := range entries {
		name := entry.Name()
		if name == "lo" {
			continue
		}
		base := filepath.Join(s.SysNet, name)
		a := Adapter{Name: name, Type: "virtual", IPv4: []Address{}, IPv6: []Address{}, MAC: read(filepath.Join(base, "address"))}
		if strings.Trim(a.MAC, "0:") == "" {
			a.MAC = ""
		}
		if _, err := os.Stat(filepath.Join(base, "device")); err == nil {
			a.Physical, a.Bus = true, connectivity.AdapterBus(s.SysNet, name)
		}
		_, wireless := os.Stat(filepath.Join(base, "wireless"))
		switch {
		case a.Physical && wireless == nil:
			a.Type = "wifi"
		case a.Physical && read(filepath.Join(base, "type")) == "1":
			a.Type = "ethernet"
		case strings.Contains(read(filepath.Join(base, "uevent")), "DEVTYPE=wireguard"),
			strings.HasPrefix(name, "wg"), strings.HasPrefix(name, "tun"):
			a.Type = "vpn"
		}
		a.MTU, _ = strconv.Atoi(read(filepath.Join(base, "mtu")))
		flags, _ := strconv.ParseUint(strings.TrimPrefix(read(filepath.Join(base, "flags")), "0x"), 16, 32)
		up := flags&1 != 0
		// Reading carrier or speed fails while there is no link.
		link := read(filepath.Join(base, "carrier")) == "1"
		if speed, err := strconv.Atoi(read(filepath.Join(base, "speed"))); err == nil && speed > 0 && link {
			a.SpeedMbit = speed
		}
		global := false
		for _, info := range addresses[name] {
			global = global || info.Scope == "global"
		}
		switch {
		case !up:
			a.State = "disabled"
		case !link:
			a.State = "disconnected"
		case known && !global:
			a.State = "no_address"
		default:
			a.State = "connected"
		}
		if a.Type == "wifi" && a.State != "disabled" && link {
			a.WiFi = s.wifi(ctx, name)
		}
		for _, info := range addresses[name] {
			address := Address{Address: info.Local + "/" + strconv.Itoa(info.Prefix), Scope: info.Scope}
			if info.Family == "inet" {
				address.Method = s.method(info, name, a.WiFi, static)
				a.IPv4 = append(a.IPv4, address)
				continue
			}
			if info.Dynamic {
				address.Method = "auto"
			}
			a.IPv6 = append(a.IPv6, address)
		}
		status.Adapters = append(status.Adapters, a)
	}
	// IPv4 routes come first and each family is sorted by metric.
	for _, route := range status.Routes {
		for i := range status.Adapters {
			a := &status.Adapters[i]
			if a.Name != route.Interface {
				continue
			}
			if route == status.Routes[0] {
				a.Active = true
			}
			if route.Family == 4 && a.Gateway == "" {
				a.Gateway = route.Gateway
			} else if route.Family == 6 && a.Gateway6 == "" {
				a.Gateway6 = route.Gateway
			}
		}
	}
	rank := map[string]int{"ethernet": 0, "wifi": 1, "vpn": 2, "virtual": 3}
	slices.SortStableFunc(status.Adapters, func(a, b Adapter) int {
		if a.Active != b.Active {
			if a.Active {
				return -1
			}
			return 1
		}
		return rank[a.Type] - rank[b.Type]
	})
	return status
}

type addrInfo struct {
	Family  string `json:"family"`
	Local   string `json:"local"`
	Prefix  int    `json:"prefixlen"`
	Scope   string `json:"scope"`
	Dynamic bool   `json:"dynamic"`
}

// addresses reports false when they could not be read.
func (s Sources) addresses(ctx context.Context) (map[string][]addrInfo, bool) {
	out, err := s.Run(ctx, "ip", "-j", "addr", "show")
	if err != nil {
		return nil, false
	}
	var links []struct {
		Name string     `json:"ifname"`
		Info []addrInfo `json:"addr_info"`
	}
	if json.Unmarshal([]byte(out), &links) != nil {
		return nil, false
	}
	result := map[string][]addrInfo{}
	for _, l := range links {
		result[l.Name] = l.Info
	}
	return result, true
}

// configured reads ifupdown: the static interfaces, and those handed to
// wpa-roam, whose saved networks use DHCP unless set otherwise.
func (s Sources) configured() map[string]bool {
	static := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(s.InterfacesDir, "*.conf"))
	for _, file := range append([]string{s.Interfaces}, files...) {
		for _, line := range lines(file) {
			f := strings.Fields(line)
			if len(f) >= 4 && f[0] == "iface" && f[2] == "inet" {
				static[f[1]] = f[3] == "static"
			}
		}
	}
	return static
}

// roamingSection asks wpa_supplicant which section wpa-roam uses. The service
// may ask (group netdev), while ifupdown's own record is readable by root only.
func (s Sources) roamingSection(ctx context.Context, iface string) string {
	out, err := s.Run(ctx, "wpa_cli", "-i", iface, "status")
	if err != nil {
		return ""
	}
	// The SSID in this output is chosen by others, but wpa_supplicant escapes
	// line breaks, so it cannot forge an id_str line.
	for _, line := range strings.Split(out, "\n") {
		if id, ok := strings.CutPrefix(line, "id_str="); ok {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

// broughtUpAs maps an interface to the ifupdown section it was brought up
// with: wpa-roam uses a section per saved network.
func (s Sources) broughtUpAs() map[string]string {
	out := map[string]string{}
	for _, line := range lines(s.Ifstate) {
		if name, logical, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			out[name] = logical
		}
	}
	return out
}

func (s Sources) method(info addrInfo, name string, w *WiFi, static map[string]bool) string {
	if info.Dynamic {
		return "dhcp"
	}
	// What ifupdown really did counts before what is saved for the SSID.
	logical := s.broughtUpAs()[name]
	if (logical == "" || logical == name) && w != nil {
		logical = w.roam
	}
	if logical != "" && logical != name {
		if isStatic, known := static[logical]; known {
			if isStatic {
				return "static"
			}
			return "dhcp"
		}
	}
	profile := ""
	if w != nil && w.SSID != "" {
		profile = s.Profiles[w.SSID]
	}
	switch {
	case profile == "static" || static[name]:
		return "static"
	case profile == "dhcp":
		return "dhcp"
	}
	return ""
}

var iwLine = regexp.MustCompile(`(?m)^\s*(freq|signal|tx bitrate|rx bitrate):\s*(-?[0-9.]+)`)

func (s Sources) wifi(ctx context.Context, name string) *WiFi {
	w := &WiFi{}
	if s.SSID != nil {
		w.SSID = s.SSID(ctx, name)
	}
	w.roam = s.roamingSection(ctx, name)
	out, err := s.Run(ctx, "iw", "dev", name, "link")
	if err != nil {
		return w
	}
	for _, m := range iwLine.FindAllStringSubmatch(out, -1) {
		v, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			continue
		}
		switch m[1] {
		case "freq":
			w.FreqMHz = int(v)
			w.Channel, w.Band = channel(w.FreqMHz)
		case "signal":
			dbm := int(v)
			w.SignalDBM = &dbm
		case "tx bitrate":
			w.TxMbit = v
		case "rx bitrate":
			w.RxMbit = v
		}
	}
	return w
}

func channel(mhz int) (int, string) {
	switch {
	case mhz == 2484:
		return 14, "2.4 GHz"
	case mhz >= 2412 && mhz <= 2472:
		return (mhz - 2407) / 5, "2.4 GHz"
	case mhz >= 5160 && mhz <= 5885:
		return (mhz - 5000) / 5, "5 GHz"
	case mhz >= 5955 && mhz <= 7115:
		return (mhz - 5950) / 5, "6 GHz"
	}
	return 0, ""
}

// routes lists the default routes, IPv4 first, each family by metric.
func routes(s Sources) []Route {
	result := []Route{}
	for _, line := range lines(s.Route4) {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&1 == 0 || flags&0x200 != 0 { // up, not reject
			continue
		}
		r := Route{Family: 4, Interface: f[0]}
		r.Metric, _ = strconv.Atoi(f[6])
		if raw, err := hex.DecodeString(f[2]); err == nil && len(raw) == 4 && f[2] != "00000000" {
			var ip [4]byte
			binary.LittleEndian.PutUint32(ip[:], binary.BigEndian.Uint32(raw))
			r.Gateway = netip.AddrFrom4(ip).String()
		}
		result = append(result, r)
	}
	zero := strings.Repeat("0", 32)
	for _, line := range lines(s.Route6) {
		f := strings.Fields(line)
		if len(f) < 10 || f[0] != zero || f[1] != "00" || f[9] == "lo" {
			continue
		}
		flags, err := strconv.ParseUint(f[8], 16, 32)
		if err != nil || flags&1 == 0 || flags&0x200 != 0 {
			continue
		}
		r := Route{Family: 6, Interface: f[9]}
		metric, _ := strconv.ParseUint(f[5], 16, 32)
		r.Metric = int(metric)
		if raw, err := hex.DecodeString(f[4]); err == nil && len(raw) == 16 && f[4] != zero {
			r.Gateway = netip.AddrFrom16([16]byte(raw)).String()
		}
		result = append(result, r)
	}
	slices.SortStableFunc(result, func(a, b Route) int {
		if a.Family != b.Family {
			return a.Family - b.Family
		}
		return a.Metric - b.Metric
	})
	return result
}
