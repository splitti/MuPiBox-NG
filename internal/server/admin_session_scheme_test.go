package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

// A browser sends the cookies of a host to all its ports and does not let an
// HTTP page replace a Secure cookie of the same name.
func TestAdminLoginsOverHTTPAndHTTPSDoNotBlockEachOther(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "scheme.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hash, err := hashAdminPassword("a-safe-admin-password1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	login := func(base string) *http.Cookie {
		t.Helper()
		w := httptest.NewRecorder()
		if err := a.newAdminSession(w, httptest.NewRequest("POST", base+"/api/admin/login", nil)); err != nil {
			t.Fatal(err)
		}
		return w.Result().Cookies()[0]
	}
	allowed := func(base string, cookies ...*http.Cookie) bool {
		r := httptest.NewRequest("GET", base+"/api/admin/settings", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return a.adminAuthenticated(r)
	}
	const plain, secure = "http://box.local:8090", "https://box.local:8444"
	h, s := login(plain), login(secure)
	if h.Name == s.Name || h.Secure || !s.Secure || !h.HttpOnly || !s.HttpOnly {
		t.Fatalf("http %+v, https %+v", h, s)
	}
	stale := func(name string) *http.Cookie {
		return &http.Cookie{Name: name, Value: strings.Repeat("A", 43)}
	}
	for name, ok := range map[string]bool{
		"http":                       allowed(plain, h),
		"https":                      allowed(secure, s),
		"http login used over https": allowed(secure, h),
		"https beside outdated http": allowed(secure, stale(h.Name), s),
		"http beside outdated https": allowed(secure, stale(s.Name), h),
		"session from an older box":  allowed(plain, &http.Cookie{Name: s.Name, Value: login(plain).Value}),
	} {
		if !ok {
			t.Errorf("%s: refused", name)
		}
	}
	if allowed(plain) || allowed(plain, stale(h.Name), stale(s.Name)) {
		t.Error("accepted without a valid session")
	}
	if err := a.clearAdminSessions(httptest.NewRecorder(), httptest.NewRequest("POST", plain+"/api/admin/logout", nil)); err != nil {
		t.Fatal(err)
	}
	if allowed(plain, h) || allowed(secure, s) {
		t.Error("logout left a session")
	}
}

func TestSharedAppSessionsOverHTTPAndHTTPSDoNotBlockEachOther(t *testing.T) {
	if pluginShareCookieName(true) == pluginShareCookieName(false) {
		t.Fatal("one name for both")
	}
	shares := &pluginWebShares{grants: make(map[[32]byte]pluginShareGrant), devices: &pluginWebDevices{path: filepath.Join(t.TempDir(), "devices.json")}}
	valid, stale := strings.Repeat("a", 64), strings.Repeat("b", 64)
	shares.grants[shareTokenKey(valid)] = pluginShareGrant{appID: "community.demo", expires: time.Now().Add(time.Hour)}
	for _, names := range [][2]string{{pluginShareCookie, pluginShareCookieTLS}, {pluginShareCookieTLS, pluginShareCookie}} {
		r := httptest.NewRequest("GET", "/plugin-apps/share/community.demo", nil)
		r.AddCookie(&http.Cookie{Name: names[0], Value: stale})
		if shares.sessionCookie(r, "community.demo") != nil {
			t.Fatal("accepted without a valid session")
		}
		r.AddCookie(&http.Cookie{Name: names[1], Value: valid})
		if c := shares.sessionCookie(r, "community.demo"); c == nil || c.Value != valid {
			t.Fatalf("%s hidden by an outdated %s", names[1], names[0])
		}
		if shares.sessionCookie(r, "community.other") != nil {
			t.Fatal("accepted for another app")
		}
	}
}
