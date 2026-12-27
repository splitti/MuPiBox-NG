package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// privateHostSuffixes are DNS suffixes that are not delegated in public DNS
// (mDNS, RFC 8375, ICANN .internal, common router search domains), so a
// website cannot own a name under them. fritz.box is owned by the router
// vendor and is the default LAN domain of FRITZ!Box routers.
var privateHostSuffixes = []string{
	".localhost", ".local", ".home.arpa", ".internal", ".lan", ".home", ".localdomain", ".fritz.box",
}

// localRequestHost reports whether the Host header names the box the way a
// LAN client does: an IP literal, a single-label name or a private suffix.
// An empty Host (HTTP/1.0 without Host) never comes from a browser.
func localRequestHost(hostHeader string) bool {
	if hostHeader == "" {
		return true
	}
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range privateHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// RejectForeignHosts guards the HTTP and HTTPS LAN listeners against DNS
// rebinding. After rebinding, a website's own (public) hostname resolves to
// the box, so its scripts pass the Origin==Host check and can read every
// unauthenticated response -- including all of /api/admin/* while no Admin
// password is configured. Browsers always send the name they resolved as
// Host, so refusing public names stops that without affecting LAN clients.
func RejectForeignHosts(next http.Handler, additional ...string) http.Handler {
	return RejectForeignHostsExcept(next, nil, additional...)
}

// RejectForeignHostsExcept also accepts names proven while running: the owner
// showed control over the name of a public certificate to its issuer.
func RejectForeignHostsExcept(next http.Handler, proven func(string) bool, additional ...string) http.Handler {
	// Names have already been validated at startup. Exact matches only; never
	// consult DNS or use a client-supplied suffix as an allowlist entry.
	allowed := make(map[string]bool, len(additional))
	for _, name := range additional {
		allowed[name] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if !localRequestHost(r.Host) {
			if !allowed[host] && (proven == nil || !proven(host)) {
				problem(w, http.StatusMisdirectedRequest, errors.New("host name not allowed; open the box by its IP address, <hostname>.local or an explicitly configured hostname"))
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), acceptedHost{}, host))
		}
		next.ServeHTTP(w, r)
	})
}

type acceptedHost struct{}

// webSocketHost is the authority for connect-src: the host of the request if
// it is local or was accepted by name above, never an unknown one.
func webSocketHost(r *http.Request) string {
	if localRequestHost(r.Host) {
		return r.Host
	}
	host, ok := r.Context().Value(acceptedHost{}).(string)
	if !ok {
		return "localhost"
	}
	// Rebuilt from checked parts, because it ends up in a header.
	if _, port, err := net.SplitHostPort(r.Host); err == nil {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return "localhost"
		}
		host = net.JoinHostPort(host, strconv.FormatUint(n, 10))
	}
	return host
}
