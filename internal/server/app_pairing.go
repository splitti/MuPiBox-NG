package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mupibox/internal/remoteconfig"
	"mupibox/internal/remotecrypto"
	"mupibox/internal/store"
)

const trustedMuPiBoxAppOrigin = "https://app.mupibox.de"

type appPairingChallenge struct {
	Code      string
	Scope     string
	ExpiresAt time.Time
	Attempts  int
}

func ipWithinNetworks(ip net.IP, networks []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, network := range networks {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func localInterfaceNetworks() []*net.IPNet {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var networks []*net.IPNet
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			_, network, err := net.ParseCIDR(address.String())
			if err == nil {
				networks = append(networks, network)
			}
		}
	}
	return networks
}

func requestIsLocalNetwork(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.Trim(r.RemoteAddr, "[]")
	}
	// A scoped IPv6 address can include "%eth0"; ParseIP expects the
	// address itself without the zone identifier.
	if zone := strings.LastIndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	// RFC1918 alone is insufficient for modern home networks: SLAAC commonly
	// gives both the box and the browser/app globally scoped IPv6 addresses
	// on the same /64. Treat a peer on one of this host's directly connected
	// interface subnets as local as well.
	return ipWithinNetworks(ip, localInterfaceNetworks())
}

func trustedAppRequest(r *http.Request) bool {
	return r.Header.Get("Origin") == trustedMuPiBoxAppOrigin
}

