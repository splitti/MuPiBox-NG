package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"mupibox/internal/netstatus"
	"mupibox/internal/store"
)

// The overview is collected only while somebody looks at it and shared for a
// few seconds between requests.
const (
	networkStatusMaxAge = 3 * time.Second
	networkCheckMinGap  = 5 * time.Second
	networkCheckTimeout = 8 * time.Second
	// A result counts while it is this young and the addresses are unchanged.
	networkCheckFresh = 2 * time.Minute
	// Asking the agent for the certificate name costs a few systemctl calls.
	networkFQDNMaxAge = 5 * time.Minute
)

type networkCheck struct {
	DNS      bool      `json:"dns"`
	Internet bool      `json:"internet"`
	At       time.Time `json:"at"`
	network  string    // addresses at the time of the check
}

type networkStatusView struct {
	netstatus.Status
	Hostname string `json:"hostname"`
	FQDN     string `json:"fqdn,omitempty"`
	Backend  string `json:"backend,omitempty"`
	// Internet is what the box's own monitor last saw: online, offline or
	// unknown.
	Internet string        `json:"internet"`
	Check    *networkCheck `json:"check,omitempty"`
}

type networkStatusRuntime struct {
	mu     sync.Mutex // also lets concurrent requests share one collection
	view   networkStatusView
	until  time.Time
	fqdn   string
	fqdnAt time.Time
	checks sync.Mutex
	check  *networkCheck
	// test hooks
	sources netstatus.Sources
	resolve func(context.Context, string) error
	dial    func(context.Context, string) (net.Conn, error)
}

