package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyEd25519(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("signed manifest bytes")
	sig := ed25519.Sign(priv, data)
	if err := verifyEd25519(data, sig, pub); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := verifyEd25519([]byte("tampered"), sig, pub); err == nil {
		t.Fatal("tampered data accepted")
	}
	sig[0] ^= 0xff
	if err := verifyEd25519(data, sig, pub); err == nil {
		t.Fatal("tampered signature accepted")
	}
}

func TestPublicManifestRequiresSignature(t *testing.T) {
	cases := []struct {
		source string
		want   bool
	}{
		{"https://releases.mupibox.de/manifest.json", true},
		{"https://releases.mupibox.de/channels/alpha.json", true},
		{"http://releases.mupibox.de/manifest.json", false},
		{"https://example.invalid/manifest.json", false},
		{"file:///tmp/manifest.json", false},
	}
	for _, tc := range cases {
		if got := manifestSignatureRequired(tc.source); got != tc.want {
			t.Fatalf("manifestSignatureRequired(%q)=%v want %v", tc.source, got, tc.want)
		}
	}
}

// Custom sources may stay unsigned (backward compatible), but a signature
// they publish must be valid for a trusted key (audit FINDING-012).
func TestCustomSourceSignatureIsVerifiedWhenPublished(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"schema":1}`)
	source := "file://" + filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	original := developerKeysPath
	developerKeysPath = filepath.Join(dir, "keys")
	t.Cleanup(func() { developerKeysPath = original })

	if signed, err := verifySourceSignature(context.Background(), source, data); err != nil || signed {
		t.Fatalf("unsigned custom source: signed=%t err=%v", signed, err)
	}
	devPub, devPriv, _ := ed25519.GenerateKey(rand.Reader)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json.sig"), ed25519.Sign(devPriv, data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifySourceSignature(context.Background(), source, data); err == nil {
		t.Fatal("signature of an untrusted key accepted")
	}
	if err := os.WriteFile(developerKeysPath, []byte("# dev box\n"+base64.StdEncoding.EncodeToString(devPub)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if signed, err := verifySourceSignature(context.Background(), source, data); err != nil || !signed {
		t.Fatalf("developer-signed source: signed=%t err=%v", signed, err)
	}
	if _, err := verifySourceSignature(context.Background(), source, []byte(`{"schema":2}`)); err == nil {
		t.Fatal("tampered manifest accepted")
	}
}
