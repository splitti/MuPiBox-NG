package server

import (
	"encoding/json"
	"mupibox/internal/store"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func localRequest(method, target, body, origin string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = "192.168.50.23:54321"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	return r
}

func TestAppPairingAndTrustedOriginBearerAuth(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db, Version: "test-version"}
	h := a.Handler()

	codeW := httptest.NewRecorder()
	codeReq := localRequest(http.MethodPost, "http://mupibox.local/api/admin/app/pairing-code", "", "http://mupibox.local")
	h.ServeHTTP(codeW, codeReq)
	if codeW.Code != http.StatusOK {
		t.Fatalf("pairing-code status=%d body=%s", codeW.Code, codeW.Body.String())
	}
	var codeBody struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(codeW.Body.Bytes(), &codeBody); err != nil || len(codeBody.Code) != 6 {
		t.Fatalf("unexpected pairing code response: %s err=%v", codeW.Body.String(), err)
	}

	pairW := httptest.NewRecorder()
	pairReq := localRequest(http.MethodPost, "http://mupibox.local/api/app/pair",
		`{"code":"`+codeBody.Code+`","name":"Test phone"}`, trustedMuPiBoxAppOrigin)
	h.ServeHTTP(pairW, pairReq)
	if pairW.Code != http.StatusCreated {
		t.Fatalf("pair status=%d body=%s", pairW.Code, pairW.Body.String())
	}
	if got := pairW.Header().Get("Access-Control-Allow-Origin"); got != trustedMuPiBoxAppOrigin {
		t.Fatalf("CORS origin=%q", got)
	}
	var pairBody struct {
		Token string `json:"token"`
		BoxID string `json:"box_id"`
	}
	if err := json.Unmarshal(pairW.Body.Bytes(), &pairBody); err != nil || pairBody.Token == "" || pairBody.BoxID == "" {
		t.Fatalf("unexpected pair response: %s err=%v", pairW.Body.String(), err)
	}

	noTokenW := httptest.NewRecorder()
	noTokenReq := localRequest(http.MethodGet, "http://mupibox.local/api/health", "", trustedMuPiBoxAppOrigin)
	h.ServeHTTP(noTokenW, noTokenReq)
	if noTokenW.Code != http.StatusUnauthorized {
		t.Fatalf("trusted app without token status=%d", noTokenW.Code)
	}

	tokenW := httptest.NewRecorder()
	tokenReq := localRequest(http.MethodGet, "http://mupibox.local/api/health", "", trustedMuPiBoxAppOrigin)
	tokenReq.Header.Set("Authorization", "Bearer "+pairBody.Token)
	h.ServeHTTP(tokenW, tokenReq)
	if tokenW.Code != http.StatusOK {
		t.Fatalf("trusted app with token status=%d body=%s", tokenW.Code, tokenW.Body.String())
	}

	otherOriginW := httptest.NewRecorder()
	otherOriginReq := localRequest(http.MethodPost, "http://mupibox.local/api/app/pair",
		`{"code":"000000","name":"Other"}`, "https://evil.example")
	otherOriginReq.Header.Set("Sec-Fetch-Site", "cross-site")
	h.ServeHTTP(otherOriginW, otherOriginReq)
	if otherOriginW.Code != http.StatusForbidden {
		t.Fatalf("untrusted cross-origin status=%d", otherOriginW.Code)
	}
}

