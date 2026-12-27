package server

import (
	"context"
	"errors"
	"mupibox/internal/store"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNetworkCheckTellsDNSFromInternet(t *testing.T) {
	down := errors.New("down")
	connect := func(reachable ...string) func(context.Context, string) (net.Conn, error) {
		return func(_ context.Context, target string) (net.Conn, error) {
			for _, r := range reachable {
				if r == target {
					a, b := net.Pipe()
					_ = b.Close()
					return a, nil
				}
			}
			return nil, down
		}
	}
	for _, c := range []struct {
		name           string
		resolves       string
		reachable      []string
		dns, reachedIt bool
	}{
		{"all good", "one.one.one.one", []string{"1.1.1.1:443"}, true, true},
		{"broken DNS is not an outage", "", []string{"1.1.1.1:443"}, false, true},
		{"one target fails", "one.one.one.one", []string{"one.one.one.one:443"}, true, true},
		{"no uplink", "", nil, false, false},
	} {
		a := &API{}
		a.netStatus.dial = connect(c.reachable...)
		a.netStatus.resolve = func(_ context.Context, name string) error {
			if name == c.resolves {
				return nil
			}
			return down
		}
		if got := a.runNetworkCheck(context.Background()); got.DNS != c.dns || got.Internet != c.reachedIt {
			t.Fatal(c.name, got)
		}
		// Repeated presses within the gap send nothing again.
		a.netStatus.dial = func(context.Context, string) (net.Conn, error) { t.Fatal("dialled again"); return nil, down }
		a.runNetworkCheck(context.Background())
	}
}

func TestNetworkCheckWithHangingDNSAndChangedNetwork(t *testing.T) {
	old := networkState
	defer func() { networkState = old }()
	network := "eth0=192.0.2.10/24"
	networkState = func() (bool, string) { return true, network }
	a := &API{}
	a.netStatus.resolve = func(ctx context.Context, _ string) error { <-ctx.Done(); return ctx.Err() }
	a.netStatus.dial = func(context.Context, string) (net.Conn, error) {
		x, y := net.Pipe()
		_ = y.Close()
		return x, nil
	}
	start := time.Now()
	if got := a.runNetworkCheck(context.Background()); got.DNS || !got.Internet {
		t.Fatal(got)
	}
	if time.Since(start) > internetCheckTimeout+time.Second {
		t.Fatal("lookups ran one after the other")
	}
	if a.freshNetworkCheck() == nil {
		t.Fatal("result missing")
	}
	network = ""
	if a.freshNetworkCheck() != nil {
		t.Fatal("result survived the pulled cable")
	}
	network = "eth0=192.0.2.10/24"
	a.netStatus.check.At = time.Now().Add(-networkCheckFresh)
	if a.freshNetworkCheck() != nil {
		t.Fatal("old result still shown")
	}
}

func TestNetworkCheckWithOwnTargets(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	var mu sync.Mutex
	var dialled []string
	a.netStatus.resolve = func(context.Context, string) error { return nil }
	a.netStatus.dial = func(_ context.Context, address string) (net.Conn, error) {
		mu.Lock()
		dialled = append(dialled, address)
		mu.Unlock()
		return nil, errors.New("closed")
	}
	mux := http.NewServeMux()
	a.registerNetworkStatusRoutes(mux)
	put := func(body string) int {
		r := httptest.NewRequest(http.MethodPut, "/api/admin/network/check-targets", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if code := put(`{"targets":["192.0.2.1"]}`); code != 400 {
		t.Fatal(code)
	}
	if code := put(`{"targets":["check.example"]}`); code != 200 {
		t.Fatal(code)
	}
	if got := a.runNetworkCheck(context.Background()); !got.DNS || got.Internet {
		t.Fatal(got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(dialled, []string{"check.example:443"}) {
		t.Fatal("other targets were contacted:", dialled)
	}
}
