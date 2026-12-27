package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGuestSessionsEndOnRequest(t *testing.T) {
	a := &API{}
	id := strings.Repeat("ab", 16)
	send := func(body, origin string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/plugin-apps/touch/guests/close", strings.NewReader(body))
		r.Host, r.RemoteAddr = "127.0.0.1:8090", "127.0.0.1:40000"
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.serveGuestClose(w, r)
		return w.Code
	}
	ctx, end, ok := a.guests.begin(context.Background(), id)
	if !ok {
		t.Fatal("not started")
	}
	if _, _, again := a.guests.begin(context.Background(), id); again {
		t.Fatal("same name twice")
	}
	if code := send(`{"socket":"`+id+`"}`, "http://127.0.0.1:8090"); code != http.StatusForbidden || ctx.Err() != nil {
		t.Fatalf("a web page ended the guest: %d", code)
	}
	if code := send(`{"socket":"../x"}`, ""); code != http.StatusBadRequest {
		t.Fatalf("name: %d", code)
	}
	if code := send(`{"socket":"`+strings.Repeat("cd", 16)+`"}`, ""); code != http.StatusNoContent || ctx.Err() != nil {
		t.Fatalf("other guest: %d", code)
	}
	if code := send(`{"socket":"`+id+`"}`, ""); code != http.StatusNoContent || ctx.Err() == nil {
		t.Fatalf("still running: %d", code)
	}
	end()
	if len(a.guests.open) != 0 {
		t.Fatal("session kept")
	}
	// Closed before its own request arrived.
	if _, _, late := a.guests.begin(context.Background(), id); late {
		t.Fatal("closed session started")
	}
}
