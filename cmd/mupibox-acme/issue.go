package main

import (
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/go-acme/lego/v5/acme"
	"github.com/go-acme/lego/v5/certcrypto"
	"github.com/go-acme/lego/v5/certificate"
	"github.com/go-acme/lego/v5/challenge/dns01"
	"github.com/go-acme/lego/v5/lego"
	"github.com/go-acme/lego/v5/registration"
)

// Fixed on purpose: the administration cannot name another CA.
var directories = map[string]string{
	"staging":    lego.DirectoryURLLetsEncryptStaging,
	"production": lego.DirectoryURLLetsEncrypt,
}

// Replaced by tests, which run against a CA and name servers of their own.
var (
	clientConfig = func(user registration.User) *lego.Config { return lego.NewConfig(user) }
	dnsClient    = func() (*dns01.Client, error) {
		// lego would silently fall back to public resolvers.
		if _, err := os.Stat("/etc/resolv.conf"); err != nil {
			return nil, err
		}
		return dns01.NewClient(nil), nil
	}
)

// runTime leaves room below TimeoutStartSec= of the unit for removing the
// record. The slowest provider may need 15 minutes to publish it.
const runTime = 20 * time.Minute

type account struct {
	Key          string                `json:"key"`
	Registration *acme.ExtendedAccount `json:"registration,omitempty"`
	signer       crypto.Signer
}

func (a *account) GetEmail() string                       { return "" }
func (a *account) GetRegistration() *acme.ExtendedAccount { return a.Registration }
func (a *account) GetPrivateKey() crypto.Signer           { return a.signer }

// loadAccount keeps one account per CA. An unreadable one is replaced.
func loadAccount(path string) (*account, error) {
	var a account
	if err := readJSON(path, &a); err == nil {
		if a.signer, err = certcrypto.ParsePEMPrivateKey([]byte(a.Key)); err == nil {
			return &a, nil
		}
	}
	key, err := certcrypto.GeneratePrivateKey(certcrypto.EC256)
	if err != nil {
		return nil, err
	}
	a = account{Key: string(certcrypto.PEMEncode(key)), signer: key}
	return &a, writeJSON(path, a, 0o600, -1)
}

type pair struct{ cert, key []byte }

// obtain runs one complete order. It returns the pair without judging it.
func obtain(outer context.Context, c config, dir, environment string) (result pair, err error) {
	ctx, cancel := context.WithTimeout(outer, runTime)
	defer cancel()
	defer func() {
		if err != nil && outer.Err() != nil {
			err = &failure{codeInterrupted, err}
		}
	}()
	client, err := dnsClient()
	if err != nil {
		return result, fail(codeNetwork, "no DNS resolver configured: %w", err)
	}
	dns01.SetDefaultClient(client)
	user, err := loadAccount(filepath.Join(dir, "account-"+environment+".json"))
	if err != nil {
		return result, fail(codeInternal, "account: %w", err)
	}
	conf := clientConfig(user)
	conf.CADirURL, conf.UserAgent = directories[environment], "mupibox-ng"
	acmeClient, err := lego.NewClient(conf)
	if err != nil {
		return result, classify(codeCA, err)
	}
	if user.Registration == nil {
		if user.Registration, err = acmeClient.Registration.Register(ctx, registration.RegisterOptions{TermsOfServiceAgreed: c.TermsAccepted}); err != nil {
			return result, classify(codeCA, err)
		}
		if err := writeJSON(filepath.Join(dir, "account-"+environment+".json"), user, 0o600, -1); err != nil {
			return result, fail(codeInternal, "account: %w", err)
		}
		// The client reads the account address only when it is created.
		if acmeClient, err = lego.NewClient(conf); err != nil {
			return result, classify(codeCA, err)
		}
	}
	inner, err := newProvider(c)
	if err != nil {
		return result, fail(codeConfig, "%w", err)
	}
	g := &guard{inner: inner, conf: c, code: codeCA}
	// Last resort if lego returns without having cleaned up.
	defer g.cleanUp()
	// Only the zone's own name servers count, as for the CA. The resolver of
	// the home network may still remember that the record did not exist.
	if err := acmeClient.Challenge.SetDNS01Provider(g, dns01.WrapPreCheck(g.visible), dns01.DisableRecursiveNSsPropagationRequirement()); err != nil {
		return result, fail(codeInternal, "%w", err)
	}
	got, err := acmeClient.Certificate.Obtain(ctx, certificate.ObtainRequest{Domains: []string{c.FQDN}, KeyType: certcrypto.EC256, Bundle: true})
	if err != nil {
		return result, classify(g.code, err)
	}
	return pair{got.Certificate, got.PrivateKey}, nil
}

func classify(code string, err error) error {
	var problem *acme.ProblemDetails
	var limited *acme.RateLimitedError
	var netErr net.Error
	var urlErr *url.Error
	switch {
	case errors.As(err, &limited) || errors.As(err, &problem) && problem.Type == acme.RateLimitedErrorType:
		code = codeRateLimit
	case errors.As(err, &problem):
		code = codeCA
	case code != codePropagation && (errors.As(err, &urlErr) || errors.As(err, &netErr)):
		code = codeNetwork
	}
	return &failure{code, err}
}

// check accepts exactly one certificate for exactly this name with its own
// key. roots nil skips the chain, for the staging CA nobody trusts.
func (p pair) check(fqdn string, now time.Time, roots *x509.CertPool, trusted bool) (*x509.Certificate, error) {
	both, err := tls.X509KeyPair(p.cert, p.key)
	if err != nil {
		return nil, err
	}
	leaf := both.Leaf
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != fqdn || len(leaf.IPAddresses)+len(leaf.URIs)+len(leaf.EmailAddresses) != 0 {
		return nil, fmt.Errorf("certificate is not for %s only", fqdn)
	}
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, fmt.Errorf("certificate is valid from %s to %s", leaf.NotBefore.Format(time.RFC3339), leaf.NotAfter.Format(time.RFC3339))
	}
	if !trusted {
		return leaf, nil
	}
	pool := x509.NewCertPool()
	for _, der := range both.Certificate[1:] {
		if c, err := x509.ParseCertificate(der); err == nil {
			pool.AddCert(c)
		}
	}
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: fqdn, Roots: roots, Intermediates: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return leaf, err
}

// Certificate and key travel in one file, so that they always match.
func (p pair) join() []byte { return append(append([]byte{}, p.key...), p.cert...) }

func split(raw []byte) (p pair) {
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		if block.Type == "CERTIFICATE" {
			p.cert = append(p.cert, pem.EncodeToMemory(block)...)
		} else if p.key == nil {
			p.key = pem.EncodeToMemory(block)
		}
	}
	return p
}
