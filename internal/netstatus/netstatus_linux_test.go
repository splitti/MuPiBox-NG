package netstatus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// All names and addresses here are invented (documentation ranges).

type host struct {
	t    *testing.T
	root string
	src  Sources
	out  map[string]string
}

func newHost(t *testing.T) *host {
	h := &host{t: t, root: t.TempDir(), out: map[string]string{}}
	h.src = Sources{
		SysNet: h.p("sys"), Route4: h.p("route"), Route6: h.p("route6"), Resolv: h.p("resolv"),
		Interfaces: h.p("interfaces"), InterfacesDir: h.p("interfaces.d"), Ifstate: h.p("ifstate"),
		Run: func(_ context.Context, name string, args ...string) (string, error) {
			key := name
			if name == "iw" {
				key = "iw " + args[1]
			}
			if v, ok := h.out[key]; ok {
				return v, nil
			}
			return "", errors.New("unavailable")
		},
		SSID: func(context.Context, string) string { return "Example-Net" },
	}
	h.out["ip"] = "[]"
	return h
}

func (h *host) p(name string) string { return filepath.Join(h.root, name) }

func (h *host) write(name, content string) {
	p := h.p(name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *host) adapter(name, kind, carrier, flags string) {
	base := "sys/" + name + "/"
	for k, v := range map[string]string{"address": "02:00:00:00:00:01", "mtu": "1500", "flags": flags, "carrier": carrier, "type": "1", "speed": "1000"} {
		h.write(base+k, v+"\n")
	}
	if kind == "wifi" || kind == "ethernet" {
		h.write(base+"device/x", "")
	}
	if kind == "wifi" {
		h.write(base+"wireless/x", "")
	}
}

func find(s Status, name string) Adapter {
	for _, a := range s.Adapters {
		if a.Name == name {
			return a
		}
	}
	return Adapter{}
}

const route4 = "Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT\n"

func gw(iface, metric string) string {
	return iface + " 00000000 010200C0 0003 0 0 " + metric + " 00000000 0 0 0\n"
}

const ipBoth = `[
 {"ifname":"eth0","addr_info":[{"family":"inet","local":"192.0.2.10","prefixlen":24,"scope":"global","dynamic":true}]},
 {"ifname":"wlan0","addr_info":[{"family":"inet","local":"192.0.2.20","prefixlen":24,"scope":"global"},
   {"family":"inet6","local":"2001:db8::20","prefixlen":64,"scope":"global","dynamic":true},
   {"family":"inet6","local":"fe80::20","prefixlen":64,"scope":"link"}]}]`

func TestLANAndWiFiTogether(t *testing.T) {
	h := newHost(t)
	h.adapter("eth0", "ethernet", "1", "0x1003")
	h.adapter("wlan0", "wifi", "1", "0x1003")
	h.adapter("wg0", "", "1", "0x91")
	h.adapter("docker0", "", "0", "0x1002")
	h.write("route", route4+gw("wlan0", "600")+gw("eth0", "100"))
	h.write("resolv", "# x\nsearch example\nnameserver 192.0.2.1\nnameserver 2001:db8::1\n")
	h.write("interfaces.d/wlan0.conf", "iface wlan0 inet manual\nwpa-roam /etc/x.conf\niface default inet dhcp\n")
	h.write("ifstate", "wlan0=default\nlo=lo\n")
	h.out["ip"] = ipBoth
	h.out["iw wlan0"] = "Connected to 02:00:00:00:00:02 (on wlan0)\n\tfreq: 5520.0\n\tsignal: -55 dBm\n\trx bitrate: 200.0 MBit/s\n\ttx bitrate: 150.0 MBit/s\n"
	s := Collect(context.Background(), h.src)
	eth, wlan := find(s, "eth0"), find(s, "wlan0")
	if !eth.Active || wlan.Active || eth.Gateway != "192.0.2.1" || wlan.Gateway != "192.0.2.1" || s.Adapters[0].Name != "eth0" {
		t.Fatalf("lower metric is active: %+v %+v", eth, wlan)
	}
	if eth.State != "connected" || eth.SpeedMbit != 1000 || eth.IPv4[0].Method != "dhcp" || eth.IPv4[0].Address != "192.0.2.10/24" {
		t.Fatalf("eth0: %+v", eth)
	}
	w := wlan.WiFi
	if w == nil || w.SSID != "Example-Net" || w.Channel != 104 || w.Band != "5 GHz" || *w.SignalDBM != -55 || w.TxMbit != 150 {
		t.Fatalf("wifi: %+v", w)
	}
	if wlan.IPv4[0].Method != "dhcp" || len(wlan.IPv6) != 2 || wlan.IPv6[0].Method != "auto" || wlan.IPv6[1].Scope != "link" {
		t.Fatalf("wlan0: %+v", wlan)
	}
	if find(s, "wg0").Type != "vpn" || find(s, "docker0").Type != "virtual" || find(s, "docker0").Physical {
		t.Fatal("virtual adapters")
	}
	if strings.Join(s.DNSServers, " ") != "192.0.2.1 2001:db8::1" || s.DNSSearch[0] != "example" {
		t.Fatal(s.DNSServers, s.DNSSearch)
	}
}

func TestStaticAndUnknownConfiguration(t *testing.T) {
	h := newHost(t)
	h.adapter("eth0", "ethernet", "1", "0x1003")
	h.adapter("wlan0", "wifi", "1", "0x1003")
	h.out["ip"] = strings.Replace(ipBoth, `,"dynamic":true`, "", 1)
	h.write("interfaces", "iface eth0 inet static\n")
	h.src.Profiles = map[string]string{"Example-Net": "static"}
	s := Collect(context.Background(), h.src)
	if find(s, "eth0").IPv4[0].Method != "static" || find(s, "wlan0").IPv4[0].Method != "static" {
		t.Fatal(s.Adapters)
	}
	h.write("interfaces", "")
	h.src.Profiles = nil
	s = Collect(context.Background(), h.src)
	if m := find(s, "eth0").IPv4[0].Method; m != "" {
		t.Fatal("unknown must stay empty:", m)
	}
}

func TestLinkAddressAndRouteAreSeparate(t *testing.T) {
	h := newHost(t)
	h.adapter("eth0", "ethernet", "0", "0x1003") // cable out
	h.adapter("eth1", "ethernet", "1", "0x1003") // cable, no address
	h.adapter("eth2", "ethernet", "1", "0x1002") // switched off
	h.adapter("wlan0", "wifi", "1", "0x1003")    // address, no gateway
	h.out["ip"] = `[{"ifname":"wlan0","addr_info":[{"family":"inet","local":"192.0.2.20","prefixlen":24,"scope":"global"}]},
	  {"ifname":"eth1","addr_info":[{"family":"inet6","local":"fe80::1","prefixlen":64,"scope":"link"}]}]`
	s := Collect(context.Background(), h.src)
	for name, state := range map[string]string{"eth0": "disconnected", "eth1": "no_address", "eth2": "disabled", "wlan0": "connected"} {
		if a := find(s, name); a.State != state || a.Active || a.Gateway != "" {
			t.Fatal(name, a.State)
		}
	}
	if find(s, "eth0").SpeedMbit != 0 || len(s.Routes) != 0 || len(s.DNSServers) != 0 {
		t.Fatal("nothing to report must stay empty")
	}
}

func TestIPv6OnlyAndMissingTools(t *testing.T) {
	h := newHost(t)
	h.adapter("eth0", "ethernet", "1", "0x1003")
	zero := strings.Repeat("0", 32)
	h.write("route6", zero+" 00 "+zero+" 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 eth0\n"+
		zero+" 00 "+zero+" 00 "+zero+" ffffffff 00000001 00000000 00200200 lo\n")
	s := Collect(context.Background(), h.src)
	if a := find(s, "eth0"); !a.Active || a.Gateway6 != "fe80::1" || s.Routes[0].Family != 6 {
		t.Fatal(a, s.Routes)
	}
	delete(h.out, "ip")
	if a := find(Collect(context.Background(), h.src), "eth0"); a.State != "connected" || len(a.IPv4) != 0 {
		t.Fatal("without ip the address is unknown, not missing:", a)
	}
}

func TestMethodFollowsTheRoamingSection(t *testing.T) {
	for _, c := range []struct{ ifstate, profile, want, idStr string }{
		{"wlan0=default\n", "", "dhcp", ""},
		{"wlan0=home\n", "", "static", ""},
		{"wlan0=home\n", "dhcp", "static", ""}, // saved, but not what was brought up
		{"", "", "", ""},                       // roaming alone proves nothing
		{"wlan0=gone\n", "", "", ""},
		{"", "dhcp", "dhcp", ""},
		{"", "static", "static", ""},
		// On the box only wpa_supplicant can tell: ifstate is mode 0600.
		{"", "", "static", "home"},
		{"", "dhcp", "static", "home"},
		{"", "", "dhcp", "default"},
		{"", "", "", "gone"},
	} {
		h := newHost(t)
		h.adapter("wlan0", "wifi", "1", "0x1003")
		h.out["ip"] = strings.ReplaceAll(ipBoth, `,"dynamic":true`, "")
		h.write("interfaces", "iface wlan0 inet manual\nwpa-roam /etc/x.conf\niface default inet dhcp\niface home inet static\n")
		h.write("ifstate", c.ifstate)
		if c.idStr != "" {
			h.out["wpa_cli"] = "ssid=Example-Net\nid_str=" + c.idStr + "\nwpa_state=COMPLETED\n"
		}
		if c.profile != "" {
			h.src.Profiles = map[string]string{"Example-Net": c.profile}
		}
		if got := find(Collect(context.Background(), h.src), "wlan0").IPv4[0].Method; got != c.want {
			t.Errorf("ifstate %q profile %q id_str %q: %q, want %q", c.ifstate, c.profile, c.idStr, got, c.want)
		}
	}
}
