package main

import (
	"bytes"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/server"
	"mupibox/internal/store"
)

// Home Assistant pins the key of the certificate, so a copy needs its own.
func TestNewBoxIdentityMakesANewCertificateKey(t *testing.T) {
	state := t.TempDir()
	db, err := store.Open(filepath.Join(state, "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := filepath.Join(state, server.HomeAssistantIdentityDir)
	key := func() []byte {
		t.Helper()
		cert, _, err := ensureHACertificateForNames(dir, []string{"box.local"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		public, err := x509.MarshalPKIXPublicKey(cert.Leaf.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		return public
	}
	former := key()
	if !bytes.Equal(former, key()) {
		t.Fatal("the key changed without a request")
	}
	if err := os.WriteFile(filepath.Join(state, server.BoxIdentityRenewalFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if renewed, err := server.ApplyBoxIdentityRenewal(db, state, t.TempDir()); !renewed || err != nil {
		t.Fatalf("renewed %v, %v", renewed, err)
	}
	if bytes.Equal(former, key()) {
		t.Fatal("the copy still has the key of the original")
	}
}
