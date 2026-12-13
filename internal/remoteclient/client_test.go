package remoteclient

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestExecuteAllowsOnlyRemoteControlSurface(t *testing.T) {
	called := 0
	client := &Client{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})}

	allowed := client.execute(context.Background(), "control", rpcRequest{ID: "1", Method: "GET", Path: "/api/status"})
	if allowed.Status != 200 || called != 1 {
		t.Fatalf("allowed response=%#v called=%d", allowed, called)
	}

	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/now-playing"},
		{"GET", "/api/audio/output"},
		{"POST", "/api/transport"},
	} {
		response := client.execute(context.Background(), "control", rpcRequest{ID: tc.path, Method: tc.method, Path: tc.path})
		if response.Status != 200 {
			t.Fatalf("paired control cannot use %s %s: %+v", tc.method, tc.path, response)
		}
	}
	if called != 4 {
		t.Fatalf("expected all allowed requests to be forwarded, got %d", called)
	}
	denied := client.execute(context.Background(), "control", rpcRequest{ID: "2", Method: "GET", Path: "/api/admin/settings"})
	if denied.Status != http.StatusForbidden || called != 4 {
		t.Fatalf("admin route escaped whitelist: response=%#v called=%d", denied, called)
	}

	parentDenied := client.execute(context.Background(), "control", rpcRequest{ID: "3", Method: "GET", Path: "/api/parental-control/parent"})
	if parentDenied.Status != http.StatusForbidden || called != 4 {
		t.Fatalf("parent route escaped control scope: response=%#v called=%d", parentDenied, called)
	}

	parentAllowed := client.execute(context.Background(), "parent", rpcRequest{ID: "4", Method: "GET", Path: "/api/parental-control/parent"})
	if parentAllowed.Status != 200 || called != 5 {
		t.Fatalf("parent route not allowed with parent scope: response=%#v called=%d", parentAllowed, called)
	}
}

func TestParentProfileViewsRemoteScope(t *testing.T) {
	for _, route := range []struct{ method, path string }{{"GET", "/api/app/parent/profiles"}, {"POST", "/api/app/parent/profile"}, {"POST", "/api/app/parent/policy"}} {
		if remoteAllowed("control", route.method, route.path) || !remoteAllowed("parent", route.method, route.path) {
			t.Fatal(route)
		}
	}
	if remoteAllowed("parent", "POST", "/api/app/parent/profiles") || remoteAllowed("parent", "GET", "/api/admin/parental/profiles") {
		t.Fatal("unexpected broader permission")
	}
}
