package server

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/netguard"
	"mupibox/internal/store"
)

// Switching and configuring network adapters. The system agent does the work
// and takes a change back that nobody confirms; here it is decided who has to
// confirm what, and the settings follow once a change is final.

type networkControlRuntime struct {
	mu sync.Mutex
	// What the agent does not know about the change it runs.
	id      string
	own     bool // it touches the adapter the parent came in through
	confirm bool
	failure string // a code
	settle  sync.Mutex
}

type controlledAdapter struct {
	Interface  string `json:"interface"`
	Kind       string `json:"kind"`
	Enabled    bool   `json:"enabled"`
	Connected  bool   `json:"connected"`
	Main       bool   `json:"main"`
	Additional bool   `json:"additional"`
	Own        bool   `json:"own"` // this page was opened through it
	Driver     string `json:"driver,omitempty"`
	mac        string
}

type networkChangeView struct {
	*netguard.Change
	Open bool `json:"open"`
	// Confirm: somebody has to confirm it or did.
	Confirm bool   `json:"confirm"`
	Failure string `json:"failure,omitempty"`
}

type networkControlView struct {
	// Supported is false with a system agent of an older release.
	Supported bool                `json:"supported"`
	Adapters  []controlledAdapter `json:"adapters"`
	// OwnKnown is false if the box cannot tell which adapter this page uses.
	OwnKnown    bool `json:"own_known"`
	PowerSave   bool `json:"power_save"`
	NoDeepPower bool `json:"disable_rtw88_deep_lps"`
	// WiFiRestart: restart the box when the onboard Wi-Fi chip is dead.
	WiFiRestart bool               `json:"wifi_restart"`
	Change      *networkChangeView `json:"change,omitempty"`
}

type networkChangeInput struct {
	Action    string                    `json:"action"`
	Interface string                    `json:"interface"`
	SSID      string                    `json:"ssid,omitempty"`
	Password  string                    `json:"password,omitempty"`
	UseSaved  bool                      `json:"use_saved,omitempty"`
	IPv4      store.WiFiNetworkSettings `json:"ipv4"`
	// Acknowledged: the parent has read that the connection may break.
	Acknowledged bool `json:"acknowledged,omitempty"`
}

// networkClient is where a request comes from.
type networkClient struct {
	local bool   // the box's own screen
	iface string // empty: unknown
}

// interfaceOfAddress is replaced by tests.
var interfaceOfAddress = func(ip net.IP) string {
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			if n, ok := addr.(*net.IPNet); ok && n.IP.Equal(ip) {
				return iface.Name
			}
		}
	}
	return ""
}

func requestNetworkClient(r *http.Request) networkClient {
	kind, _ := r.Context().Value(peerKey{}).(peerKind)
	var ip net.IP
	if kind != peerLocal {
		// Port 80 arrives through the forwarder. The address typed into the
		// browser tells the adapter; a name does not.
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ip = net.ParseIP(strings.Trim(host, "[]"))
	} else if addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		ip = addr.IP
		if ip.IsLoopback() {
			return networkClient{local: true}
		}
	}
	if ip == nil || ip.IsLoopback() {
		return networkClient{}
	}
	return networkClient{iface: interfaceOfAddress(ip)}
}

func (a *API) controlledAdapters(client networkClient) ([]controlledAdapter, bool, error) {
	adapters, configured, _, err := a.networkAdapters()
	if err != nil {
		return nil, false, err
	}
	result, main, known := make([]controlledAdapter, 0, len(adapters)), -1, client.local
	for i, adapter := range adapters {
		own := !client.local && client.iface == adapter.Interface
		known = known || own
		result = append(result, controlledAdapter{Interface: adapter.Interface, Kind: adapter.Kind, Enabled: adapter.Enabled,
			Connected: adapter.Enabled && adapter.Connected, Additional: adapter.Additional, Own: own, Driver: adapter.Driver, mac: adapter.MAC})
		if adapter.Enabled && !adapter.Additional && (main < 0 || adapter.Interface == configured || adapter.Connected && !result[main].Connected && result[main].Interface != configured) {
			main = i
		}
	}
	if main >= 0 {
		result[main].Main = true
	}
	return result, known, nil
}

