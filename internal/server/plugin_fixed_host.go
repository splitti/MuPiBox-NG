package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"time"
)

// fixedHostClient reaches only the named HTTPS hosts: no proxy, no redirect,
// no private address. The name is resolved once per dial and the checked
// address is dialed.
func fixedHostClient(timeout time.Duration, hosts ...string) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect denied") },
		Transport: &http.Transport{
			Proxy: nil, MaxIdleConns: 2, MaxIdleConnsPerHost: 1, IdleConnTimeout: 30 * time.Second,
			TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: timeout,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(address)
				if err != nil || port != "443" || !slices.Contains(hosts, host) {
					return nil, errors.New("host denied")
				}
				ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil {
					return nil, err
				}
				dialer := net.Dialer{Timeout: 2 * time.Second}
				for _, ip := range ips {
					if !ip.IP.IsGlobalUnicast() || ip.IP.IsPrivate() || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() {
						continue
					}
					conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
					if err == nil {
						return conn, nil
					}
				}
				return nil, errors.New("connection unavailable")
			},
		},
	}
}
