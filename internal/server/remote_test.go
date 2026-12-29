//go:build linux

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

func TestRemoteSettingsEndpoint(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	a.remote.sysDir, a.remote.devDir = t.TempDir(), t.TempDir()
	mux := http.NewServeMux()
	a.registerRemoteRoutes(mux)
	t.Cleanup(func() {
		if l := a.remoteListener(); l != nil {
			l.Close()
		}
	})
	call := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
		return w
	}
	for _, bad := range []string{
		`{"address":"/dev/input/event0"}`,
		`{"address":"02:11:22:33:44:55","keys":{"164":"poweroff"}}`,
		`{"address":"02:11:22:33:44:55","keys":{"x":"next"}}`,
	} {
		if w := call("PUT", "/api/admin/remote", bad); w.Code != 400 {
			t.Fatal(bad, w.Code)
		}
	}
	if w := call("POST", "/api/admin/remote/learn", `{}`); w.Code != 409 {
		t.Fatal("learn without remote:", w.Code)
	}
	w := call("PUT", "/api/admin/remote", `{"address":"02:11:22:33:44:55","name":"R","keys":{"164":"play_pause","115":"none","28":"next"}}`)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	saved, err := db.LoadRemoteSettings()
	if err != nil {
		t.Fatal(err)
	}
	// The default is not stored as an override.
	if len(saved.Keys) != 2 || saved.Keys["115"] != "none" || saved.Keys["28"] != "next" {
		t.Fatal(saved.Keys)
	}
	if k := remoteKeys(saved.Keys); k["164"] != "play_pause" || k["115"] != "none" || remoteDefaultKeys["115"] != "volume_up" {
		t.Fatal(k)
	}
	if a.remoteListener() == nil {
		t.Fatal("not started")
	}
	if w := call("PUT", "/api/admin/remote", `{"address":""}`); w.Code != 200 || a.remoteListener() != nil {
		t.Fatal("not stopped", w.Code)
	}
}

func TestRemoteAndRFIDReaderAreNeverTheSameDevice(t *testing.T) {
	sys := t.TempDir()
	uniq := filepath.Join(sys, "event4", "device", "uniq")
	if err := os.MkdirAll(filepath.Dir(uniq), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uniq, []byte("02:11:22:33:44:55\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &API{}
	a.remote.sysDir = sys
	if !a.inputOwnedBy("02:11:22:33:44:55", "/dev/input/event4") || a.inputOwnedBy("02:11:22:33:44:55", "/dev/input/event5") || a.inputOwnedBy("", "/dev/input/event4") {
		t.Fatal("ownership wrong")
	}
}

func TestRemoteButton(t *testing.T) {
	for _, c := range []struct {
		name         string
		repeat, runs bool
	}{
		{"play_pause", false, true}, {"play_pause", true, false}, {"next", true, false},
		{"volume_up", true, true}, {"volume_down", true, true}, {"output_switch", false, true},
		{"none", false, false}, {"", false, false}, {"poweroff", false, false}, {"play", false, false},
		{"restart", false, true}, {"shuffle", true, false}, {"show_address", false, true},
	} {
		if remoteRuns(c.name, c.repeat) != c.runs {
			t.Fatal(c)
		}
	}
}

// A remote is no audio device: the wait ends without an error, also when the
// deadline cuts off the last query.
type slowBluetooth struct{}

func (slowBluetooth) LookPath(name string) (string, error) { return name, nil }

func (slowBluetooth) Run(ctx context.Context, _, _ string, _ ...string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestBluetoothWaitCutOffIsNoFailure(t *testing.T) {
	a := &API{Connectivity: &connectivity.Manager{Runner: slowBluetooth{}}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if ready, err := a.waitBluetoothAudioReady(ctx, "02:11:22:33:44:55"); ready || err != nil {
		t.Fatal(ready, err)
	}
}