// SettleNetworkChange brings the settings in line with the outcome of the last
// network change. It reports whether a change is still open.
func SettleNetworkChange(ctx context.Context, st *store.Store, manager *connectivity.Manager) (bool, error) {
	change, open, err := manager.NetworkChangeStatus(ctx)
	if err != nil {
		return false, err
	}
	return open, settleNetworkIntent(st, change, open)
}

func settleNetworkIntent(st *store.Store, change *netguard.Change, open bool) error {
	if st == nil {
		return nil
	}
	intent, err := st.LoadNetworkIntent()
	if err != nil || intent == nil {
		return err
	}
	same := change != nil && change.ID == intent.ChangeID
	if open && same {
		return nil
	}
	if same && change.Phase == netguard.Kept {
		settings, ok, err := st.LoadBoxSettings()
		if err != nil {
			return err
		}
		if ok {
			intent.Apply(&settings.WiFi)
			if err = st.SaveBoxSettings(settings); err != nil {
				return err
			}
		}
	}
	return st.DeleteNetworkIntent()
}

func (a *API) networkChangeStatus(ctx context.Context) (*networkChangeView, error) {
	a.netControl.settle.Lock()
	defer a.netControl.settle.Unlock()
	change, open, err := a.Connectivity.NetworkChangeStatus(ctx)
	if err != nil {
		return nil, err
	}
	if err = settleNetworkIntent(a.Store, change, open); err != nil {
		log.Printf("settings after a network change: %v", err)
	}
	if change == nil {
		return nil, nil
	}
	view := &networkChangeView{Change: change, Open: open, Confirm: change.Phase == netguard.Waiting}
	a.netControl.mu.Lock()
	defer a.netControl.mu.Unlock()
	if a.netControl.id == change.ID {
		view.Confirm, view.Failure = view.Confirm || a.netControl.confirm, a.netControl.failure
	}
	return view, nil
}

// networkBusy answers requests that would change the network beside an open
// change. An older agent knows no such changes.
func (a *API) networkBusy(w http.ResponseWriter, r *http.Request) bool {
	if a.Connectivity == nil {
		return false
	}
	_, open, err := a.Connectivity.NetworkChangeStatus(r.Context())
	if !open && (err == nil || errors.Is(err, connectivity.ErrNetworkUnsupported)) {
		return false
	}
	networkProblem(w, http.StatusConflict, netguard.ErrBusy.Error())
	return true
}

func networkProblem(w http.ResponseWriter, status int, code string) {
	jsonResponse(w, status, map[string]string{"error": code, "code": code})
}

// networkFailure reduces an error to a code the page can translate.
func networkFailure(err error) string {
	if errors.Is(err, connectivity.ErrWiFiWrongKey) {
		return "wifi_wrong_key"
	}
	for _, code := range []string{"network_last_path", "network_main_affected", "network_no_path", "network_address_used", "network_busy", "network_unsupported"} {
		if strings.HasPrefix(err.Error(), code) {
			return code
		}
	}
	return "network_failed"
}

func validIPv4Settings(v store.WiFiNetworkSettings) bool {
	switch v.Mode {
	case "dhcp":
		return true
	case "static":
	default:
		return false
	}
	ip, network, err := net.ParseCIDR(v.Address)
	gateway := net.ParseIP(v.Gateway)
	if err != nil || ip.To4() == nil || !ip.IsGlobalUnicast() || gateway.To4() == nil || !network.Contains(gateway) || gateway.Equal(ip) || len(v.DNS) > 2 {
		return false
	}
	for _, server := range v.DNS {
		if net.ParseIP(server).To4() == nil {
			return false
		}
	}
	return true
}

