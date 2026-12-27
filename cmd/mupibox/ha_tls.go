package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
	"mupibox/internal/certificate"
	"mupibox/internal/server"
)

// Separate opt-in TLS listener; legacy HTTP remains untouched.
// The CA never leaves the box except its public certificate.
func homeAssistantTLS(ctx context.Context, handler http.Handler, security *server.HAV1Security, deviceID string, advertise bool, public *certificate.Live, additional ...string) error {
	dir := security.Dir
	identity := func() ([]string, []net.IP) { return haLocalNames(additional...) }
	names, ips := identity()
	cert, ca, err := ensureHACertificateForNames(dir, names, ips)
	if err != nil {
		return err
	}
	leaf, parseErr := x509.ParseCertificate(cert.Certificate[0])
	if parseErr != nil {
		return parseErr
	}
	publicDER, keyErr := x509.MarshalPKIXPublicKey(leaf.PublicKey)
	if keyErr != nil {
		return keyErr
	}
	pin := sha256.Sum256(publicDER)
	security.SPKIFingerprint = hex.EncodeToString(pin[:])

	listener, err := tls.Listen("tcp", ":8443", &tls.Config{GetCertificate: haCertificateSelectorWithIdentity(dir, cert, identity, time.Now), MinVersion: tls.VersionTLS12})
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: haTLSHandler(handler, ca, additional...), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	host, _ := os.Hostname()
	if host == "" {
		host = "mupibox"
	}
	txt := haV1DiscoveryTXT(deviceID, host)
	if advertise {
		go advertiseHAV1(ctx, "MuPiBox NG Secure "+host, txt, registerHAV1MDNS, haMDNSRetryDelay)
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("HA v1 TLS server: %v", err)
		}
	}()
	log.Printf("HA v1 HTTPS active on :8443 (SPKI SHA-256 %s)", security.SPKIFingerprint)
	// Separate port: HA's restricted TLS API on 8443 remains unchanged.
	// Existing Admin authentication and Host/Origin checks also protect HTTPS.
	if err := secureAdminTLS(ctx, handler, dir, cert, identity, public, additional...); err != nil {
		log.Printf("Admin HTTPS unavailable: %v", err)
	}

	return nil
}

// Apply the same Host policy to the restricted HA listener and CA endpoint.
func haTLSHandler(handler http.Handler, ca []byte, additional ...string) http.Handler {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ha/v1/tls/ca" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/x-pem-file")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(ca)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/ha/v1/") {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	})
	return server.RejectForeignHosts(h, additional...)
}

func secureAdminTLS(ctx context.Context, handler http.Handler, dir string, cert tls.Certificate, identity func() ([]string, []net.IP), public *certificate.Live, additional ...string) error {
	listener, err := tls.Listen("tcp", ":8444", &tls.Config{GetCertificate: preferPublic(public, haCertificateSelectorWithIdentity(dir, cert, identity, time.Now)), MinVersion: tls.VersionTLS12})
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: server.RejectForeignHostsExcept(handler, public.Allows, additional...), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(stop)
	}()
	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("Admin TLS server: %v", err)
		}
	}()
	log.Printf("Admin HTTPS active on :8444")
	return nil
}

// preferPublic answers with the public certificate for exactly its own name
// and leaves everything else, all other names and addresses, as it was. Port
// 8443 never uses it: Home Assistant recognises the box by its own key.
func preferPublic(public *certificate.Live, local func(*tls.ClientHelloInfo) (*tls.Certificate, error)) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if hello != nil {
			if cert := public.For(hello.ServerName); cert != nil {
				return cert, nil
			}
		}
		return local(hello)
	}
}

// haV1DiscoveryTXT publishes the same box name as the authenticated /info
// endpoint. HA uses name only for the discovery card, never for identity.
func haV1DiscoveryTXT(deviceID, host string) []string {
	return []string{
		"product=mupibox", "generation=ng", "api_version=1",
		"device_id=" + deviceID, "pairing=required", "transport=https",
		"name=" + host,
	}
}

// haMDNSRetryDelay is the first pause between mDNS registration attempts; it
// doubles up to one minute.
const haMDNSRetryDelay = 2 * time.Second

func registerHAV1MDNS(instance string, txt []string) (func(), error) {
	server, err := zeroconf.Register(instance, "_mupibox._tcp", "local.", 8443, txt, nil)
	if err != nil {
		return nil, err
	}
	return server.Shutdown, nil
}

