package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"

	"mupibox/internal/wireguard"
)

const wireGuardPath = "/api/admin/network/wireguard"

func secureWireGuardRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host := r.Host
	if h, _, e := net.SplitHostPort(host); e == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return requestIsLoopback(r) && (strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback()))
}
func (a *API) authorizeWireGuard(w http.ResponseWriter, r *http.Request, mutating bool) bool {
	return a.authorizeSecret(w, r, mutating, "WireGuard")
}

// authorizeSecret guards settings that carry credentials of other services.
func (a *API) authorizeSecret(w http.ResponseWriter, r *http.Request, mutating bool, what string) bool {
	if !a.requireAdminProtected(w, r) {
		return false
	}
	if !a.adminAuthenticated(r) {
		problem(w, 401, errors.New("admin authentication required"))
		return false
	}
	if mutating && !secureWireGuardRequest(r) {
		problem(w, 403, errors.New("use the HTTPS Admin or a local SSH tunnel for "+what+" changes"))
		return false
	}
	return true
}
func (a *API) wireGuardTargets() []string {
	if a.Store == nil {
		return nil
	}
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, mount := range mounts {
		if !mount.Enabled {
			continue
		}
		host := mount.Server
		if mount.Protocol == "webdav" {
			if u, e := url.Parse(mount.URL); e == nil {
				host = u.Hostname()
			}
		}
		if ip, e := netip.ParseAddr(strings.Trim(host, "[]")); e == nil {
			seen[ip.Unmap().String()] = true
		}
	}
	result := make([]string, 0, len(seen))
	for ip := range seen {
		result = append(result, ip)
	}
	sort.Strings(result)
	return result
}
func (a *API) wireGuardOperation(w http.ResponseWriter, r *http.Request, action string, settings *wireguard.Settings, index *int) {
	if a.Connectivity == nil {
		problem(w, 503, errors.New("system agent unavailable"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	status, err := a.Connectivity.WireGuard(ctx, action, settings, index)
	if err != nil {
		problem(w, 400, err)
		return
	}
	jsonResponse(w, 200, struct {
		wireguard.Status
		SuggestedTargets []string `json:"suggested_targets"`
	}{status, a.wireGuardTargets()})
}

// Import and settings never return private keys. The agent owns persistent state.
func (a *API) registerWireGuardValidationRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST "+wireGuardPath+"/validate", func(w http.ResponseWriter, r *http.Request) {
		if !a.authorizeWireGuard(w, r, true) {
			return
		}
		var req struct {
			Config string `json:"config"`
		}
		if decode(w, r, &req) != nil {
			problem(w, 400, errors.New("invalid WireGuard validation request"))
			return
		}
		c, err := wireguard.Parse(req.Config)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"valid": true, "applied": false, "metadata": c.Metadata()})
	})
	mux.HandleFunc("GET "+wireGuardPath, func(w http.ResponseWriter, r *http.Request) {
		if !a.authorizeWireGuard(w, r, false) {
			return
		}
		a.wireGuardOperation(w, r, "wireguard-status", nil, nil)
	})
	mux.HandleFunc("PUT "+wireGuardPath, func(w http.ResponseWriter, r *http.Request) {
		if !a.authorizeWireGuard(w, r, true) {
			return
		}
		var req wireguard.Settings
		if decode(w, r, &req) != nil {
			problem(w, 400, errors.New("invalid WireGuard settings request"))
			return
		}
		a.wireGuardOperation(w, r, "wireguard-update", &req, nil)
	})
	mux.HandleFunc("DELETE "+wireGuardPath, func(w http.ResponseWriter, r *http.Request) {
		if !a.authorizeWireGuard(w, r, true) {
			return
		}
		a.wireGuardOperation(w, r, "wireguard-forget", nil, nil)
	})
	mux.HandleFunc("POST "+wireGuardPath+"/home", func(w http.ResponseWriter, r *http.Request) {
		if !a.authorizeWireGuard(w, r, true) {
			return
		}
		a.wireGuardOperation(w, r, "wireguard-trust", nil, nil)
	})
	mux.HandleFunc("DELETE "+wireGuardPath+"/home", func(w http.ResponseWriter, r *http.Request) {
		if !a.authorizeWireGuard(w, r, true) {
			return
		}
		var req struct {
			Index *int `json:"index"`
		}
		if decode(w, r, &req) != nil || req.Index == nil || *req.Index < 0 {
			problem(w, 400, errors.New("invalid trusted network index"))
			return
		}
		a.wireGuardOperation(w, r, "wireguard-untrust", nil, req.Index)
	})
}

// Only the verified connection boolean is public; no peer, address, traffic
// counters or network fingerprints are added to the player status payload.
func (a *API) wireGuardConnected() bool {
	if a.Connectivity == nil {
		return false
	}
	if _, err := net.InterfaceByName("mupiwg0"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	status, err := a.Connectivity.WireGuard(ctx, "wireguard-status", nil, nil)
	return err == nil && status.State == "connected"
}
