package server

// The box's web port 80 is a plain TCP forwarder to the core
// (mupibox-web-port80.service), so every request from the network arrives from
// 127.0.0.1. Everything that trusts "local" requests would trust them too. The
// forwarder runs as a systemd dynamic user; the core recognises it by the owner
// of the other end of the connection and treats it as a network client.
// The unit of the forwarder stays unchanged, so an older release still works.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

// The user IDs systemd hands out for DynamicUser=yes.
const dynamicUserFirst, dynamicUserLast = 61184, 65519

// forwardedAddress stands for "somebody on the home network": not loopback,
// but private, so that pairing from the home network keeps working.
const forwardedAddress = "10.255.255.254"

// Replaced by tests.
var socketTables = []string{"/proc/net/tcp", "/proc/net/tcp6"}

type peerKey struct{}

type peerKind int

const (
	peerLocal peerKind = iota
	peerForwarded
	// peerUnknown is treated like a forwarded one, but only for one request.
	peerUnknown
)

// ForwardedConnContext looks once per connection who is on the other end. Use
// it as http.Server.ConnContext together with MarkForwarded.
func ForwardedConnContext(ctx context.Context, c net.Conn) context.Context {
	client, ok := c.RemoteAddr().(*net.TCPAddr)
	server, ok2 := c.LocalAddr().(*net.TCPAddr)
	if !ok || !ok2 || !client.IP.IsLoopback() {
		return ctx
	}
	return context.WithValue(ctx, peerKey{}, peerOf(client, server))
}

// MarkForwarded makes forwarded requests look like what they are.
func MarkForwarded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if kind, _ := r.Context().Value(peerKey{}).(peerKind); kind != peerLocal {
			_, port, _ := net.SplitHostPort(r.RemoteAddr)
			r.RemoteAddr = net.JoinHostPort(forwardedAddress, port)
			if kind == peerUnknown {
				// The next request is looked up again, so that a failed
				// lookup cannot lock the touch screen out for good.
				w.Header().Set("Connection", "close")
			}
		}
		next.ServeHTTP(w, r)
	})
}

const tcpEstablished = 1

var (
	// Replaced by tests.
	askKernel    = diagSocketOwner
	tableWarning sync.Once
)

// peerOf decides by the owner of the client end. When in doubt it is not local:
// a sender that has already closed its side is listed without its user.
func peerOf(client, server *net.TCPAddr) peerKind {
	state, uid, found, err := askKernel(client, server)
	if err != nil || !found {
		// A kernel without the socket interface answers like this too.
		state, uid, found = tableSocketOwner(client, server)
	}
	switch {
	case !found || state != tcpEstablished:
		return peerUnknown
	case uid >= dynamicUserFirst && uid <= dynamicUserLast:
		return peerForwarded
	}
	return peerLocal
}

// kernelAddress writes an address the way the socket tables do: every 32-bit
// word of it in the machine's byte order.
func kernelAddress(ip net.IP, port int) string {
	var b strings.Builder
	for i := 0; i+4 <= len(ip); i += 4 {
		fmt.Fprintf(&b, "%08X", binary.NativeEndian.Uint32(ip[i:i+4]))
	}
	fmt.Fprintf(&b, ":%04X", port)
	return b.String()
}

func tableSocketOwner(client, server *net.TCPAddr) (uint8, int, bool) {
	for _, path := range socketTables {
		from, to := client.IP.To4(), server.IP.To4()
		if strings.HasSuffix(path, "6") {
			from, to = client.IP.To16(), server.IP.To16()
		}
		if from == nil || to == nil {
			continue
		}
		local, remote := kernelAddress(from, client.Port), kernelAddress(to, server.Port)
		raw, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				tableWarning.Do(func() { log.Printf("local requests cannot be told apart from forwarded ones: %v", err) })
			}
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) > 7 && f[1] == local && f[2] == remote {
				state, err := strconv.ParseUint(f[3], 16, 8)
				uid, err2 := strconv.Atoi(f[7])
				return uint8(state), uid, err == nil && err2 == nil
			}
		}
	}
	return 0, 0, false
}
