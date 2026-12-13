package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHAV1PairingTokenScopesAndRevocationPersist(t *testing.T) {
	dir := t.TempDir()
	s, err := NewHAV1Security(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.start("client-unique-123", "HA", []string{"read"}); err == nil {
		t.Fatal("pairing started without local approval")
	}
	s.arm()
	id, code, err := s.start("client-unique-123", "HA", []string{"read", "control"})
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 6 {
		t.Fatalf("invalid code length %q", code)
	}
	if _, _, err := s.confirm(id, "wrong-client", "000000"); err == nil {
		t.Fatal("wrong client was accepted")
	}
	token, scopes, err := s.confirm(id, "client-unique-123", code)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 2 || !s.authorized(token, "read") || !s.authorized(token, "control") {
		t.Fatal("granted scopes not enforced")
	}
	if s.authorized(token, "power") || !s.ownedBy(token, "client-unique-123") || s.ownedBy(token, "other") {
		t.Fatal("scope or client ownership broken")
	}
	if _, _, err = s.confirm(id, "client-unique-123", code); err == nil {
		t.Fatal("code reused")
	}
	loaded, err := NewHAV1Security(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.authorized(token, "read") {
		t.Fatal("token not persistent")
	}
	bytes, err := os.ReadFile(filepath.Join(dir, "clients.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(bytes) == token || len(bytes) == 0 {
		t.Fatal("invalid persisted token state")
	}
	if err := loaded.revoke(token); err != nil {
		t.Fatal(err)
	}
	if loaded.authorized(token, "read") {
		t.Fatal("revoked token remains valid")
	}
	refreshed, err := NewHAV1Security(dir)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.authorized(token, "read") {
		t.Fatal("revocation did not persist")
	}
}

func TestHAV1FiveFailuresInvalidatePairing(t *testing.T) {
	s, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.arm()
	id, code, err := s.start("client-unique-123", "HA", []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	wrong := "000000"
	if wrong == code {
		wrong = "999999"
	}
	for i := 0; i < 5; i++ {
		if _, _, err := s.confirm(id, "client-unique-123", wrong); err == nil {
			t.Fatal("wrong code accepted")
		}
	}
	if _, _, err := s.confirm(id, "client-unique-123", code); err == nil {
		t.Fatal("successful confirmation after too many attempts")
	}
	s.arm()
	id2, _, err := s.start("client-unique-123", "HA", []string{"read"})
	if err == nil {
		t.Fatalf("cooldown bypassed with %s", id2)
	}
	s.lastStart = time.Now().Add(-4 * time.Second)
	if _, _, err := s.start("client-unique-123", "HA", []string{"read"}); err != nil {
		t.Fatal(err)
	}
}

func TestHAV1ReenableDoesNotInvalidatePendingCode(t *testing.T) {
	s, err := NewHAV1Security(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if s.arm() {
		t.Fatal("unexpected pending pairing")
	}
	id, code, err := s.start("client-unique-123", "HA", []string{"read", "control"})
	if err != nil {
		t.Fatal(err)
	}
	if !s.arm() {
		t.Fatal("expected active pairing")
	}
	if _, _, err := s.confirm(id, "client-unique-123", code); err != nil {
		t.Fatalf("admin re-enable invalidated existing code: %v", err)
	}
}