func TestAppInfoStatusRequiresPairedBearer(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	token := "status-token"
	if _, err := db.CreateAppPairing("Phone", token); err != nil {
		t.Fatal(err)
	}
	a := &API{
		Store: db,
		System: func() SystemStatus {
			return SystemStatus{
				Online: true,
				WiFi:   WiFiStatus{Connected: true, Interface: "wlan0", SignalDBM: -55, QualityPercent: 80},
			}
		},
	}
	h := a.Handler()

	publicW := httptest.NewRecorder()
	publicReq := localRequest(http.MethodGet, "http://mupibox.local/api/app/info", "", trustedMuPiBoxAppOrigin)
	h.ServeHTTP(publicW, publicReq)
	if publicW.Code != http.StatusOK {
		t.Fatalf("public info status=%d body=%s", publicW.Code, publicW.Body.String())
	}
	if strings.Contains(publicW.Body.String(), "\"wifi\"") || strings.Contains(publicW.Body.String(), "\"mupihat\"") {
		t.Fatalf("unpaired app info leaked local status: %s", publicW.Body.String())
	}

	pairedW := httptest.NewRecorder()
	pairedReq := localRequest(http.MethodGet, "http://mupibox.local/api/app/info", "", trustedMuPiBoxAppOrigin)
	pairedReq.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(pairedW, pairedReq)
	if pairedW.Code != http.StatusOK {
		t.Fatalf("paired info status=%d body=%s", pairedW.Code, pairedW.Body.String())
	}
	var body struct {
		WiFi    WiFiStatus `json:"wifi"`
		MuPiHAT struct {
			Enabled bool `json:"enabled"`
		} `json:"mupihat"`
	}
	if err := json.Unmarshal(pairedW.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.WiFi.Connected || body.WiFi.QualityPercent != 80 || body.WiFi.SignalDBM != -55 {
		t.Fatalf("unexpected paired Wi-Fi status: %#v", body.WiFi)
	}
}

func TestTrustedAppPrivateNetworkPreflight(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	h := a.Handler()

	w := httptest.NewRecorder()
	r := localRequest(http.MethodOptions, "http://mupibox.local/api/app/info", "", trustedMuPiBoxAppOrigin)
	r.Header.Set("Access-Control-Request-Method", "GET")
	r.Header.Set("Access-Control-Request-Private-Network", "true")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("preflight status=%d body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Access-Control-Allow-Private-Network"); got != "true" {
		t.Fatalf("private network permission header=%q", got)
	}
}

func TestAdminCanRenameAppPairing(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	info, err := db.CreateAppPairing("MuPiBox App", "rename-token")
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	h := a.Handler()
	w := httptest.NewRecorder()
	r := localRequest(http.MethodPut, "http://mupibox.local/api/admin/app/pairings/"+info.ID, `{"name":"Ollis iPhone"}`, "http://mupibox.local")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"Ollis iPhone"`) {
		t.Fatalf("rename status=%d body=%s", w.Code, w.Body.String())
	}
	list, err := db.ListAppPairings()
	if err != nil || len(list) != 1 || list[0].Name != "Ollis iPhone" {
		t.Fatalf("unexpected pairings %#v err=%v", list, err)
	}
}

func TestLocalNetworkRecognitionIncludesSameSubnetGlobalIPv6(t *testing.T) {
	_, local, err := net.ParseCIDR("2001:db8:1234:5678::1/64")
	if err != nil {
		t.Fatal(err)
	}
	if !ipWithinNetworks(net.ParseIP("2001:db8:1234:5678::99"), []*net.IPNet{local}) {
		t.Fatal("same-subnet global IPv6 peer should be considered local")
	}
	if ipWithinNetworks(net.ParseIP("2001:db8:1234:9999::99"), []*net.IPNet{local}) {
		t.Fatal("different IPv6 subnet must not be considered local")
	}
}

func TestAuthenticatedAdminMayCreatePairingCodeFromNonPrivatePeer(t *testing.T) {
	db, err := store.Open(":memory:")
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

	api := &API{Store: db}
	h := api.Handler()

	login := httptest.NewRequest(http.MethodPost, "http://mupibox:8090/api/admin/login", strings.NewReader(`{"password":"a-safe-admin-password1"}`))
	login.RemoteAddr = "203.0.113.42:50000"
	login.Header.Set("Content-Type", "application/json")
	loginW := httptest.NewRecorder()
	h.ServeHTTP(loginW, login)
	if loginW.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", loginW.Code, loginW.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range loginW.Result().Cookies() {
		if cookie.Name == adminSessionCookie && cookie.MaxAge > 0 {
			session = cookie
			break
		}
	}
	if session == nil {
		t.Fatal("authenticated admin session cookie missing")
	}

	codeReq := httptest.NewRequest(http.MethodPost, "http://mupibox:8090/api/admin/app/pairing-code", strings.NewReader(`{}`))
	codeReq.RemoteAddr = "203.0.113.42:50001"
	codeReq.Header.Set("Origin", "http://mupibox:8090")
	codeReq.Header.Set("Content-Type", "application/json")
	codeReq.AddCookie(session)
	codeW := httptest.NewRecorder()
	h.ServeHTTP(codeW, codeReq)
	if codeW.Code != http.StatusOK {
		t.Fatalf("authenticated Admin UI pairing-code status=%d body=%s", codeW.Code, codeW.Body.String())
	}

	appReq := httptest.NewRequest(http.MethodPost, "http://mupibox:8090/api/admin/app/pairing-code", strings.NewReader(`{}`))
	appReq.RemoteAddr = "203.0.113.42:50002"
	appReq.Header.Set("Origin", trustedMuPiBoxAppOrigin)
	appReq.Header.Set("Content-Type", "application/json")
	appReq.AddCookie(session)
	appW := httptest.NewRecorder()
	h.ServeHTTP(appW, appReq)
	if appW.Code >= 200 && appW.Code < 300 {
		t.Fatalf("trusted companion-app origin must not call Admin pairing-code route, got %d", appW.Code)
	}
}

func TestEmbeddedLocalAppPairingWorksWithoutMixedContentCORS(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db, Version: "test-version"}
	h := a.Handler()

	appW := httptest.NewRecorder()
	appReq := localRequest(http.MethodGet, "http://mupibox.local/app/", "", "")
	h.ServeHTTP(appW, appReq)
	if appW.Code != http.StatusOK || !strings.Contains(appW.Body.String(), "MuPiBox App") {
		t.Fatalf("embedded app status=%d body=%s", appW.Code, appW.Body.String())
	}

	codeW := httptest.NewRecorder()
	codeReq := localRequest(http.MethodPost, "http://mupibox.local/api/admin/app/pairing-code", "", "http://mupibox.local")
	h.ServeHTTP(codeW, codeReq)
	if codeW.Code != http.StatusOK {
		t.Fatalf("pairing-code status=%d body=%s", codeW.Code, codeW.Body.String())
	}
	var challenge struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(codeW.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}

	pairW := httptest.NewRecorder()
	pairReq := localRequest(http.MethodPost, "http://mupibox.local/api/app/pair",
		`{"code":"`+challenge.Code+`","name":"Safari iPhone"}`, "")
	pairReq.Header.Set("Referer", "http://mupibox.local/app/")
	h.ServeHTTP(pairW, pairReq)
	if pairW.Code != http.StatusCreated {
		t.Fatalf("embedded app pair status=%d body=%s", pairW.Code, pairW.Body.String())
	}
	var paired struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(pairW.Body.Bytes(), &paired); err != nil || paired.Token == "" {
		t.Fatalf("unexpected embedded pairing response: %s err=%v", pairW.Body.String(), err)
	}

	noTokenW := httptest.NewRecorder()
	noTokenReq := localRequest(http.MethodGet, "http://mupibox.local/api/health", "", "")
	noTokenReq.Header.Set("Referer", "http://mupibox.local/app/")
	h.ServeHTTP(noTokenW, noTokenReq)
	if noTokenW.Code != http.StatusUnauthorized {
		t.Fatalf("embedded app without bearer status=%d body=%s", noTokenW.Code, noTokenW.Body.String())
	}

	tokenW := httptest.NewRecorder()
	tokenReq := localRequest(http.MethodGet, "http://mupibox.local/api/health", "", "")
	tokenReq.Header.Set("Referer", "http://mupibox.local/app/")
	tokenReq.Header.Set("Authorization", "Bearer "+paired.Token)
	h.ServeHTTP(tokenW, tokenReq)
	if tokenW.Code != http.StatusOK {
		t.Fatalf("embedded app bearer status=%d body=%s", tokenW.Code, tokenW.Body.String())
	}
}

func TestEmbeddedLocalAppCannotUseAdminPairingManagement(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	h := a.Handler()

	w := httptest.NewRecorder()
	r := localRequest(http.MethodPost, "http://mupibox.local/api/admin/app/pairing-code", "", "")
	r.Header.Set("Referer", "http://mupibox.local/app/")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
		t.Fatalf("embedded companion app must not mint its own pairing code: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAppBearerCannotBecomeGeneralAdminCredential(t *testing.T) {
	db, err := store.Open(":memory:")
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
	if _, err := db.CreateScopedAppPairing("Player", "control-token", "control"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateScopedAppPairing("Parent", "parent-token", "parent"); err != nil {
		t.Fatal(err)
	}

	h := (&API{Store: db}).Handler()
	for _, token := range []string{"control-token", "parent-token"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/admin/settings", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("token %q reached generic Admin route: status=%d body=%s", token, w.Code, w.Body.String())
		}
	}
}

func TestParentPairingCodeRequiresProtectedAdmin(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	h := (&API{Store: db}).Handler()
	parentW := httptest.NewRecorder()
	parentReq := localRequest(http.MethodPost, "http://mupibox.local/api/admin/app/pairing-code?scope=parent", "", "http://mupibox.local")
	h.ServeHTTP(parentW, parentReq)
	if parentW.Code != http.StatusConflict {
		t.Fatalf("unprotected parent pairing status=%d body=%s", parentW.Code, parentW.Body.String())
	}

	controlW := httptest.NewRecorder()
	controlReq := localRequest(http.MethodPost, "http://mupibox.local/api/admin/app/pairing-code", "", "http://mupibox.local")
	h.ServeHTTP(controlW, controlReq)
	if controlW.Code != http.StatusOK {
		t.Fatalf("normal first-run pairing status=%d body=%s", controlW.Code, controlW.Body.String())
	}
}

func TestRemotePairingReturnsE2EMaterialWhenEnabled(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "en",
		Audio:         store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:       store.DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
	})
	settings.RemoteAccess.Enabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	a := &API{Store: db, Version: "test-version"}
	h := a.Handler()

	codeW := httptest.NewRecorder()
	codeReq := localRequest(http.MethodPost, "http://mupibox.local/api/admin/app/pairing-code", "", "http://mupibox.local")
	h.ServeHTTP(codeW, codeReq)
	if codeW.Code != http.StatusOK {
		t.Fatalf("pairing-code status=%d body=%s", codeW.Code, codeW.Body.String())
	}
	var codeBody struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(codeW.Body.Bytes(), &codeBody); err != nil {
		t.Fatal(err)
	}

	pairW := httptest.NewRecorder()
	pairReq := localRequest(http.MethodPost, "http://mupibox.local/api/app/pair",
		`{"code":"`+codeBody.Code+`","name":"Remote test"}`, trustedMuPiBoxAppOrigin)
	h.ServeHTTP(pairW, pairReq)
	if pairW.Code != http.StatusCreated {
		t.Fatalf("pair status=%d body=%s", pairW.Code, pairW.Body.String())
	}
	var result struct {
		Pairing struct {
			RemoteEnabled bool `json:"remote_enabled"`
		} `json:"pairing"`
		Remote struct {
			Enabled  bool   `json:"enabled"`
			Protocol int    `json:"protocol"`
			Channel  string `json:"channel"`
			Key      string `json:"key"`
			RelayURL string `json:"relay_url"`
		} `json:"remote"`
	}
	if err := json.Unmarshal(pairW.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Pairing.RemoteEnabled || !result.Remote.Enabled || result.Remote.Protocol != 2 {
		t.Fatalf("remote pairing not enabled: %#v", result)
	}
	if len(result.Remote.Channel) != 43 || len(result.Remote.Key) != 43 {
		t.Fatalf("unexpected remote credential lengths channel=%d key=%d", len(result.Remote.Channel), len(result.Remote.Key))
	}
	if result.Remote.RelayURL == "" {
		t.Fatal("relay URL missing")
	}

	list, err := db.ListAppPairings()
	if err != nil || len(list) != 1 || !list[0].RemoteEnabled {
		t.Fatalf("unexpected pairing list %#v err=%v", list, err)
	}
	adminJSON, _ := json.Marshal(list)
	if strings.Contains(string(adminJSON), result.Remote.Key) || strings.Contains(string(adminJSON), result.Remote.Channel) {
		t.Fatal("admin pairing list leaked remote credentials")
	}
}

func TestRemoteAccessCannotBeEnabledWithoutAdminPassword(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "en",
		Audio:         store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:       store.DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
	})
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	settings.RemoteAccess.Enabled = true
	body, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}

	h := (&API{Store: db}).Handler()
	w := httptest.NewRecorder()
	r := localRequest(http.MethodPut, "http://mupibox.local/api/admin/settings", string(body), "http://mupibox.local")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("remote access enabled without Admin password: status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Admin password") {
		t.Fatalf("unexpected error body: %s", w.Body.String())
	}
	saved, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings ok=%v err=%v", ok, err)
	}
	if saved.RemoteAccess.Enabled {
		t.Fatal("remote access was persisted despite missing Admin password")
	}
}