// networkPlan is a checked request.
type networkPlan struct {
	input   networkChangeInput
	target  controlledAdapter
	kind    string
	other   string // takes over when the main connection is switched off
	own     bool
	confirm bool
	intent  store.NetworkIntent
	wifi    store.WiFiSettings
}

func (a *API) planNetworkChange(ctx context.Context, in networkChangeInput, client networkClient) (networkPlan, string, error) {
	in.Interface = strings.TrimSpace(in.Interface)
	plan := networkPlan{input: in}
	settings, err := a.currentSettings()
	if err != nil {
		return plan, "", err
	}
	plan.wifi = settings.WiFi
	adapters, known, err := a.controlledAdapters(client)
	if err != nil {
		return plan, "", err
	}
	found := false
	for _, adapter := range adapters {
		if adapter.Interface == in.Interface {
			plan.target, found = adapter, true
		}
	}
	if !found {
		return plan, "network_adapter_unknown", nil
	}
	target, wifi := plan.target, plan.target.Kind == "wifi"
	// If the box cannot tell, it may be this one.
	plan.own = target.Own || !known
	plan.confirm = plan.own || target.Main
	if in.Action != "enable" && !target.Enabled {
		return plan, "network_adapter_off", nil
	}
	current := func() (bool, error) {
		networks, err := a.Connectivity.SavedWiFiNetworks(ctx, in.Interface)
		for _, network := range networks {
			if network.SSID == in.SSID && network.Current {
				return true, nil
			}
		}
		return false, err
	}
	switch in.Action {
	case "enable":
		if target.Enabled {
			return plan, "network_adapter_on", nil
		}
		plan.kind, plan.confirm = "enable", false
	case "disable":
		plan.kind, plan.confirm = "disable", plan.own
		if !target.Main {
			break
		}
		plan.confirm = true
		var other *controlledAdapter
		for i := range adapters {
			if c := &adapters[i]; c.Interface != target.Interface && c.Connected && (other == nil || c.Additional && !other.Additional) {
				other = c
			}
		}
		if other == nil {
			return plan, "network_last_path", nil
		}
		plan.other = other.Interface
		plan.intent.PrimaryInterface, plan.intent.PrimaryMAC = other.Interface, other.mac
	case "main":
		if target.Main {
			return plan, "network_already_main", nil
		}
		if !target.Connected {
			return plan, "network_no_path", nil
		}
		plan.kind, plan.confirm = "main", true
		plan.intent.PrimaryInterface, plan.intent.PrimaryMAC = target.Interface, target.mac
	case "address":
		if wifi {
			return plan, "network_change_invalid", nil
		}
		if !validIPv4Settings(in.IPv4) {
			return plan, "network_address_invalid", nil
		}
		plan.kind = "address"
	case "wifi":
		if !wifi || in.SSID == "" {
			return plan, "network_change_invalid", nil
		}
		plan.kind, plan.intent.SSID = "wifi", in.SSID
		profile, ok := settings.WiFi.Profiles[in.SSID]
		if !ok {
			profile = store.WiFiNetworkSettings{Mode: "dhcp"}
		}
		plan.intent.Profile = &profile
	case "wifi_address", "wifi_forget":
		if !wifi || in.SSID == "" {
			return plan, "network_change_invalid", nil
		}
		connected, err := current()
		if err != nil {
			return plan, "", err
		}
		plan.kind, plan.intent.SSID = "wifi", in.SSID
		if in.Action == "wifi_forget" {
			plan.confirm = plan.confirm && connected
			break
		}
		if target.Additional {
			return plan, "network_dhcp_only", nil
		}
		if !connected {
			return plan, "network_not_connected", nil
		}
		if !validIPv4Settings(in.IPv4) {
			return plan, "network_address_invalid", nil
		}
		plan.kind = "address"
		profile := in.IPv4
		plan.intent.Profile = &profile
	default:
		return plan, "network_change_invalid", nil
	}
	return plan, "", nil
}

func (a *API) waitForNetworkPath(ctx context.Context, iface string) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for {
		if a.Connectivity.CheckNetworkPath(ctx, iface) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("network_no_path")
		case <-time.After(networkPathPoll):
		}
	}
}

