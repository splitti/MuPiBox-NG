package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/netguard"
	"mupibox/internal/store"
)

type networkFixture struct {
	*wifiAPIFixture
	t     *testing.T
	guard *netguard.Guard
	fail  sync.Map // action -> error text
	seen  chan string
	// restores counts how often the old configuration came back.
	restores int
}

// newNetworkFixture is a box with the main connection on wlan0 and a wired
// adapter. The agent is a stand-in that uses the real guard.
func newNetworkFixture(t *testing.T) *networkFixture {
	t.Helper()
	f := &networkFixture{t: t, seen: make(chan string, 200), wifiAPIFixture: newWiFiAPIFixture(t, []fakeAdapter{{"wlan0", "02:99:00:00:00:10", "sdio", true}}, "02:99:00:00:00:10")}
	m := f.api.Connectivity
	base := filepath.Join(m.NetworkPath, "eth0")
	_ = os.MkdirAll(filepath.Join(base, "device"), 0o755)
	for file, text := range map[string]string{"address": "02:99:00:00:00:0E", "type": "1", "operstate": "up"} {
		_ = os.WriteFile(filepath.Join(base, file), []byte(text+"\n"), 0o644)
	}
	f.ipv4["wlan0"] = true
	f.runner.outputs["wpa_cli -i wlan0 list_networks"] = "network id / ssid / bssid / flags\n0\tTestnet\tany\t[CURRENT]\n"
	f.guard = &netguard.Guard{Dir: t.TempDir(), Limit: time.Minute, Confirm: time.Minute, RetryGap: time.Millisecond,
		Snapshot: func(string) error { return nil }, Restore: func(context.Context, string) error { f.restores++; return nil },
		Uptime: func() time.Duration { return time.Hour }, BootID: func() string { return "b" }}
	socket := filepath.Join(t.TempDir(), "a.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { listener.Close() })
	m.AgentSocket = socket
	oldPoll, oldDelay := networkPathPoll, networkChangeDelay
	networkPathPoll, networkChangeDelay = time.Millisecond, 0
	t.Cleanup(func() { networkPathPoll, networkChangeDelay = oldPoll, oldDelay })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go f.agent(conn)
		}
	}()
	return f
}

func (f *networkFixture) agent(conn net.Conn) {
	defer conn.Close()
	var q struct {
		Action, Interface, Target string
		ChangeID                  string `json:"change_id"`
		Enabled                   bool
		Mode                      string `json:"ipv4_mode"`
		Address                   string `json:"ipv4_address"`
	}
	if json.NewDecoder(conn).Decode(&q) != nil {
		return
	}
	reply, err := map[string]any{}, error(nil)
	if text, ok := f.fail.Load(q.Action); ok {
		err = errors.New(text.(string))
	} else {
		switch q.Action {
		case "network-change-begin":
			reply["id"], err = f.guard.Begin(q.Target, q.Interface)
		case "network-change-step":
			f.guard.Step(q.ChangeID, q.Target)
		case "network-change-applied":
			err = f.guard.Applied(q.ChangeID, q.Enabled)
		case "network-change-keep":
			err = f.guard.Keep(q.ChangeID)
		case "network-change-revert":
			if q.Target == "failed" {
				err = f.guard.TakeBack(q.ChangeID, "failed")
			} else {
				err = f.guard.Cancel(q.ChangeID)
			}
		case "network-change-status":
			reply["change"], reply["open"] = f.guard.Status()
		case "network-path":
		case "wifi-stability", "wifi-profiles":
			if q.ChangeID != "" {
				if _, err = f.guard.Context(q.ChangeID); err == nil {
					f.seen <- q.Action
				}
			}
		default:
			if _, err = f.guard.Context(q.ChangeID); err == nil {
				f.seen <- strings.TrimSpace(strings.Join([]string{q.Action, q.Interface, q.Mode, q.Address}, " "))
			}
		}
	}
	answer := map[string]any{"ok": err == nil}
	if err != nil {
		answer["error"] = err.Error()
	} else {
		raw, _ := json.Marshal(reply)
		answer["data"] = string(raw)
	}
	_ = json.NewEncoder(conn).Encode(answer)
}

// call sends a request that arrives at the given address of the box.
func (f *networkFixture) call(method, path, body, at string) (int, map[string]any) {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(at), Port: 8090}))
	mux := http.NewServeMux()
	f.api.registerNetworkControlRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (f *networkFixture) phase(want string) *netguard.Change {
	f.t.Helper()
	for range 1000 {
		if c, _ := f.guard.Status(); c != nil && c.Phase == want {
			return c
		}
		time.Sleep(2 * time.Millisecond)
	}
	c, open := f.guard.Status()
	f.t.Fatalf("not %s: %+v %v", want, c, open)
	return nil
}