// advertiseHAV1 announces the HTTPS v1 API via mDNS until ctx ends. At boot
// the backend starts before Wi-Fi has an address, so registration fails with
// "Could not determine host IP addresses"; a single attempt left Home
// Assistant unable to discover the box after every reboot. It runs in the
// background and retries with backoff instead.
func advertiseHAV1(ctx context.Context, instance string, txt []string, register func(string, []string) (func(), error), delay time.Duration) {
	for attempt := 1; ; attempt++ {
		shutdown, err := register(instance, txt)
		if err == nil {
			if attempt > 1 {
				log.Printf("HA v1: secure discovery active after %d attempts", attempt)
			}
			<-ctx.Done()
			shutdown()
			return
		}
		if attempt == 1 || attempt%10 == 0 {
			log.Printf("HA v1: secure discovery not available yet (attempt %d): %v", attempt, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, time.Minute)
	}
}

// Re-check the local identity on each new TLS connection. In the usual
// case this is just a cached certificate lookup. A DHCP change (including
// the first address after boot) renews the leaf before the handshake, using
// the same key and CA. Never use peer-provided SNI as a certificate name.
func haCertificateSelector(dir string, initial tls.Certificate) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return haCertificateSelectorWithIdentity(dir, initial, func() ([]string, []net.IP) { return haLocalNames() }, time.Now)
}

func haCertificateSelectorWithIdentity(dir string, initial tls.Certificate, identity func() ([]string, []net.IP), now func() time.Time) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	var mu sync.Mutex
	current := &initial
	nextCheck := now().Add(time.Minute)
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		mu.Lock()
		defer mu.Unlock()
		// The address is taken from the accepted socket, not from the peer.
		var localIP net.IP
		if hello != nil && hello.Conn != nil {
			if addr, ok := hello.Conn.LocalAddr().(*net.TCPAddr); ok {
				localIP = addr.IP
			}
		}
		refresh := localIP != nil && current.Leaf.VerifyHostname(localIP.String()) != nil
		if !refresh && now().Before(nextCheck) {
			// A new hostname can arrive before the periodic check. Verify it
			// against the actual local identity, never add the supplied SNI.
			if hello == nil || hello.ServerName == "" || current.Leaf.VerifyHostname(hello.ServerName) == nil {
				return current, nil
			}
			names, _ := identity()
			for _, name := range names {
				if strings.EqualFold(name, hello.ServerName) {
					refresh = true
					break
				}
			}
			if !refresh {
				return current, nil
			}
		}
		names, ips := identity()
		if localIP != nil {
			ips = append(ips, localIP)
		}
		if time.Until(current.Leaf.NotAfter) > 30*24*time.Hour && haNamesCovered(current.Leaf, names, ips) {
			nextCheck = now().Add(time.Minute)
			return current, nil
		}
		cert, _, err := ensureHACertificateForNames(dir, names, ips)
		if err != nil {
			return nil, err
		}
		current = &cert
		nextCheck = now().Add(time.Minute)
		return current, nil
	}
}

func haLocalNames(additional ...string) ([]string, []net.IP) {
	hostname, _ := os.Hostname()
	hostname = strings.TrimSuffix(hostname, ".")
	if hostname == "" {
		hostname = "mupibox"
	}
	names := []string{hostname + ".local", hostname, "localhost"}
	for _, name := range additional {
		exists := false
		for _, n := range names {
			if strings.EqualFold(n, name) {
				exists = true
				break
			}
		}
		if !exists {
			names = append(names, name)
		}
	}
	return names, append([]net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, interfaceIPs()...)
}

func haNamesCovered(leaf *x509.Certificate, names []string, ips []net.IP) bool {
	// Compare the DNS SAN set, not just coverage: removal of a configured
	// name must renew the leaf even when it still has years of validity.
	expected := make(map[string]bool, len(names))
	for _, name := range names {
		expected[strings.ToLower(name)] = true
	}
	if len(leaf.DNSNames) != len(expected) {
		return false
	}
	for _, name := range leaf.DNSNames {
		if !expected[strings.ToLower(name)] {
			return false
		}
		delete(expected, strings.ToLower(name))
	}
	if len(expected) != 0 {
		return false
	}
	for _, name := range names {
		if leaf.VerifyHostname(name) != nil {
			return false
		}
	}
	for _, ip := range ips {
		if leaf.VerifyHostname(ip.String()) != nil {
			return false
		}
	}
	return true
}

func ensureHACertificate(dir string) (tls.Certificate, []byte, error) {
	names, ips := haLocalNames()
	return ensureHACertificateForNames(dir, names, ips)
}