// Replaced by tests.
var networkPathPoll, networkChangeDelay = time.Second, 750 * time.Millisecond

// applyNetworkPlan does the work. ctx carries the id of the change.
func (a *API) applyNetworkPlan(ctx context.Context, plan networkPlan) error {
	m, iface, powerSave := a.Connectivity, plan.target.Interface, plan.wifi.PowerSave
	next := plan.wifi
	next.Profiles = map[string]store.WiFiNetworkSettings{}
	for ssid, profile := range plan.wifi.Profiles {
		next.Profiles[ssid] = profile
	}
	plan.intent.Apply(&next)
	step := func(name string) { m.NetworkChangeStep(ctx, name) }
	switch plan.input.Action {
	case "enable":
		step("enabling")
		// Without a cable or a saved network the adapter stays on, not connected.
		_, err := m.AddNetworkAdapter(ctx, iface, powerSave, nil)
		return err
	case "disable":
		step("disabling")
		if plan.other != "" {
			return m.SetMainNetworkAdapter(ctx, plan.other, powerSave, false)
		}
		return m.RemoveNetworkAdapter(ctx, iface)
	case "main":
		step("switching")
		return m.SetMainNetworkAdapter(ctx, iface, powerSave, true)
	case "address":
		step("address")
		config := connectivity.IPv4Config{Mode: plan.input.IPv4.Mode, Interface: iface}
		if config.Mode == "static" {
			config.Address, config.Gateway, config.DNS = plan.input.IPv4.Address, plan.input.IPv4.Gateway, plan.input.IPv4.DNS
		}
		if plan.target.Additional {
			_, err := m.AddNetworkAdapter(ctx, iface, powerSave, &config)
			return err
		}
		if err := m.ApplyIPv4(ctx, config); err != nil {
			return err
		}
	case "wifi":
		step("connecting")
		if err := m.ConnectWiFi(ctx, connectivity.WiFiConnectRequest{SSID: plan.input.SSID, Password: plan.input.Password, UseSaved: plan.input.UseSaved, Interface: iface}); err != nil {
			return err
		}
		step("address")
		if plan.target.Additional {
			if _, err := m.AddNetworkAdapter(ctx, iface, powerSave, nil); err != nil {
				return err
			}
			break
		}
		if err := a.applyWiFiProfiles(ctx, store.BoxSettings{WiFi: next}, iface); err != nil {
			return err
		}
	case "wifi_address":
		step("address")
		// The profile alone would only count at the next connection, and the
		// parent would confirm something that was never tried.
		config := connectivity.IPv4Config{Mode: plan.input.IPv4.Mode, Interface: iface}
		if config.Mode == "static" {
			config.Address, config.Gateway, config.DNS = plan.input.IPv4.Address, plan.input.IPv4.Gateway, plan.input.IPv4.DNS
		}
		if err := m.ApplyIPv4(ctx, config); err != nil {
			return err
		}
		if err := a.applyWiFiProfiles(ctx, store.BoxSettings{WiFi: next}, iface); err != nil {
			return err
		}
	case "wifi_forget":
		step("disabling")
		if err := m.ForgetWiFi(ctx, iface, plan.input.SSID); err != nil {
			return err
		}
		// Another saved network or adapter may take over; the agent checks
		// that one does.
		return m.ApplyWiFiProfiles(ctx, wifiProfileConfigs(next.Profiles), powerSave)
	}
	step("checking")
	return a.waitForNetworkPath(ctx, iface)
}

