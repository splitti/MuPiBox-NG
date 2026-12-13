package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAdminSessionDigestsPersistExpireAndRevoke(t *testing.T) {
	p := filepath.Join(t.TempDir(), "box.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 43)
	if err := s.SaveAdminSession(digest, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT token_digest FROM admin_sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != digest {
		t.Fatal("persisted session key differs from the digest")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ok, err := s.HasAdminSession(digest, time.Now()); err != nil || !ok {
		t.Fatalf("session lost on reopen: %v / %v", ok, err)
	}
	if ok, err := s.HasAdminSession(digest, time.Now().Add(2*time.Hour)); err != nil || ok {
		t.Fatalf("expired session accepted: %v / %v", ok, err)
	}
	if err := s.ClearAdminSessions(); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.HasAdminSession(digest, time.Now()); err != nil || ok {
		t.Fatalf("revoked session accepted: %v / %v", ok, err)
	}
}
