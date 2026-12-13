package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNativePowerCapability(t *testing.T) {
	const token = "000000000000000000000000000000000001"
	file := filepath.Join(t.TempDir(), "display-power.txt")
	if err := os.WriteFile(file, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, path, peer, host, origin, fetch, key string
		remote, ok                                         bool
	}{
		{"native", "POST", "/api/admin/system/power", "127.0.0.1:51000", "127.0.0.1:8090", "", "", token, false, true},
		{"LAN", "POST", "/api/admin/system/power", "192.0.2.1:4300", "127.0.0.1:8090", "", "", token, false, false},
		{"proxy host", "POST", "/api/admin/system/power", "127.0.0.1:51000", "box.local", "", "", token, false, false},
		{"browser origin", "POST", "/api/admin/system/power", "127.0.0.1:51000", "127.0.0.1:8090", "http://127.0.0.1:8090", "", token, false, false},
		{"browser fetch", "POST", "/api/admin/system/power", "127.0.0.1:51000", "127.0.0.1:8090", "", "same-origin", token, false, false},
		{"remote", "POST", "/api/admin/system/power", "127.0.0.1:51000", "127.0.0.1:8090", "", "", token, true, false},
		{"no key", "POST", "/api/admin/system/power", "127.0.0.1:51000", "127.0.0.1:8090", "", "", "", false, false},
		{"wrong key", "POST", "/api/admin/system/power", "127.0.0.1:51000", "127.0.0.1:8090", "", "", token[:35] + "0", false, false},
		{"other route", "POST", "/api/admin/settings", "127.0.0.1:51000", "127.0.0.1:8090", "", "", token, false, false},
		{"other method", "GET", "/api/admin/system/power", "127.0.0.1:51000", "127.0.0.1:8090", "", "", token, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.RemoteAddr = tc.peer
			r.Host = tc.host
			r.Header.Set("X-MuPiBox-Display-Power", tc.key)
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Sec-Fetch-Site", tc.fetch)
			if tc.remote {
				r = r.WithContext(WithRemoteAppScope(r.Context(), "player"))
			}
			if got := displayPowerAuthorized(r, file); got != tc.ok {
				t.Fatalf("authorized=%v, want %v", got, tc.ok)
			}
		})
	}
}
