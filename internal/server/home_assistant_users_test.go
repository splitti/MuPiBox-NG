package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestHAUserProfilesContractAndAuthorization(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	security, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db, HAV1: security}
	mux := http.NewServeMux()
	a.registerHomeAssistantV1Routes(mux)
	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://box/api/ha/v1/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	pair := func(id, scopes string) string {
		t.Helper()
		security.mu.Lock()
		security.lastStart = time.Time{}
		security.mu.Unlock()
		body := `{"client_name":"HA","client_id":"` + id + `","requested_scopes":` + scopes + `}`
		if r := call("POST", "pair/start", body, ""); r.Code != 403 {
			t.Fatalf("unapproved pairing: %d", r.Code)
		}
		security.arm()
		r := call("POST", "pair/start", body, "")
		if r.Code != 200 {
			t.Fatalf("pair start %d: %s", r.Code, r.Body)
		}
		var started struct {
			ID string `json:"pairing_id"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &started); err != nil {
			t.Fatal(err)
		}
		display := a.haV1CurrentDisplay()
		if display == nil || !strings.Contains(display.Message, "Code: ") {
			t.Fatal("local code absent")
		}
		code := strings.Fields(display.Message)[1]
		r = call("POST", "pair/confirm", `{"pairing_id":"`+started.ID+`","client_id":"`+id+`","code":"`+code+`"}`, "")
		if r.Code != 200 {
			t.Fatalf("pair confirm: %d", r.Code)
		}
		var confirmed struct {
			Token  string   `json:"access_token"`
			Scopes []string `json:"scopes"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &confirmed); err != nil {
			t.Fatal(err)
		}
		if confirmed.Token == "" {
			t.Fatal("missing token")
		}
		return confirmed.Token
	}
	reader := pair("read-client-1", `["read","control","parental_control","parental_settings"]`)
	r := call("GET", "users", "", reader)
	if r.Code != 200 || strings.TrimSpace(r.Body.String()) != `{"enabled":false,"current":null,"users":[]}` {
		t.Fatalf("disabled: %d %s", r.Code, r.Body)
	}
	for _, in := range []parentProfileInput{{Action: "upsert", ID: "one", Name: "Child One"}, {Action: "upsert", ID: "two", Name: "Child Two"}} {
		if _, err := a.changeParentProfile(in); err != nil {
			t.Fatal(err)
		}
	}
	pin := "1234"
	if _, err := a.changeParentProfile(parentProfileInput{Action: "pin", ID: "two", PIN: &pin}); err != nil {
		t.Fatal(err)
	}
	if r := call("GET", "users", "", ""); r.Code != 401 {
		t.Fatalf("anonymous read %d", r.Code)
	}
	r = call("GET", "users", "", reader)
	var state haUserProfileState
	if err := json.Unmarshal(r.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if r.Code != 200 || !state.Enabled || state.Current == nil || *state.Current != "box" || len(state.Users) != 3 {
		t.Fatalf("bad profile list %d %s", r.Code, r.Body)
	}
	var raw map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, v := range raw["users"].([]any) {
		if len(v.(map[string]any)) != 2 {
			t.Fatal("private profile data exposed")
		}
	}
	if r := call("POST", "users/select", `{"user_id":"two"}`, reader); r.Code != 403 {
		t.Fatalf("ordinary grant may switch: %d", r.Code)
	}
	parent := pair("profile-client-1", `["read","control","user_profile_control"]`)
	if r := call("GET", "info", "", parent); r.Code != 200 || !strings.Contains(r.Body.String(), `"users_select"`) {
		t.Fatalf("capability missing: %d", r.Code)
	}
	for _, body := range []string{`{"user_id":"Child Two"}`, `{"user_id":"missing"}`, `{"user_id":"two","pin":"1234"}`, `{"user_id":""}`} {
		if r := call("POST", "users/select", body, parent); r.Code != 400 {
			t.Fatalf("invalid request accepted: %d", r.Code)
		}
	}
	if r := call("POST", "users/select", `{"user_id":"two"}`, parent); r.Code != 200 {
		t.Fatalf("parent selection: %d %s", r.Code, r.Body)
	}
	if a.parentalRuntimeSnapshot().ActiveProfile != "two" {
		t.Fatal("not selected")
	}
	if user := haActiveUser(a.haUserProfiles()); user == nil || user.ID != "two" {
		t.Fatal("active user not updated")
	}
	if r := call("POST", "users/select", `{"user_id":"box"}`, parent); r.Code != 200 {
		t.Fatalf("box selection: %d %s", r.Code, r.Body)
	}
	if a.parentalRuntimeSnapshot().ActiveProfile != "" {
		t.Fatal("box mode not restored")
	}
	if r := call("POST", "pair/revoke", `{"client_id":"profile-client-1"}`, parent); r.Code != 200 {
		t.Fatalf("revoke: %d", r.Code)
	}
	if r := call("POST", "users/select", `{"user_id":"two"}`, parent); r.Code != 401 {
		t.Fatalf("revoked grant may switch: %d", r.Code)
	}
	req := httptest.NewRequest("GET", "http://box/api/ha/v1/users", nil)
	req.Header.Set("Authorization", "Bearer "+reader)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 426 {
		t.Fatalf("plaintext read accepted: %d", rec.Code)
	}
}