// runReadOnly runs one of the two commands the overview needs.
func runReadOnly(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func (a *API) networkSources() netstatus.Sources {
	src := a.netStatus.sources
	if src.Run == nil {
		src.Run = runReadOnly
	}
	if src.SSID == nil && a.Connectivity != nil {
		src.SSID = func(ctx context.Context, iface string) string {
			status, err := a.Connectivity.WiFiConnectionStatus(ctx, iface)
			if err != nil {
				return ""
			}
			return status.SSID
		}
	}
	if settings, _, err := a.currentBoxSettingsOrDefault(); err == nil {
		src.Profiles = map[string]string{}
		for ssid, profile := range settings.WiFi.Profiles {
			src.Profiles[ssid] = profile.Mode
		}
	}
	return src
}

func (a *API) internetName() string {
	switch a.internet.Load() {
	case internetOnline:
		return "online"
	case internetOffline:
		return "offline"
	}
	return "unknown"
}

func (a *API) collectNetworkStatus(ctx context.Context) networkStatusView {
	a.netStatus.mu.Lock()
	defer a.netStatus.mu.Unlock()
	if time.Now().Before(a.netStatus.until) {
		return a.netStatus.view
	}
	// Shared with the next requests, so a closed page must not cut it short.
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer stop()
	view := networkStatusView{Status: netstatus.Collect(ctx, a.networkSources())}
	view.Hostname, _ = os.Hostname()
	view.Backend, _, _ = detectNetworkBackend(ctx)
	// The name of the box's certificate is the only configured FQDN; no
	// lookup is made for it.
	if a.Connectivity != nil && time.Since(a.netStatus.fqdnAt) >= networkFQDNMaxAge {
		certificateCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if s, err := a.Connectivity.Certificate(certificateCtx, "certificate-status", nil, false); err == nil {
			a.netStatus.fqdn, a.netStatus.fqdnAt = s.FQDN, time.Now()
		}
	}
	view.FQDN = a.netStatus.fqdn
	a.netStatus.view, a.netStatus.until = view, time.Now().Add(networkStatusMaxAge)
	return view
}

// runNetworkCheck tests name resolution and reachability on request. One
// target that fails proves nothing: any answer counts. The address target
// tells a DNS fault from a missing uplink.
func (a *API) runNetworkCheck(ctx context.Context) networkCheck {
	a.netStatus.checks.Lock()
	defer a.netStatus.checks.Unlock()
	if last := a.netStatus.check; last != nil && time.Since(last.At) < networkCheckMinGap {
		return *last
	}
	ctx, cancel := context.WithTimeout(ctx, networkCheckTimeout)
	defer cancel()
	resolve, dial := a.netStatus.resolve, a.netStatus.dial
	if resolve == nil {
		resolve = func(ctx context.Context, name string) error {
			_, err := net.DefaultResolver.LookupHost(ctx, name)
			return err
		}
	}
	if dial == nil {
		dial = dialInternetTarget
	}
	targets := internetCheckTargets(a.spotifyUseAllowed())
	// Own targets replace all built-in ones, the direct address included.
	var own []string
	if a.Store != nil {
		own, _ = a.Store.LoadNetworkCheckTargets()
	}
	if len(own) > 0 {
		targets = own
	}
	var check networkCheck
	_, check.network = networkState()
	// Side by side: a resolver that never answers must not use up the time of
	// the connection test.
	resolved := make(chan bool, len(targets))
	for _, target := range targets {
		host, _, err := net.SplitHostPort(target)
		go func() {
			lookupCtx, lookupCancel := context.WithTimeout(ctx, internetCheckTimeout)
			defer lookupCancel()
			resolved <- err == nil && resolve(lookupCtx, host) == nil
		}()
	}
	// 1.1.1.1 is the address of one.one.one.one, which the box contacts anyway.
	direct := make(chan bool, 1)
	go func() { direct <- len(own) == 0 && probeInternet(ctx, []string{"1.1.1.1:443"}, dial) }()
	for range targets {
		check.DNS = <-resolved || check.DNS
	}
	check.Internet = <-direct || probeInternet(ctx, targets, dial)
	check.At = time.Now()
	a.netStatus.check = &check
	a.RequestInternetCheck()
	return check
}

// freshNetworkCheck is the last result while it still describes this network.
// The box decides: the browser's clock may differ from the box's.
func (a *API) freshNetworkCheck() *networkCheck {
	a.netStatus.checks.Lock()
	defer a.netStatus.checks.Unlock()
	last := a.netStatus.check
	if last == nil || time.Since(last.At) >= networkCheckFresh {
		return nil
	}
	if _, network := networkState(); network != last.network {
		return nil
	}
	return last
}

func (a *API) checkTargets(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		problem(w, 503, errors.New("persistent store unavailable"))
		return
	}
	var v struct {
		Targets []string `json:"targets"`
	}
	var err error
	if r.Method == http.MethodPut {
		if err := decode(w, r, &v); err != nil {
			problem(w, 400, err)
			return
		}
		if v.Targets, err = store.NormalizeCheckTargets(v.Targets); err != nil {
			problem(w, 400, errors.New("netstatus_targets_invalid"))
			return
		}
		if v.Targets, err = a.Store.SaveNetworkCheckTargets(v.Targets); err != nil {
			problem(w, 500, err)
			return
		}
		a.netStatus.checks.Lock()
		a.netStatus.check = nil // it describes other targets
		a.netStatus.checks.Unlock()
	} else if v.Targets, err = a.Store.LoadNetworkCheckTargets(); err != nil {
		problem(w, 500, err)
		return
	}
	jsonResponse(w, 200, v)
}

func (a *API) registerNetworkStatusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/network/check-targets", a.checkTargets)
	mux.HandleFunc("PUT /api/admin/network/check-targets", a.checkTargets)
	answer := func(w http.ResponseWriter, r *http.Request) {
		view := a.collectNetworkStatus(r.Context())
		view.Internet = a.internetName()
		view.Check = a.freshNetworkCheck()
		jsonResponse(w, 200, view)
	}
	mux.HandleFunc("GET /api/admin/network/status", answer)
	mux.HandleFunc("POST /api/admin/network/check", func(w http.ResponseWriter, r *http.Request) {
		a.runNetworkCheck(r.Context())
		answer(w, r)
	})
}