func (a *API) startNetworkChange(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil || a.Connectivity == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("persistent connectivity settings unavailable"))
		return
	}
	var in networkChangeInput
	if err := decode(w, r, &in); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	// The settings of the previous change first: this one builds on them.
	if status, err := a.networkChangeStatus(r.Context()); err != nil {
		networkProblem(w, http.StatusServiceUnavailable, networkFailure(err))
		return
	} else if status != nil && status.Open {
		networkProblem(w, http.StatusConflict, netguard.ErrBusy.Error())
		return
	}
	plan, code, err := a.planNetworkChange(r.Context(), in, requestNetworkClient(r))
	if err != nil {
		problem(w, http.StatusServiceUnavailable, err)
		return
	}
	if code != "" {
		networkProblem(w, http.StatusConflict, code)
		return
	}
	if plan.confirm && !in.Acknowledged {
		code = "network_ack_main"
		if plan.own {
			code = "network_ack_own"
		}
		// Not 428: the admin page reads that as "no password yet" and signs out.
		networkProblem(w, http.StatusConflict, code)
		return
	}
	// Together: a request in between would find the intent of a change it has
	// not heard of and drop it.
	a.netControl.settle.Lock()
	id, err := a.Connectivity.BeginNetworkChange(r.Context(), plan.kind, plan.target.Interface)
	if err != nil {
		a.netControl.settle.Unlock()
		networkProblem(w, http.StatusConflict, networkFailure(err))
		return
	}
	a.netControl.mu.Lock()
	a.netControl.id, a.netControl.own, a.netControl.confirm, a.netControl.failure = id, plan.own, plan.confirm, ""
	a.netControl.mu.Unlock()
	plan.intent.ChangeID = id
	err = a.Store.SaveNetworkIntent(plan.intent)
	a.netControl.settle.Unlock()
	if err != nil {
		_ = a.Connectivity.RevertNetworkChange(context.WithoutCancel(r.Context()), id, "failed")
		problem(w, http.StatusInternalServerError, err)
		return
	}
	jsonResponse(w, http.StatusAccepted, map[string]any{"id": id, "confirm": plan.confirm})
	go a.runNetworkPlan(id, plan)
}

// runNetworkPlan works without the browser: the connection may break.
func (a *API) runNetworkPlan(id string, plan networkPlan) {
	time.Sleep(networkChangeDelay) // the answer has to reach the browser first
	// Shorter than the agent's own limit, so that nothing runs on behind it.
	ctx, cancel := context.WithTimeout(connectivity.WithNetworkChange(context.Background(), id), 200*time.Second)
	defer cancel()
	err := a.applyNetworkPlan(ctx, plan)
	if err == nil {
		err = a.Connectivity.FinishNetworkChange(ctx, plan.confirm)
	}
	if err != nil {
		// No details: they may contain the name of a network.
		code := networkFailure(err)
		log.Printf("network change %s on %s failed: %s", plan.input.Action, plan.target.Interface, code)
		a.netControl.mu.Lock()
		if a.netControl.id == id {
			a.netControl.failure = code
		}
		a.netControl.mu.Unlock()
		undo, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err = a.Connectivity.RevertNetworkChange(undo, id, "failed"); err != nil && !errors.Is(err, netguard.ErrUnknown) {
			log.Printf("network change could not be taken back at once, the system agent does it by itself: %v", err)
		}
		return
	}
	if !plan.confirm {
		done, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, _ = a.networkChangeStatus(done)
	}
}

func (a *API) finishNetworkChange(w http.ResponseWriter, r *http.Request, keep bool) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decode(w, r, &in); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	if a.Connectivity == nil || in.ID == "" {
		networkProblem(w, http.StatusConflict, netguard.ErrUnknown.Error())
		return
	}
	var err error
	if keep {
		change, open, statusErr := a.Connectivity.NetworkChangeStatus(r.Context())
		if statusErr != nil || !open || change == nil || change.ID != in.ID {
			networkProblem(w, http.StatusConflict, netguard.ErrUnknown.Error())
			return
		}
		a.netControl.mu.Lock()
		own := a.netControl.id == in.ID && a.netControl.own
		a.netControl.mu.Unlock()
		// A new address is not proven by a request through another adapter. A
		// VPN runs on top of one of them and says nothing either way.
		adapters, _, listErr := a.controlledAdapters(requestNetworkClient(r))
		elsewhere := slices.ContainsFunc(adapters, func(c controlledAdapter) bool { return c.Own && c.Interface != change.Interface })
		if listErr == nil && own && elsewhere && (change.Kind == "address" || change.Kind == "wifi") {
			networkProblem(w, http.StatusConflict, "network_confirm_elsewhere")
			return
		}
		err = a.Connectivity.KeepNetworkChange(r.Context(), in.ID)
	} else {
		err = a.Connectivity.RevertNetworkChange(r.Context(), in.ID, "cancelled")
	}
	if err != nil {
		code := "network_failed"
		if errors.Is(err, netguard.ErrUnknown) || errors.Is(err, netguard.ErrTooEarly) {
			code = err.Error()
		}
		networkProblem(w, http.StatusConflict, code)
		return
	}
	a.answerNetworkControl(w, r)
}

