package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/certificate"
	"mupibox/internal/server"
)

func TestHATLSIdentityPersistsAndCertificateVerifies(t *testing.T) {
	dir := t.TempDir()
	first, caPEM, err := ensureHACertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Certificate) == 0 {
		t.Fatal("missing TLS leaf")
	}
	if _, err := os.Stat(filepath.Join(dir, "ca-key.pem")); err != nil {
		t.Fatal(err)
	}
	caBlock, _ := pem.Decode(caPEM)
	if caBlock == nil {
		t.Fatal("invalid CA PEM")
	}
	ca, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(first.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "localhost"}); err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(leaf.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.Sum256(der)
	if len(hex.EncodeToString(fingerprint[:])) != 64 {
		t.Fatal("invalid SPKI digest")
	}
	second, again, err := ensureHACertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(caPEM) || string(second.Certificate[0]) != string(first.Certificate[0]) {
		t.Fatal("TLS identity unexpectedly changed")
	}
	for _, name := range []string{"server-key.pem", "ca-key.pem", "server.pem", "ca.pem"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Fatalf("identity %s visible to other users", name)
		}
	}
}

func TestAdvertiseHAV1RetriesUntilTheBoxHasAnAddress(t *testing.T) {
	var mu sync.Mutex
	attempts, shutdowns := 0, 0
	register := func(instance string, txt []string) (func(), error) {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts < 3 {
			return nil, errors.New("Could not determine host IP addresses")
		}
		return func() { mu.Lock(); shutdowns++; mu.Unlock() }, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { advertiseHAV1(ctx, "MuPiBox NG Secure test", nil, register, time.Millisecond); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := attempts
		mu.Unlock()
		if n >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d registration attempts", n)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if attempts != 3 || shutdowns != 1 {
		t.Fatalf("attempts=%d shutdowns=%d, want 3 and 1", attempts, shutdowns)
	}
}

func TestAdvertiseHAV1StopsWhileStillFailing(t *testing.T) {
	register := func(string, []string) (func(), error) { return nil, errors.New("no address") }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { advertiseHAV1(ctx, "x", nil, register, time.Hour); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("advertiseHAV1 did not stop after cancel")
	}
}

// TestHAV1DiscoveryTXT includes the name advertised on the box itself so
// discovery can show distinguishable cards for Classic and NG.
func TestHAV1DiscoveryTXTIncludesBoxName(t *testing.T) {
	txt := haV1DiscoveryTXT("test-box-id", "test-device")
	want := map[string]bool{"generation=ng": false, "name=test-device": false,
		"transport=https": false, "api_version=1": false,
		"device_id=test-box-id": false}
	for _, item := range txt {
		if _, found := want[item]; found {
			want[item] = true
		}
	}
	for item, present := range want {
		if !present {
			t.Errorf("missing discovery TXT %q", item)
		}
	}
}

func TestHACertificateRefreshPreservesIdentity(t *testing.T) {
	dir := t.TempDir()
	first, ca, err := ensureHACertificateForNames(dir, []string{"old.local"}, []net.IP{net.ParseIP("192.0.2.10")})
	if err != nil {
		t.Fatal(err)
	}
	keyBefore, err := os.ReadFile(filepath.Join(dir, "server-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	caKeyBefore, err := os.ReadFile(filepath.Join(dir, "ca-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"new.local", "localhost"}
	ips := []net.IP{net.ParseIP("192.0.2.11"), net.ParseIP("2001:db8::1")}
	second, caAfter, err := ensureHACertificateForNames(dir, names, ips)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("invalid CA")
	}
	for _, name := range []string{"new.local", "192.0.2.11", "2001:db8::1"} {
		if _, err := second.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Fatal(err)
		}
	}
	if bytes.Equal(first.Certificate[0], second.Certificate[0]) {
		t.Fatal("leaf not refreshed")
	}
	if !bytes.Equal(first.Leaf.RawSubjectPublicKeyInfo, second.Leaf.RawSubjectPublicKeyInfo) || !bytes.Equal(ca, caAfter) {
		t.Fatal("device identity rotated")
	}
	for name, before := range map[string][]byte{"server-key.pem": keyBefore, "ca-key.pem": caKeyBefore} {
		after, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("key %s changed: %v", name, err)
		}
	}
	third, _, err := ensureHACertificateForNames(dir, names, ips)
	if err != nil || !bytes.Equal(second.Certificate[0], third.Certificate[0]) {
		t.Fatalf("unchanged identity reissued: %v", err)
	}
}

func TestHATLSRefreshesOnFirstConnectionToNewIP(t *testing.T) {
	dir := t.TempDir()
	initial, ca, err := ensureHACertificateForNames(dir, []string{"box.local"}, []net.IP{net.ParseIP("192.0.2.10")})
	if err != nil {
		t.Fatal(err)
	}
	identity := func() ([]string, []net.IP) { return []string{"box.local"}, []net.IP{net.ParseIP("127.0.0.1")} }
	selector := haCertificateSelectorWithIdentity(dir, initial, identity, time.Now)
	listener, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{GetCertificate: selector, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		done <- c.(*tls.Conn).Handshake()
	}()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("invalid CA")
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", listener.Addr().String(), &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	leaf := conn.ConnectionState().PeerCertificates[0]
	if !bytes.Equal(initial.Leaf.RawSubjectPublicKeyInfo, leaf.RawSubjectPublicKeyInfo) {
		t.Fatal("fingerprint changed")
	}
	// Unknown SNI must never be added or cause leaf regeneration.
	cert, err := selector(&tls.ClientHelloInfo{ServerName: "attacker.example"})
	if err != nil || !bytes.Equal(cert.Certificate[0], leaf.Raw) || cert.Leaf.VerifyHostname("attacker.example") == nil {
		t.Fatalf("unexpected SNI accepted: %v", err)
	}
}

