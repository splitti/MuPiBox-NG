package store

import "testing"

func TestAppPairingStoresOnlyHashAndAuthenticates(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	token := "secret-app-token"
	info, err := s.CreateAppPairing("Ollis Handy", token)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID == "" || info.Name != "Ollis Handy" {
		t.Fatalf("unexpected info: %#v", info)
	}

	var raw string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, appPairingsSettingKey).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw == "" || raw == token {
		t.Fatalf("unexpected persisted value: %q", raw)
	}
	if contains := stringContains(raw, token); contains {
		t.Fatal("clear-text app token leaked into persistence")
	}

	ok, err := s.AuthenticateAppToken(token)
	if err != nil || !ok {
		t.Fatalf("token should authenticate: ok=%v err=%v", ok, err)
	}
	ok, err = s.AuthenticateAppToken("wrong")
	if err != nil || ok {
		t.Fatalf("wrong token should not authenticate: ok=%v err=%v", ok, err)
	}
}

func TestDeleteAppPairingRevokesToken(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	info, err := s.CreateAppPairing("", "token-one")
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ListAppPairings()
	if err != nil || len(list) != 1 || list[0].Name != "MuPiBox App" {
		t.Fatalf("unexpected pairings: %#v err=%v", list, err)
	}
	deleted, err := s.DeleteAppPairing(info.ID)
	if err != nil || !deleted {
		t.Fatalf("delete failed: deleted=%v err=%v", deleted, err)
	}
	ok, err := s.AuthenticateAppToken("token-one")
	if err != nil || ok {
		t.Fatalf("revoked token authenticated: ok=%v err=%v", ok, err)
	}
}

func stringContains(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

func TestUpdateAppPairingNamePreservesToken(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info, err := s.CreateAppPairing("MuPiBox App", "token-one")
	if err != nil {
		t.Fatal(err)
	}
	updated, ok, err := s.UpdateAppPairingName(info.ID, "Ollis iPhone")
	if err != nil || !ok {
		t.Fatalf("update failed: ok=%v err=%v", ok, err)
	}
	if updated.Name != "Ollis iPhone" {
		t.Fatalf("unexpected name: %#v", updated)
	}
	auth, err := s.AuthenticateAppToken("token-one")
	if err != nil || !auth {
		t.Fatalf("token changed after rename: auth=%v err=%v", auth, err)
	}
}

func TestAppPairingScopesDefaultAndParent(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	control, err := s.CreateAppPairing("Control", "control-token")
	if err != nil {
		t.Fatal(err)
	}
	if control.Scope != "control" {
		t.Fatalf("default scope=%q", control.Scope)
	}
	parent, err := s.CreateScopedAppPairing("Parent", "parent-token", "parent")
	if err != nil {
		t.Fatal(err)
	}
	if parent.Scope != "parent" {
		t.Fatalf("parent scope=%q", parent.Scope)
	}
	if scope, ok, err := s.AuthenticateAppTokenScope("control-token"); err != nil || !ok || scope != "control" {
		t.Fatalf("control auth scope=%q ok=%v err=%v", scope, ok, err)
	}
	if scope, ok, err := s.AuthenticateAppTokenScope("parent-token"); err != nil || !ok || scope != "parent" {
		t.Fatalf("parent auth scope=%q ok=%v err=%v", scope, ok, err)
	}
}
