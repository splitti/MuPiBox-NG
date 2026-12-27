package certificate

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"strings"
	"sync"
	"time"
)

// LiveFile holds key and chain as published by the root step of
// cmd/mupibox-acme. Only root can write there, only the core can read it.
const LiveFile = "/var/lib/mupibox-tls/certificate.pem"

// recheck limits looking for a new file to connections, not to a timer.
const recheck = 5 * time.Second

// Live is the public certificate currently in use. Without one, which is the
// normal case, it costs one stat every few seconds while somebody connects.
type Live struct {
	Path string
	Now  func() time.Time

	mu      sync.Mutex
	checked time.Time
	file    os.FileInfo
	cert    *tls.Certificate
	name    string
}

func (l *Live) refresh(now time.Time) {
	if since := now.Sub(l.checked); since < 0 || since >= recheck {
		l.checked = now
		info, err := os.Stat(l.Path)
		switch {
		case err != nil:
			l.file, l.cert, l.name = nil, nil, ""
		case l.file == nil || !os.SameFile(l.file, info) || !l.file.ModTime().Equal(info.ModTime()):
			l.file, l.cert, l.name = info, nil, ""
			// One read for both halves: a renewal between two reads would pair
			// the new certificate with the old key.
			data, err := os.ReadFile(l.Path)
			if err != nil {
				l.file = nil // try again at the next look
				return
			}
			if cert, err := tls.X509KeyPair(data, data); err == nil {
				if cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0]); err == nil && len(cert.Leaf.DNSNames) == 1 {
					l.cert, l.name = &cert, strings.ToLower(cert.Leaf.DNSNames[0])
				}
			}
		}
	}
}

// For returns the certificate if name is exactly the one it was issued for.
func (l *Live) For(name string) *tls.Certificate {
	if l == nil || name == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.Now != nil {
		now = l.Now()
	}
	l.refresh(now)
	if l.cert == nil || strings.TrimSuffix(strings.ToLower(name), ".") != l.name {
		return nil
	}
	// Judged on every use: a box without a clock starts in the past.
	if now.After(l.cert.Leaf.NotAfter) || now.Before(l.cert.Leaf.NotBefore) {
		return nil
	}
	return l.cert
}

// Allows reports whether name is the proven name of this box.
func (l *Live) Allows(name string) bool { return l.For(name) != nil }