func embeddedLocalAppRequest(r *http.Request) bool {
	if !requestIsLocalNetwork(r) {
		return false
	}
	referer := strings.TrimSpace(r.Referer())
	if referer == "" {
		return false
	}
	u, err := url.Parse(referer)
	if err != nil || !strings.HasPrefix(u.Path, "/app/") {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return u.Scheme == scheme && strings.EqualFold(u.Host, r.Host)
}

func appClientRequest(r *http.Request) bool {
	return trustedAppRequest(r) || embeddedLocalAppRequest(r)
}

// requestIsLocalAdmin identifies requests that are allowed to perform
// browser-admin-only pairing operations. A protected Admin UI session is
// authoritative even when the peer address is not classified as RFC1918
// (for example a same-LAN global IPv6 address or a trusted VPN path).
// Without an Admin password/session we retain the stricter local-network
// requirement so an unprotected box does not expose pairing management to
// arbitrary remote callers. The companion app origin is always excluded;
// it must use /api/app/pair with the short-lived code instead.
func (a *API) requestIsLocalAdmin(r *http.Request) bool {
	if appClientRequest(r) {
		return false
	}
	return requestIsLocalNetwork(r) || a.adminAuthenticated(r)
}

func setTrustedAppCORS(w http.ResponseWriter, r *http.Request) bool {
	if !trustedAppRequest(r) {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", trustedMuPiBoxAppOrigin)
	w.Header().Add("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	// Chromium's Private/Local Network Access preflight uses this response
	// header when an HTTPS app talks directly to an HTTP service in the LAN.
	if strings.EqualFold(r.Header.Get("Access-Control-Request-Private-Network"), "true") {
		w.Header().Set("Access-Control-Allow-Private-Network", "true")
		w.Header().Add("Vary", "Access-Control-Request-Private-Network")
	}
	return true
}

func bearerToken(r *http.Request) string {
	value := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(value) < 8 || !strings.EqualFold(value[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(value[7:])
}

func (a *API) appBearerScope(r *http.Request) (string, bool) {
	if scope, ok := remoteAppScope(r.Context()); ok {
		return scope, true
	}
	if a.Store == nil {
		return "", false
	}
	scope, ok, err := a.Store.AuthenticateAppTokenScope(bearerToken(r))
	return scope, err == nil && ok
}

func (a *API) appBearerAuthenticated(r *http.Request) bool {
	_, ok := a.appBearerScope(r)
	return ok
}

func (a *API) appBearerHasScope(r *http.Request, required string) bool {
	scope, ok := a.appBearerScope(r)
	if !ok {
		return false
	}
	required = store.NormalizeAppPairingScope(required)
	if required == "parent" {
		return scope == "parent"
	}
	return scope == "control" || scope == "parent"
}

func randomPairingCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()+100000), nil
}

func randomAppToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (a *API) issueAppPairingCode(scope string) (appPairingChallenge, error) {
	a.smartCaptureEpoch.Add(1)
	code, err := randomPairingCode()
	if err != nil {
		return appPairingChallenge{}, err
	}
	challenge := appPairingChallenge{Code: code, Scope: store.NormalizeAppPairingScope(scope), ExpiresAt: time.Now().Add(3 * time.Minute)}
	a.appPairingMu.Lock()
	a.appPairingChallenge = challenge
	a.appPairingMu.Unlock()
	return challenge, nil
}

func (a *API) consumeAppPairingCode(code string) (appPairingChallenge, bool) {
	code = strings.TrimSpace(code)
	a.appPairingMu.Lock()
	defer a.appPairingMu.Unlock()
	challenge := a.appPairingChallenge
	if challenge.Code == "" || time.Now().After(challenge.ExpiresAt) {
		a.appPairingChallenge = appPairingChallenge{}
		return appPairingChallenge{}, false
	}
	if len(code) == len(challenge.Code) &&
		subtle.ConstantTimeCompare([]byte(code), []byte(challenge.Code)) == 1 {
		a.appPairingChallenge = appPairingChallenge{}
		return challenge, true
	}
	challenge.Attempts++
	if challenge.Attempts >= 10 {
		a.appPairingChallenge = appPairingChallenge{}
	} else {
		a.appPairingChallenge = challenge
	}
	return appPairingChallenge{}, false
}

func (a *API) appInfoResponse(r *http.Request, includeStatus bool) (map[string]any, error) {
	if a.Store == nil {
		return nil, fmt.Errorf("persistent store unavailable")
	}
	boxID, err := a.Store.GetOrCreateBoxID()
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	iconRevision := a.appIconRevision()
	ttsEnabled := false
	if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
		ttsEnabled = settings.TTS.Enabled
	}
	result := map[string]any{
		"api_version":       1,
		"box_id":            boxID,
		"hostname":          hostname,
		"version":           a.Version,
		"tts_enabled":       ttsEnabled,
		"app_icon_custom":   iconRevision != "",
		"app_icon_revision": iconRevision,
	}
	if scope, ok := a.appBearerScope(r); ok {
		result["pairing_scope"] = scope
	}
	if !includeStatus {
		return result, nil
	}

	system := a.currentSystemStatus()
	wifi := map[string]any{
		"connected":       system.WiFi.Connected,
		"interface":       system.WiFi.Interface,
		"signal_dbm":      system.WiFi.SignalDBM,
		"quality_percent": system.WiFi.QualityPercent,
	}
	result["wifi"] = wifi

	hat := a.MuPiHATStatus(r.Context())
	result["mupihat"] = map[string]any{
		"enabled":            hat.Enabled,
		"hardware_available": hat.HardwareAvailable,
		"battery_present":    hat.BatteryPresent,
		"battery_percent":    hat.BatteryPercent,
		"charging":           hat.Charging,
		"external_power":     hat.ExternalPower,
	}
	return result, nil
}

func (a *API) registerAppPairingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/app/info", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLocalNetwork(r) {
			problem(w, http.StatusForbidden, fmt.Errorf("local network access required"))
			return
		}
		info, err := a.appInfoResponse(r, a.appBearerAuthenticated(r))
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, info)
	})

	mux.HandleFunc("POST /api/admin/app/pairing-code", func(w http.ResponseWriter, r *http.Request) {
		if !a.requestIsLocalAdmin(r) {
			problem(w, http.StatusForbidden, fmt.Errorf("pairing code can only be created from the Admin UI"))
			return
		}
		scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
		if scope == "" {
			scope = "control"
		}
		if scope != "control" && scope != "parent" {
			problem(w, http.StatusBadRequest, fmt.Errorf("unsupported app pairing scope %q", scope))
			return
		}
		if scope == "parent" && !a.requireAdminProtected(w, r) {
			return
		}
		challenge, err := a.issueAppPairingCode(scope)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"code":       challenge.Code,
			"scope":      challenge.Scope,
			"expires_at": challenge.ExpiresAt.UTC().Format(time.RFC3339),
		})
	})

	mux.HandleFunc("POST /api/app/pair", func(w http.ResponseWriter, r *http.Request) {
		if !appClientRequest(r) || !requestIsLocalNetwork(r) {
			problem(w, http.StatusForbidden, fmt.Errorf("pairing requires the MuPiBox app and a private, link-local or directly connected network (including routed private VLANs/VPNs)"))
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, fmt.Errorf("persistent store unavailable"))
			return
		}
		var request struct {
			Code string `json:"code"`
			Name string `json:"name"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		challenge, valid := a.consumeAppPairingCode(request.Code)
		if !valid {
			problem(w, http.StatusUnauthorized, fmt.Errorf("pairing code is invalid or expired"))
			return
		}
		token, err := randomAppToken()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		remoteChannel, remoteKey := "", ""
		if settings, ok, loadErr := a.Store.LoadBoxSettings(); loadErr == nil && ok && settings.RemoteAccess.Enabled {
			remotePairings, listErr := a.Store.ListRemoteAppPairings()
			if listErr != nil {
				problem(w, http.StatusInternalServerError, listErr)
				return
			}
			if len(remotePairings) >= 16 {
				problem(w, http.StatusConflict, fmt.Errorf("remote access supports at most 16 paired apps; revoke an old pairing first"))
				return
			}
			remoteChannel, err = remotecrypto.RandomToken(remotecrypto.SecretBytes)
			if err == nil {
				remoteKey, err = remotecrypto.RandomToken(remotecrypto.SecretBytes)
			}
			if err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
		}
		pairing, err := a.Store.CreateScopedAppPairingWithRemote(request.Name, token, challenge.Scope, remoteChannel, remoteKey)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		info, err := a.appInfoResponse(r, true)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		info["token"] = token
		info["pairing"] = pairing
		if remoteChannel != "" && remoteKey != "" {
			info["remote"] = map[string]any{
				"enabled":   true,
				"protocol":  2,
				"channel":   remoteChannel,
				"key":       remoteKey,
				"relay_url": remoteconfig.RelayURL(),
			}
		}
		jsonResponse(w, http.StatusCreated, info)
	})

	mux.HandleFunc("GET /api/admin/app/pairings", func(w http.ResponseWriter, r *http.Request) {
		if !a.requestIsLocalAdmin(r) {
			problem(w, http.StatusForbidden, fmt.Errorf("pairings are only managed from the Admin UI"))
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, fmt.Errorf("persistent store unavailable"))
			return
		}
		pairings, err := a.Store.ListAppPairings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"pairings": pairings})
	})

	mux.HandleFunc("PUT /api/admin/app/pairings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requestIsLocalAdmin(r) {
			problem(w, http.StatusForbidden, fmt.Errorf("pairings are only managed from the Admin UI"))
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, fmt.Errorf("persistent store unavailable"))
			return
		}
		var request struct {
			Name string `json:"name"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		pairing, updated, err := a.Store.UpdateAppPairingName(r.PathValue("id"), request.Name)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !updated {
			problem(w, http.StatusNotFound, fmt.Errorf("pairing not found"))
			return
		}
		jsonResponse(w, http.StatusOK, pairing)
	})

	mux.HandleFunc("DELETE /api/admin/app/pairings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requestIsLocalAdmin(r) {
			problem(w, http.StatusForbidden, fmt.Errorf("pairings are only managed from the Admin UI"))
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, fmt.Errorf("persistent store unavailable"))
			return
		}
		deleted, err := a.Store.DeleteAppPairing(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !deleted {
			problem(w, http.StatusNotFound, fmt.Errorf("pairing not found"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
