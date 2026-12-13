package server

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestNotesLaunchDiagnosticResponse(t *testing.T) {
	w := httptest.NewRecorder()
	notesLaunchProblem(w, 403, "qt_approval_required", "Approval required")
	var result map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != 403 || result["code"] != "qt_approval_required" ||
		len(result) != 2 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected diagnostic: %d %#v", w.Code, result)
	}
}

func TestNotesLaunchRejectsRemoteAndBrowserRequests(t *testing.T) {
	for _, tc := range []struct{ addr, origin string }{
		{"192.0.2.1:1234", ""},
		{"127.0.0.1:1234", "https://example.invalid"},
	} {
		r := httptest.NewRequest("POST", "/api/plugin-apps/touch/official.mupi-lost-notes/qt-guest", nil)
		r.RemoteAddr = tc.addr
		r.Host = "127.0.0.1:8090"
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		(&API{}).serveNotesGuest(w, r, nil)
		var result map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if w.Code != 403 || result["code"] != "local_host_required" {
			t.Fatalf("untrusted request not rejected: %d %#v", w.Code, result)
		}
	}
}
