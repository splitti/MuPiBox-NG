package server

import (
	"context"
	"github.com/coder/websocket"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"strings"
	"testing"
	"time"
)

func TestBrowserTerminalRequiresAdminPasswordAndSameOrigin(t *testing.T) {
	a, _ := newUpdateTestAPI(t)
	h := a.Handler()
	url := "/api/admin/system/terminal?expert=1"
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Origin", "http://example.com")
	req.Host = "example.com"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusConflict {
		t.Fatalf("unprotected terminal must fail closed: %d %s", res.Code, res.Body.String())
	}
	session := adminSessionForTest(t, h)
	run := func(origin, rawURL string, withCookie bool) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, rawURL, nil)
		r.Host = "box.local"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if withCookie {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	cases := []struct {
		label, origin, url string
		cookie             bool
		status             int
	}{
		{"not logged in", "http://box.local", url, false, 401},
		{"missing Origin", "", url, true, 403},
		{"foreign Origin", "http://evil.example", url, true, 403},
		{"cross-origin with same hostname but wrong scheme", "https://box.local", url, true, 403},
		{"without Advanced mode opt-in", "http://box.local", "/api/admin/system/terminal", true, 403},
		{"valid session and origin but server running as root", "http://box.local", url, true, 503},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			got := run(tc.origin, tc.url, tc.cookie)
			if got != tc.status {
				t.Errorf("got %d, want %d", got, tc.status)
			}
		})
	}
}
func TestBrowserTerminalOriginAndSizeChecks(t *testing.T) {
	for _, tc := range []struct {
		origin, host string
		want         bool
	}{
		{"http://box.local", "box.local", true},
		{"https://box.local", "box.local", false},
		{"http://box.local", "other.local", false},
		{"http://box.local.attacker.example", "box.local", false},
		{"", "box.local", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/admin/system/terminal", nil)
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if got := sameOriginBrowserTerminal(r); got != tc.want {
			t.Errorf("%s => %v want %v", tc.origin, got, tc.want)
		}
	}
	c, r := terminalSize(10000, -3)
	if c != 240 || r != 8 {
		t.Fatalf("terminal dimensions uncontrolled: %d x %d", c, r)
	}
}

// TestBrowserTerminalPTYRoundTrip is also run as user "mupibox" in the
// deployment preflight: only a nonroot service account can exercise the PTY.
func TestBrowserTerminalPTYRoundTrip(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run integration test as the mupibox Linux user")
	}
	current, err := user.Current()
	if err != nil || current.Username != "mupibox" {
		t.Skip("requires mupibox service user")
	}
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	cookie := adminSessionForTest(t, handler)
	host := httptest.NewServer(handler)
	defer host.Close()
	preflight, err := http.NewRequest(http.MethodGet, host.URL+"/api/admin/system/terminal/check?expert=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	preflight.AddCookie(cookie)
	checkResp, err := http.DefaultClient.Do(preflight)
	if err != nil {
		t.Fatal(err)
	}
	raw, readErr := io.ReadAll(checkResp.Body)
	checkResp.Body.Close()
	if readErr != nil || checkResp.StatusCode != http.StatusOK {
		t.Fatalf("terminal preflight: %d %s (%v)", checkResp.StatusCode, raw, readErr)
	}
	h := http.Header{}
	h.Set("Origin", host.URL)
	h.Add("Cookie", cookie.Name+"="+cookie.Value)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(host.URL, "http") + "/api/admin/system/terminal?expert=1"
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("PTY websocket handshake: %d %v", code, err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test finished")
	sent := []byte("printf '\nMUPIBOX_PTY_TEST_OK\n'; id -un\n")
	if err := conn.Write(ctx, websocket.MessageBinary, sent); err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for !strings.Contains(output.String(), "MUPIBOX_PTY_TEST_OK") || !strings.Contains(output.String(), "mupibox") {
		_, buf, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("terminal output %q: %v", output.String(), err)
		}
		output.Write(buf)
		if output.Len() > 16000 {
			t.Fatalf("excessive terminal output: %s", output.String())
		}
	}
	if !strings.Contains(output.String(), "mupibox") {
		t.Fatalf("shell not running as mupibox: %q", output.String())
	}
}

func TestBrowserTerminalStartsAtMeasuredGrid(t *testing.T) {
	cases := []struct {
		query      string
		cols, rows uint16
	}{
		{"", 80, 24}, {"?cols=165&rows=48", 165, 48},
		{"?cols=100000&rows=-9", 240, 8}, {"?cols=1&rows=999", 20, 90},
		{"?cols=abc&rows=none", 80, 24},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "http://localhost:8090/api/admin/system/terminal"+tc.query, nil)
		c, r := initialBrowserTerminalSize(req)
		if c != tc.cols || r != tc.rows {
			t.Errorf("query %q got %dx%d expected %dx%d", tc.query, c, r, tc.cols, tc.rows)
		}
	}
}