func TestHATLSRefreshesRenamedHostBeforePeriodicCheck(t *testing.T) {
	dir := t.TempDir()
	initial, ca, err := ensureHACertificateForNames(dir, []string{"old.local"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	selector := haCertificateSelectorWithIdentity(dir, initial, func() ([]string, []net.IP) { return []string{"new.local"}, nil }, time.Now)
	cert, err := selector(&tls.ClientHelloInfo{ServerName: "new.local"})
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	if _, err := cert.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "new.local"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(initial.Leaf.RawSubjectPublicKeyInfo, cert.Leaf.RawSubjectPublicKeyInfo) {
		t.Fatal("fingerprint changed")
	}
}

func TestHAAdditionalHostnameAddedAndRemovedWithStableIdentity(t *testing.T) {
	dir := t.TempDir()
	original := []string{"box.local", "box", "localhost"}
	ips := []net.IP{net.ParseIP("127.0.0.1")}
	first, ca, err := ensureHACertificateForNames(dir, original, ips)
	if err != nil {
		t.Fatal(err)
	}
	second, ca2, err := ensureHACertificateForNames(dir, append(original, "box.heim.example"), ips)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("invalid CA")
	}
	if _, err = second.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "box.heim.example"}); err != nil {
		t.Fatal(err)
	}
	third, ca3, err := ensureHACertificateForNames(dir, original, ips)
	if err != nil {
		t.Fatal(err)
	}
	if third.Leaf.VerifyHostname("box.heim.example") == nil {
		t.Fatal("removed hostname remains valid")
	}
	if !bytes.Equal(ca, ca2) || !bytes.Equal(ca, ca3) || !bytes.Equal(first.Leaf.RawSubjectPublicKeyInfo, second.Leaf.RawSubjectPublicKeyInfo) || !bytes.Equal(first.Leaf.RawSubjectPublicKeyInfo, third.Leaf.RawSubjectPublicKeyInfo) {
		t.Fatal("identity changed")
	}
	for _, name := range append(original, "127.0.0.1") {
		if _, err = third.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHATLSHandlerHostPolicy(t *testing.T) {
	h := haTLSHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), []byte("public-test-certificate"), "box.example.net")
	for _, tc := range []struct {
		host, path string
		code       int
	}{
		{"box.local:8443", "/api/ha/v1/info", 204},
		{"box.example.net:8443", "/api/ha/v1/info", 204},
		{"192.0.2.1:8443", "/api/ha/v1/tls/ca", 200},
		{"attacker.example:8443", "/api/ha/v1/tls/ca", 421},
		{"attacker.example:8443", "/api/ha/v1/info", 421},
		{"box.local:8443", "/api/admin/settings", 404},
	} {
		r := httptest.NewRequest(http.MethodGet, "https://"+tc.host+tc.path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%s %s: got %d want %d", tc.host, tc.path, w.Code, tc.code)
		}
		if tc.code == 200 && (w.Body.String() != "public-test-certificate" || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatal("incorrect CA response")
		}
	}
}

func TestPublicCertificateOnlyForItsOwnName(t *testing.T) {
	dir := t.TempDir()
	own, _, err := ensureHACertificateForNames(filepath.Join(dir, "own"), []string{"box.local"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Any pair for the name will do; the publishing step judged it before.
	if _, _, err := ensureHACertificateForNames(filepath.Join(dir, "public"), []string{"mupibox.example.org"}, nil); err != nil {
		t.Fatal(err)
	}
	key, _ := os.ReadFile(filepath.Join(dir, "public", "server-key.pem"))
	chain, _ := os.ReadFile(filepath.Join(dir, "public", "server.pem"))
	public := &certificate.Live{Path: filepath.Join(dir, "certificate.pem")}
	if err := os.WriteFile(public.Path, append(key, chain...), 0600); err != nil {
		t.Fatal(err)
	}
	pick := preferPublic(public, func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &own, nil })
	for name, want := range map[string]string{"mupibox.example.org": "mupibox.example.org", "MUPIBOX.example.org": "mupibox.example.org", "box.local": "box.local", "": "box.local", "www.example.org": "box.local"} {
		cert, err := pick(&tls.ClientHelloInfo{ServerName: name})
		if err != nil || cert.Leaf.DNSNames[0] != want {
			t.Errorf("%q got %v", name, cert.Leaf.DNSNames)
		}
	}
	h := server.RejectForeignHostsExcept(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), public.Allows)
	for host, code := range map[string]int{"mupibox.example.org:8444": 204, "box.local:8444": 204, "attacker.example:8444": 421, "sub.mupibox.example.org": 421} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://"+host+"/", nil))
		if w.Code != code {
			t.Errorf("%s: %d", host, w.Code)
		}
	}
	// Without a certificate everything is as before.
	none := &certificate.Live{Path: filepath.Join(dir, "missing")}
	if cert, _ := preferPublic(none, func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &own, nil })(&tls.ClientHelloInfo{ServerName: "mupibox.example.org"}); cert != &own || none.Allows("mupibox.example.org") {
		t.Error("changed without a certificate")
	}
	// Port 8443 is recognised by its own key and must never use it.
	source, _ := os.ReadFile("ha_tls.go")
	if !strings.Contains(string(source), `tls.Listen("tcp", ":8443", &tls.Config{GetCertificate: haCertificateSelectorWithIdentity(`) {
		t.Error("the Home Assistant port changed")
	}
}