func ensureHACertificateForNames(dir string, names []string, ips []net.IP) (tls.Certificate, []byte, error) {
	// Avoid duplicate SANs when the connected address is already enumerated.
	unique := make([]net.IP, 0, len(ips))
	seen := make(map[string]bool, len(ips))
	for _, ip := range ips {
		if ip != nil && !seen[ip.String()] {
			unique = append(unique, ip)
			seen[ip.String()] = true
		}
	}
	ips = unique
	if err := os.MkdirAll(dir, 0700); err != nil {
		return tls.Certificate{}, nil, err
	}
	certFile := filepath.Join(dir, "server.pem")
	keyFile := filepath.Join(dir, "server-key.pem")
	caFile := filepath.Join(dir, "ca.pem")
	if _, err := os.Stat(certFile); err == nil {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		ca, err := os.ReadFile(caFile)
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		cert.Leaf = leaf
		if time.Until(leaf.NotAfter) > 30*24*time.Hour && haNamesCovered(leaf, names, ips) {
			return cert, ca, nil
		}
		// Renew the leaf with the SAME private key and trusted local CA.
		// HA pins leaf SPKI, so this must not rotate the key silently.
		caBlock, _ := pem.Decode(ca)
		if caBlock == nil {
			return tls.Certificate{}, nil, fmt.Errorf("invalid CA certificate")
		}
		caParsed, err := x509.ParseCertificate(caBlock.Bytes)
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		keyData, err := os.ReadFile(filepath.Join(dir, "ca-key.pem"))
		if err != nil {
			return tls.Certificate{}, nil, fmt.Errorf("CA renewal key unavailable: %w", err)
		}
		keyBlock, _ := pem.Decode(keyData)
		if keyBlock == nil {
			return tls.Certificate{}, nil, fmt.Errorf("invalid CA private key")
		}
		caKey, err := x509.ParseECPrivateKey(keyBlock.Bytes)
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		signer, ok := cert.PrivateKey.(*ecdsa.PrivateKey)
		if !ok {
			return tls.Certificate{}, nil, fmt.Errorf("unexpected leaf key type")
		}
		serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		now := time.Now()
		renewed := &x509.Certificate{
			SerialNumber: serial, Subject: pkix.Name{CommonName: names[0]},
			DNSNames: names, IPAddresses: ips,
			NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0),
			KeyUsage:    x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		if renewed.NotAfter.After(caParsed.NotAfter) {
			renewed.NotAfter = caParsed.NotAfter.Add(-24 * time.Hour)
		}
		if !renewed.NotAfter.After(now) {
			return tls.Certificate{}, nil, fmt.Errorf("local CA has expired")
		}
		// Near the end of the CA lifetime a renewal may no longer extend
		// the existing leaf. Avoid changing its digest on every check.
		if !renewed.NotAfter.After(leaf.NotAfter) && haNamesCovered(leaf, names, ips) && !now.Before(leaf.NotBefore) && now.Before(leaf.NotAfter) {
			return cert, ca, nil
		}
		der, err := x509.CreateCertificate(rand.Reader, renewed, caParsed, &signer.PublicKey, caKey)
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		temp := certFile + ".new"
		if err := os.WriteFile(temp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
			return tls.Certificate{}, nil, err
		}
		if err := os.Rename(temp, certFile); err != nil {
			return tls.Certificate{}, nil, err
		}
		cert, err = tls.LoadX509KeyPair(certFile, keyFile)
		if err == nil {
			cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0])
		}
		return cert, ca, err
	}
	if _, err := os.Stat(caFile); err == nil {
		return tls.Certificate{}, nil, fmt.Errorf("incomplete HA TLS identity: refusing to regenerate")
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now()
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "MuPiBox local Home Assistant CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	caParsed, err := x509.ParseCertificate(caDER)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, IPAddresses: ips, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, caParsed, &leafKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	encodedKey, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	caPrivateDER, keyErr := x509.MarshalECPrivateKey(caKey)
	if keyErr != nil {
		return tls.Certificate{}, nil, keyErr
	}
	caBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	certBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	keyBytes := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: encodedKey})
	// All files are owner-only; fail closed on partial identity.
	if err := os.WriteFile(filepath.Join(dir, "ca-key.pem"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: caPrivateDER}), 0600); err != nil {
		return tls.Certificate{}, nil, err
	}
	if err := os.WriteFile(caFile, caBytes, 0600); err != nil {
		return tls.Certificate{}, nil, err
	}
	if err := os.WriteFile(keyFile, keyBytes, 0600); err != nil {
		return tls.Certificate{}, nil, err
	}
	if err := os.WriteFile(certFile, certBytes, 0600); err != nil {
		return tls.Certificate{}, nil, err
	}
	cert, err := tls.X509KeyPair(certBytes, keyBytes)
	if err == nil {
		cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0])
	}
	return cert, caBytes, err
}

func interfaceIPs() []net.IP {
	var result []net.IP
	interfaces, _ := net.InterfaceAddrs()
	for _, addr := range interfaces {
		if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP != nil && !ipnet.IP.IsLoopback() {
			result = append(result, ipnet.IP)
		}
	}
	return result
}