func (a *API) answerNetworkControl(w http.ResponseWriter, r *http.Request) {
	if a.Connectivity == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("connectivity manager unavailable"))
		return
	}
	adapters, known, err := a.controlledAdapters(requestNetworkClient(r))
	if err != nil {
		problem(w, http.StatusServiceUnavailable, err)
		return
	}
	view := networkControlView{Adapters: adapters, OwnKnown: known}
	if settings, err := a.currentSettings(); err == nil {
		view.PowerSave, view.NoDeepPower = settings.WiFi.PowerSave, settings.WiFi.DisableRTW88DeepLPS
	}
	if a.Store != nil {
		if watchdog, err := a.Store.WiFiWatchdog(); err == nil {
			view.WiFiRestart = watchdog.Restart
		}
	}
	view.Change, err = a.networkChangeStatus(r.Context())
	view.Supported = err == nil
	if err != nil && !errors.Is(err, connectivity.ErrNetworkUnsupported) {
		problem(w, http.StatusServiceUnavailable, err)
		return
	}
	jsonResponse(w, http.StatusOK, view)
}

// saveNetworkPreferences stores the Wi-Fi power options. No adapter is
// switched; power saving counts from the next connection on.
func (a *API) saveNetworkPreferences(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil || a.Connectivity == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("persistent connectivity settings unavailable"))
		return
	}
	var in struct {
		PowerSave   bool `json:"power_save"`
		NoDeepPower bool `json:"disable_rtw88_deep_lps"`
		// Missing in requests of an older page: stays as it is.
		WiFiRestart *bool `json:"wifi_restart"`
	}
	if err := decode(w, r, &in); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	if a.networkBusy(w, r) {
		return
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		if err == nil {
			err = errors.New("settings not initialized")
		}
		problem(w, http.StatusInternalServerError, err)
		return
	}
	settings.WiFi.PowerSave, settings.WiFi.DisableRTW88DeepLPS = in.PowerSave, in.NoDeepPower
	reboot, err := a.Connectivity.ApplyWiFiStability(r.Context(), in.NoDeepPower)
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	if err = a.Store.SaveBoxSettings(settings); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	if in.WiFiRestart != nil {
		watchdog, err := a.Store.WiFiWatchdog()
		if err == nil {
			watchdog.Restart = *in.WiFiRestart
			err = a.Store.SaveWiFiWatchdog(watchdog)
		}
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err = a.Connectivity.ApplyWiFiProfiles(r.Context(), wifiProfileConfigs(settings.WiFi.Profiles), in.PowerSave); err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]bool{"reboot_required": reboot})
}

func (a *API) registerNetworkControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/admin/network/preferences", a.saveNetworkPreferences)
	mux.HandleFunc("GET /api/admin/network/control", a.answerNetworkControl)
	mux.HandleFunc("POST /api/admin/network/change", a.startNetworkChange)
	mux.HandleFunc("POST /api/admin/network/change/confirm", func(w http.ResponseWriter, r *http.Request) { a.finishNetworkChange(w, r, true) })
	mux.HandleFunc("POST /api/admin/network/change/revert", func(w http.ResponseWriter, r *http.Request) { a.finishNetworkChange(w, r, false) })
}