func (f *networkFixture) did() []string {
	var out []string
	for {
		select {
		case s := <-f.seen:
			out = append(out, s)
		default:
			return out
		}
	}
}

func (f *networkFixture) wifi() store.WiFiSettings {
	f.t.Helper()
	settings, _, err := f.db.LoadBoxSettings()
	if err != nil {
		f.t.Fatal(err)
	}
	return settings.WiFi
}

func (f *networkFixture) enableLAN(additional bool) {
	text := "allow-hotplug eth0\niface eth0 inet dhcp\n"
	if additional {
		text = connectivity.AdditionalMarker + "02:99:00:00:00:0e\n" + text
	}
	if err := os.WriteFile(filepath.Join(f.api.Connectivity.InterfacesDir, "eth0.conf"), []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
	f.mu.Lock()
	f.ipv4["eth0"] = true
	f.mu.Unlock()
}

const viaWiFi, viaLAN, viaElsewhere = "192.0.2.10", "192.0.2.20", "198.51.100.1"

func fakeAddresses(t *testing.T) {
	old := interfaceOfAddress
	t.Cleanup(func() { interfaceOfAddress = old })
	interfaceOfAddress = func(ip net.IP) string {
		return map[string]string{viaWiFi: "wlan0", viaLAN: "eth0"}[ip.String()]
	}
}

func TestSwitchingAnotherAdapterOnNeedsNoConfirmation(t *testing.T) {
	fakeAddresses(t)
	f := newNetworkFixture(t)
	code, body := f.call("POST", "/api/admin/network/change", `{"action":"enable","interface":"eth0"}`, viaWiFi)
	if code != http.StatusAccepted || body["confirm"] != false {
		t.Fatal(code, body)
	}
	f.phase(netguard.Kept)
	if got := f.did(); !slices.Equal(got, []string{"network-add eth0"}) {
		t.Fatal(got)
	}
	if f.wifi().PrimaryMAC != "02:99:00:00:00:10" {
		t.Fatal("main connection changed")
	}
}

func TestOwnAndLastAdapterAreProtected(t *testing.T) {
	fakeAddresses(t)
	f := newNetworkFixture(t)
	disable := func(ack, at string) (int, any) {
		code, body := f.call("POST", "/api/admin/network/change", `{"action":"disable","interface":"wlan0"`+ack+`}`, at)
		return code, body["code"]
	}
	if code, why := disable(`,"acknowledged":true`, viaWiFi); code != 409 || why != "network_last_path" {
		t.Fatal(code, why)
	}
	f.enableLAN(true)
	if code, why := disable("", viaWiFi); code != 409 || why != "network_ack_own" {
		t.Fatal(code, why)
	}
	// Reached under a name or over VPN: it may be this adapter.
	if code, why := disable("", viaElsewhere); code != 409 || why != "network_ack_own" {
		t.Fatal(code, why)
	}
	if code, why := disable("", viaLAN); code != 409 || why != "network_ack_main" {
		t.Fatal(code, why)
	}
	if _, open := f.guard.Status(); open || len(f.did()) > 0 {
		t.Fatal("something ran without the acknowledgement")
	}

	if code, why := disable(`,"acknowledged":true`, viaWiFi); code != 202 {
		t.Fatal(code, why)
	}
	c := f.phase(netguard.Waiting)
	if got := f.did(); !slices.Equal(got, []string{"network-main eth0"}) {
		t.Fatal(got)
	}
	if f.wifi().PrimaryMAC != "02:99:00:00:00:10" {
		t.Fatal("settings changed before the confirmation")
	}
	// Nothing else meets the open change.
	if code, body := f.call("POST", "/api/admin/network/change", `{"action":"enable","interface":"eth0"}`, viaLAN); code != 409 || body["code"] != "network_busy" {
		t.Fatal(code, body)
	}
	if rec := f.do("POST", "/api/connectivity/wifi/connect", `{"ssid":"Testnet","use_saved":true}`); rec.Code != 409 {
		t.Fatal(rec.Code, rec.Body)
	}
	if code, body := f.call("POST", "/api/admin/network/change/confirm", `{"id":"wrong"}`, viaLAN); code != 409 {
		t.Fatal(code, body)
	}
	if code, body := f.call("POST", "/api/admin/network/change/confirm", `{"id":"`+c.ID+`"}`, viaLAN); code != 200 {
		t.Fatal(code, body)
	}
	if w := f.wifi(); w.PrimaryMAC != "02:99:00:00:00:0e" || w.PrimaryInterface != "eth0" {
		t.Fatalf("%+v", w)
	}
	if intent, err := f.db.LoadNetworkIntent(); intent != nil || err != nil {
		t.Fatal(intent, err)
	}
}

func TestNewAddressIsConfirmedThroughItself(t *testing.T) {
	fakeAddresses(t)
	f := newNetworkFixture(t)
	f.enableLAN(true)
	request := `{"action":"wifi_address","interface":"wlan0","ssid":"Testnet","acknowledged":true,"ipv4":{"mode":"static","address":"192.0.2.30/24","gateway":"192.0.2.1","dns":["192.0.2.1"]}}`
	if code, body := f.call("POST", "/api/admin/network/change", request, viaWiFi); code != 202 {
		t.Fatal(code, body)
	}
	c := f.phase(netguard.Waiting)
	if got := f.did(); !slices.Equal(got, []string{"ipv4-config wlan0 static 192.0.2.30/24", "wifi-profiles"}) {
		t.Fatal(got)
	}
	confirm := `{"id":"` + c.ID + `"}`
	if code, body := f.call("POST", "/api/admin/network/change/confirm", confirm, viaLAN); code != 409 || body["code"] != "network_confirm_elsewhere" {
		t.Fatal(code, body)
	}
	// No other adapter of the box: a VPN. It does not count as elsewhere.
	if client := (networkClient{iface: "wg0"}); true {
		if adapters, _, err := f.api.controlledAdapters(client); err != nil || slices.ContainsFunc(adapters, func(c controlledAdapter) bool { return c.Own }) {
			t.Fatal(adapters, err)
		}
	}
	if len(f.wifi().Profiles) != 0 {
		t.Fatal("address stored before the confirmation")
	}
	if code, body := f.call("POST", "/api/admin/network/change/confirm", confirm, viaWiFi); code != 200 {
		t.Fatal(code, body)
	}
	if p := f.wifi().Profiles["Testnet"]; p.Mode != "static" || p.Address != "192.0.2.30/24" {
		t.Fatalf("%+v", p)
	}
}

func TestFailedAndCancelledChangesLeaveTheSettings(t *testing.T) {
	fakeAddresses(t)
	f := newNetworkFixture(t)
	f.enableLAN(true)
	f.fail.Store("network-main", "network_no_path: eth0")
	request := `{"action":"main","interface":"eth0","acknowledged":true}`
	if code, body := f.call("POST", "/api/admin/network/change", request, viaWiFi); code != 202 {
		t.Fatal(code, body)
	}
	f.phase(netguard.Restored)
	for range 500 {
		if _, body := f.call("GET", "/api/admin/network/control", "", viaWiFi); body["change"].(map[string]any)["failure"] == "network_no_path" {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	_, body := f.call("GET", "/api/admin/network/control", "", viaWiFi)
	if change := body["change"].(map[string]any); change["failure"] != "network_no_path" || change["open"] != false || body["supported"] != true {
		t.Fatal(body)
	}
	f.fail.Delete("network-main")
	if code, body := f.call("POST", "/api/admin/network/change", request, viaWiFi); code != 202 {
		t.Fatal(code, body)
	}
	c := f.phase(netguard.Waiting)
	if code, body := f.call("POST", "/api/admin/network/change/revert", `{"id":"`+c.ID+`"}`, viaWiFi); code != 200 {
		t.Fatal(code, body)
	}
	f.phase(netguard.Restored)
	f.call("GET", "/api/admin/network/control", "", viaWiFi)
	if intent, _ := f.db.LoadNetworkIntent(); intent != nil || f.wifi().PrimaryMAC != "02:99:00:00:00:10" || f.restores != 2 {
		t.Fatalf("%+v %+v %d", intent, f.wifi(), f.restores)
	}
}

// No cable yet, or no network chosen on a box set up by cable: the adapter
// stays on and waits.
func TestEnablingWithoutAPathKeepsTheAdapterOn(t *testing.T) {
	for _, name := range []string{"eth0", "wlan0"} {
		t.Run(name, func(t *testing.T) {
			fakeAddresses(t)
			f := newNetworkFixture(t)
			own := viaWiFi
			if name == "wlan0" {
				f.enableLAN(false)
				own = viaLAN
				if err := os.Remove(filepath.Join(f.api.Connectivity.InterfacesDir, "wlan0.conf")); err != nil {
					t.Fatal(err)
				}
			}
			f.fail.Store("network-path", "network_no_path")
			code, body := f.call("POST", "/api/admin/network/change", `{"action":"enable","interface":"`+name+`"}`, own)
			if code != 202 {
				t.Fatal(code, body)
			}
			f.phase(netguard.Kept)
		})
	}
}

func TestPowerOptionsSwitchNoAdapter(t *testing.T) {
	fakeAddresses(t)
	f := newNetworkFixture(t)
	f.enableLAN(false)
	if code, body := f.call("PUT", "/api/admin/network/preferences", `{"power_save":true,"disable_rtw88_deep_lps":false}`, viaWiFi); code != 200 {
		t.Fatal(code, body)
	}
	if w := f.wifi(); !w.PowerSave || w.PrimaryMAC != "02:99:00:00:00:10" {
		t.Fatalf("%+v", w)
	}
	if _, body := f.call("GET", "/api/admin/network/control", "", viaWiFi); body["power_save"] != true {
		t.Fatal(body)
	}
}

func TestInvalidChangesAreRefused(t *testing.T) {
	fakeAddresses(t)
	f := newNetworkFixture(t)
	for body, want := range map[string]string{
		`{"action":"enable","interface":"eth7"}`:                                              "network_adapter_unknown",
		`{"action":"enable","interface":"wlan0"}`:                                             "network_adapter_on",
		`{"action":"disable","interface":"eth0"}`:                                             "network_adapter_off",
		`{"action":"main","interface":"wlan0"}`:                                               "network_already_main",
		`{"action":"reboot","interface":"wlan0"}`:                                             "network_change_invalid",
		`{"action":"address","interface":"wlan0","ipv4":{"mode":"dhcp"}}`:                     "network_change_invalid",
		`{"action":"wifi","interface":"wlan0"}`:                                               "network_change_invalid",
		`{"action":"wifi_address","interface":"wlan0","ssid":"Other","ipv4":{"mode":"dhcp"}}`: "network_not_connected",
		`{"action":"wifi_address","interface":"wlan0","ssid":"Testnet","ipv4":{"mode":"static","address":"192.0.2.30/24","gateway":"198.51.100.1"}}`: "network_address_invalid",
	} {
		code, got := f.call("POST", "/api/admin/network/change", body, viaWiFi)
		if code != 409 || got["code"] != want {
			t.Errorf("%s: %d %v", body, code, got)
		}
	}
	if len(f.did()) > 0 {
		t.Fatal("refused changes reached the agent")
	}
}

// The outcome reaches the settings even if the backend restarts in between.
func TestSettingsFollowTheOutcomeAfterARestart(t *testing.T) {
	f := newNetworkFixture(t)
	ctx, m := context.Background(), f.api.Connectivity
	for _, keep := range []bool{false, true} {
		id, err := m.BeginNetworkChange(ctx, "main", "eth0")
		if err != nil {
			t.Fatal(err)
		}
		if err = f.db.SaveNetworkIntent(store.NetworkIntent{ChangeID: id, PrimaryMAC: "02:99:00:00:00:0E", PrimaryInterface: "eth0"}); err != nil {
			t.Fatal(err)
		}
		if err = m.FinishNetworkChange(connectivity.WithNetworkChange(ctx, id), true); err != nil {
			t.Fatal(err)
		}
		if open, err := SettleNetworkChange(ctx, f.db, m); !open || err != nil {
			t.Fatal(open, err)
		}
		if keep {
			err = m.KeepNetworkChange(ctx, id)
		} else if err = m.RevertNetworkChange(ctx, id, "cancelled"); err == nil {
			f.phase(netguard.Restored)
		}
		if err != nil {
			t.Fatal(err)
		}
		if open, err := SettleNetworkChange(ctx, f.db, m); open || err != nil {
			t.Fatal(open, err)
		}
		if got := f.wifi().PrimaryMAC == "02:99:00:00:00:0e"; got != keep {
			t.Fatalf("keep=%v: %+v", keep, f.wifi())
		}
	}
}

func TestRequestNetworkClient(t *testing.T) {
	fakeAddresses(t)
	for name, c := range map[string]struct {
		local string
		kind  peerKind
		host  string
		want  networkClient
	}{
		"box screen":              {"127.0.0.1", peerLocal, "127.0.0.1:8090", networkClient{local: true}},
		"direct":                  {viaLAN, peerLocal, "box.example", networkClient{iface: "eth0"}},
		"port 80 by address":      {"127.0.0.1", peerForwarded, viaWiFi, networkClient{iface: "wlan0"}},
		"port 80 by name":         {"127.0.0.1", peerForwarded, "box.example", networkClient{}},
		"port 80 claims loopback": {"127.0.0.1", peerForwarded, "127.0.0.1", networkClient{}},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = c.host
		ctx := context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(c.local), Port: 8090})
		if got := requestNetworkClient(r.WithContext(context.WithValue(ctx, peerKey{}, c.kind))); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestNetworkControlNeedsTheAdmin(t *testing.T) {
	f := newNetworkFixture(t)
	if rec := f.do("PUT", "/api/admin/password", `{"new_password":"network-test-1"}`); rec.Code >= 400 {
		t.Fatal(rec.Code, rec.Body)
	}
	for path, method := range map[string]string{"control": "GET", "change": "POST", "change/confirm": "POST", "change/revert": "POST"} {
		if rec := f.do(method, "/api/admin/network/"+path, `{}`); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}
