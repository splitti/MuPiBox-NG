package server

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Both ways of asking find the real owner of a real connection.
func TestSocketOwnerOfOwnConnection(t *testing.T) {
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			t.Log("skipped", address, err)
			continue
		}
		defer listener.Close()
		client, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		conn, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		from, to := conn.RemoteAddr().(*net.TCPAddr), conn.LocalAddr().(*net.TCPAddr)
		state, uid, found, err := diagSocketOwner(from, to)
		if err != nil || !found || uid != os.Getuid() || state != tcpEstablished {
			t.Fatal("kernel", address, state, uid, found, err)
		}
		if state, uid, found := tableSocketOwner(from, to); !found || uid != os.Getuid() || state != tcpEstablished {
			t.Fatal("table", address, state, uid, found)
		}
		client.Close()
		time.Sleep(50 * time.Millisecond)
		if peerOf(from, to) != peerUnknown {
			t.Fatal("a sender that has closed counts as known", address)
		}
	}
}

// A connection held by a dynamic user is a request from the network, one of the
// box's own users is local.
func TestForwardedRequestsAreNotLocal(t *testing.T) {
	old, ask := socketTables, askKernel
	defer func() { socketTables, askKernel = old, ask }()
	// The table stands in for the kernel here.
	askKernel = func(*net.TCPAddr, *net.TCPAddr) (uint8, int, bool, error) {
		return 0, 0, false, errors.New("not available")
	}
	for _, tc := range []struct {
		uid     int
		state   string
		local   bool
		missing bool
	}{
		{uid: 998, state: "01", local: true},
		{uid: 0, state: "01", local: true},
		{uid: 62000, state: "01"},
		// A sender that closed at once, and one that is not listed at all.
		{uid: 0, state: "06"},
		{uid: 998, state: "01", missing: true},
	} {
		table := filepath.Join(t.TempDir(), "tcp")
		socketTables = []string{table}
		var local bool
		server := httptest.NewUnstartedServer(MarkForwarded(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			local = requestIsLoopback(r)
		})))
		port := server.Listener.Addr().(*net.TCPAddr).Port
		server.Config.ConnContext = ForwardedConnContext
		// The kernel accepts before the server runs, so the table can be
		// written before anybody reads it.
		conn, err := net.Dial("tcp", server.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		from := conn.LocalAddr().(*net.TCPAddr)
		line := fmt.Sprintf("  0: %s %s %s 00000000:00000000 00:00000000 00000000 %d 0 1\n",
			kernelAddress(from.IP.To4(), from.Port), kernelAddress(net.IPv4(127, 0, 0, 1).To4(), port), tc.state, tc.uid)
		if tc.missing {
			line = ""
		}
		// Written before the server can look: it does so after accepting, and
		// the request below is what makes it serve.
		if err := os.WriteFile(table, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		server.Start()
		client := &http.Client{Transport: &http.Transport{Dial: func(string, string) (net.Conn, error) { return conn, nil }}}
		response, err := client.Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
		server.Close()
		if unknown := tc.missing || tc.state != "01"; response.Close != unknown {
			t.Fatal(tc, "connection closed =", response.Close)
		}
		if local != tc.local {
			t.Fatal(tc, "local =", local)
		}
	}
}
