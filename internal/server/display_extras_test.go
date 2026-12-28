package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestDisplayExtras(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	a := &API{Store: db}
	// Nothing stored: the behaviour from before.
	if a.displayExtras() != (store.DisplayExtras{}) {
		t.Fatal(a.displayExtras())
	}
	mux := http.NewServeMux()
	a.registerDisplayExtrasRoutes(mux)
	put := func(body string) int {
		req := httptest.NewRequest("PUT", "/api/admin/display-extras", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	if code := put(`{"limit_title":"  Schluss\nfür heute ","lock_qr":true}`); code != 200 {
		t.Fatal(code)
	}
	if v := a.displayExtras(); v.LimitTitle != "Schluss für heute" || !v.LockQR {
		t.Fatalf("%+v", v)
	}
	if code := put(`{"quiet_title":"` + strings.Repeat("ä", 61) + `"}`); code != 400 {
		t.Fatal("too long accepted", code)
	}
	if !a.displayExtras().LockQR {
		t.Fatal("a refused save changed the settings")
	}
	if err := db.SaveAdminPasswordHash("synthetic-hash"); err != nil {
		t.Fatal(err)
	}
	full := a.Handler()
	for _, method := range []string{"GET", "PUT"} {
		w := httptest.NewRecorder()
		full.ServeHTTP(w, httptest.NewRequest(method, "/api/admin/display-extras", strings.NewReader("{}")))
		if w.Code != http.StatusUnauthorized {
			t.Fatal(method, w.Code)
		}
	}
}
