package server

// Home servers often have a certificate of their own. The parent compares its
// fingerprint with the one the browser shows and confirms it; from then on
// exactly this certificate is accepted for this address, and no other.

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var errPinnedCertificate = errors.New("certificate is not the confirmed one")

var fingerprintPattern = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)

// certificateRefused tells a certificate problem from a server that is away.
func certificateRefused(err error) bool {
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	return errors.As(err, &unknown) || errors.As(err, &hostname) || errors.As(err, &invalid) || errors.Is(err, errPinnedCertificate)
}

// certificateFingerprint is the SHA-256 of a certificate, written like
// browsers show it.
func certificateFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":")
}

// pinnedTLS accepts the certificate with this fingerprint only. The usual
// checks are replaced by it, also on resumed connections.
func pinnedTLS(fingerprint string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, // checked below
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 || certificateFingerprint(state.PeerCertificates[0].Raw) != fingerprint {
				return errPinnedCertificate
			}
			return nil
		}}
}

// serverFingerprint reads the certificate of an https address. Nothing but the
// handshake is sent.
func serverFingerprint(ctx context.Context, address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", errors.New("not an https address")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second},
		Config: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, ServerName: u.Hostname()}} // only read, never used for data
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	certificates := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certificates) == 0 {
		return "", errors.New("no certificate")
	}
	return certificateFingerprint(certificates[0].Raw), nil
}
