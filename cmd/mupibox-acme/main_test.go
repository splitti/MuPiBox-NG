package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type testCA struct {
	t    *testing.T
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newCA(t *testing.T) testCA {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, NotBefore: time.Unix(0, 0), NotAfter: time.Now().AddDate(20, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return testCA{t, cert, key}
}

func (ca testCA) pool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	return pool
}

func (ca testCA) issue(from time.Time, change func(*x509.Certificate)) pair {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"mupibox.example.org"}, NotBefore: from, NotAfter: from.AddDate(0, 0, 90), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if change != nil {
		change(template)
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		ca.t.Fatal(err)
	}
	raw, _ := x509.MarshalPKCS8PrivateKey(key)
	return pair{pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})}
}

func TestDueProtectsTheLimits(t *testing.T) {
	ca, now, c := newCA(t), time.Now(), config{FQDN: "mupibox.example.org"}
	failed := func(ago time.Duration, failures int, code string) result {
		return result{Failures: failures, Issue: &attempt{At: now.Add(-ago).Unix(), Code: code}}
	}
	fresh, old, last := ca.issue(now.AddDate(0, 0, -10), nil), ca.issue(now.AddDate(0, 0, -61), nil), ca.issue(now.AddDate(0, 0, -86), nil)
	for name, test := range map[string]struct {
		mode    string
		result  result
		current pair
		want    bool
	}{
		"first":                             {"auto", result{}, pair{}, true},
		"valid long enough":                 {"auto", result{}, fresh, false},
		"valid long enough, by hand":        {"issue", result{}, fresh, false},
		"last third":                        {"auto", result{}, old, true},
		"by hand right after a failure":     {"issue", failed(time.Minute, 1, codeProvider), pair{}, false},
		"by hand a while after a failure":   {"issue", failed(11*time.Minute, 1, codeProvider), pair{}, true},
		"timer after one failure":           {"auto", failed(5*time.Hour, 1, codeProvider), pair{}, false},
		"timer six hours later":             {"auto", failed(7*time.Hour, 1, codeProvider), pair{}, true},
		"timer after many failures":         {"auto", failed(6*24*time.Hour, 30, codeProvider), pair{}, false},
		"timer a week later":                {"auto", failed(8*24*time.Hour, 30, codeProvider), pair{}, true},
		"close to expiry at least daily":    {"auto", failed(25*time.Hour, 30, codeProvider), last, true},
		"CA asked to wait, also by hand":    {"issue", failed(time.Hour, 1, codeRateLimit), pair{}, false},
		"shut down in the middle":           {"auto", failed(11*time.Minute, 0, codeInterrupted), pair{}, true},
		"clock went back":                   {"auto", failed(-100*time.Hour, 30, codeProvider), pair{}, true},
		"name changed since":                {"auto", result{Issue: &attempt{OK: true, At: now.Unix()}}, ca.issue(now, func(c *x509.Certificate) { c.DNSNames[0] = "old.example.org" }), true},
		"clock before the certificate":      {"auto", result{Issue: &attempt{OK: true}}, ca.issue(now.AddDate(0, 0, 1), nil), true},
		"succeeded but certificate is gone": {"auto", result{Issue: &attempt{OK: true, At: now.Unix()}}, pair{}, true},
	} {
		if got, why := due(test.mode, c, test.result, test.current, now); got != test.want {
			t.Errorf("%s: due=%v (%s)", name, got, why)
		}
	}
}

func TestPublishAcceptsOnlyAMatchingTrustedCertificate(t *testing.T) {
	ca, other, now := newCA(t), newCA(t), time.Now()
	oldRoots, oldGroup := publicRoots, webGroup
	defer func() { publicRoots, webGroup = oldRoots, oldGroup }()
	publicRoots, webGroup = ca.pool(), func() (int, error) { return os.Getgid(), nil }
	good := ca.issue(now.Add(-time.Hour), nil)
	mixed := pair{good.cert, ca.issue(now, nil).key}
	for name, test := range map[string]struct {
		change func(b box, c *config)
		pair   pair
		live   bool
	}{
		"good":            {nil, good, true},
		"switched off":    {func(_ box, c *config) { c.Enabled = false }, good, false},
		"removed":         {func(_ box, c *config) { *c = config{} }, good, false},
		"staging CA":      {nil, other.issue(now.Add(-time.Hour), nil), false},
		"expired":         {nil, ca.issue(now.AddDate(0, 0, -91), nil), false},
		"not yet valid":   {nil, ca.issue(now.Add(time.Hour), nil), false},
		"other name":      {nil, ca.issue(now.Add(-time.Hour), func(c *x509.Certificate) { c.DNSNames[0] = "bank.example.org" }), false},
		"additional name": {nil, ca.issue(now.Add(-time.Hour), func(c *x509.Certificate) { c.DNSNames = append(c.DNSNames, "bank.example.org") }), false},
		"additional URI":  {nil, ca.issue(now.Add(-time.Hour), func(c *x509.Certificate) { c.URIs = []*url.URL{{Scheme: "https", Host: "x"}} }), false},
		"foreign key":     {nil, mixed, false},
		"link": {func(b box, _ *config) {
			real := filepath.Join(b.t.TempDir(), "secret")
			_ = os.WriteFile(real, good.join(), 0o600)
			_ = os.Remove(filepath.Join(b.state, pairFile))
			_ = os.Symlink(real, filepath.Join(b.state, pairFile))
		}, good, false},
		"pipe": {func(b box, _ *config) {
			_ = os.Remove(filepath.Join(b.state, pairFile))
			_ = mkfifo(filepath.Join(b.state, pairFile))
		}, good, false},
		"huge": {func(b box, _ *config) {
			_ = os.WriteFile(filepath.Join(b.state, pairFile), append(good.join(), make([]byte, maxFile)...), 0o600)
		}, good, false},
	} {
		t.Run(name, func(t *testing.T) {
			b, c := newBox(t), settings("desec")
			// Something is already being served: it must go or stay correctly.
			_ = os.Mkdir(b.out, 0o700)
			_ = os.WriteFile(filepath.Join(b.out, pairFile), other.issue(now, nil).join(), 0o600)
			_ = os.WriteFile(filepath.Join(b.state, pairFile), test.pair.join(), 0o600)
			_ = writeJSON(filepath.Join(b.state, resultFile), result{Issue: &attempt{OK: true, At: now.Unix()}}, 0o600, -1)
			if test.change != nil {
				test.change(b, &c)
			}
			if err := writeJSON(b.settings, c, 0o600, -1); err != nil {
				t.Fatal(err)
			}
			if err := publish(b.settings, b.state, b.out, now); err != nil {
				t.Fatal(err)
			}
			var s status
			if err := readJSON(filepath.Join(b.out, "status.json"), &s); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(filepath.Join(b.out, pairFile))
			if (s.Live != nil) != test.live || (err == nil) != test.live {
				t.Errorf("live=%v file=%v", s.Live, err)
			}
			if !test.live && c.Enabled && s.Issue != nil && s.Issue.OK && name != "link" && name != "pipe" && name != "huge" {
				t.Error("reported as working")
			}
		})
	}
	t.Run("a bad renewal keeps the old one", func(t *testing.T) {
		b := newBox(t)
		_ = os.Mkdir(b.out, 0o700)
		_ = os.WriteFile(filepath.Join(b.out, pairFile), good.join(), 0o600)
		_ = os.WriteFile(filepath.Join(b.state, pairFile), other.issue(now, nil).join(), 0o600)
		_ = writeJSON(b.settings, settings("desec"), 0o600, -1)
		if err := publish(b.settings, b.state, b.out, now); err != nil {
			t.Fatal(err)
		}
		if raw, _ := os.ReadFile(filepath.Join(b.out, pairFile)); string(raw) != string(good.join()) {
			t.Error("working certificate lost")
		}
	})
}

func TestRemovingForgetsEverything(t *testing.T) {
	b := newBox(t)
	for _, name := range []string{"account-staging.json", "account-production.json", resultFile, pairFile} {
		_ = os.WriteFile(filepath.Join(b.state, name), []byte("{}"), 0o600)
	}
	if err := os.WriteFile(b.settings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), "auto", b.settings, b.state, time.Now()); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(b.state); len(left) != 1 || left[0].Name() != "lock" {
		t.Errorf("left: %v", left)
	}
}

func TestOnlyOneRunAtATime(t *testing.T) {
	old := lockWait
	defer func() { lockWait = old }()
	b := newBox(t)
	left := filepath.Join(b.state, resultFile)
	_ = os.WriteFile(left, []byte("{}"), 0o600)
	_ = os.WriteFile(b.settings, []byte("{}"), 0o600) // "removed": deletes the result
	held, err := lock(t.Context(), b.state)
	if err != nil || held == nil {
		t.Fatal(held, err)
	}
	lockWait = 300 * time.Millisecond
	if err := run(t.Context(), "auto", b.settings, b.state, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err != nil {
		t.Fatal("touched the files of the other run")
	}
	lockWait = time.Minute
	time.AfterFunc(300*time.Millisecond, func() { held.Close() })
	if err := run(t.Context(), "auto", b.settings, b.state, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Fatal("did not go on after the other run")
	}
}

func TestRunNeedsConsentAndActivation(t *testing.T) {
	old := newProvider
	defer func() { newProvider = old }()
	oldDNS := dnsClient
	defer func() { dnsClient = oldDNS }()
	dnsClient = nil // any attempt to go online would panic
	b, c := newBox(t), settings("desec")
	c.TermsAccepted = false
	_ = writeJSON(b.settings, c, 0o600, -1)
	if err := run(context.Background(), "test", b.settings, b.state, time.Now()); err == nil {
		t.Error("ran without consent")
	}
	c.TermsAccepted, c.Enabled = true, false
	_ = writeJSON(b.settings, c, 0o600, -1)
	if err := run(context.Background(), "auto", b.settings, b.state, time.Now()); err != nil {
		t.Error(err)
	}
}

func TestDelegateTarget(t *testing.T) {
	if got := delegateTarget("mupibox.example.org", "family.dedyn.io"); got != "_acme-challenge.mupibox-example-org.family.dedyn.io." {
		t.Error(got)
	}
	long := strings.Repeat("a", 60) + "." + strings.Repeat("b", 40) + ".example.org"
	a, b := delegateTarget(long, "x.org"), delegateTarget("c"+long[1:], "x.org")
	if label := strings.Split(a, ".")[1]; len(label) > 63 || a == b {
		t.Error(a, b)
	}
}

func TestContractWithTheAgent(t *testing.T) {
	var c config
	if err := readJSON("testdata/config.json", &c); err != nil {
		t.Fatal(err)
	}
	if !c.Enabled || c.FQDN != "mupibox.example.org" || c.Provider != "desec" || c.DelegateZone != "family.example.net" || !c.TermsAccepted || c.Revision == "" || c.Credentials["token"] == "" {
		t.Errorf("%+v", c)
	}
	if got := c.redact("bad synthetic-token\n in header"); got != "bad *** in header" {
		t.Error(got)
	}
	if _, err := newProvider(c); err != nil {
		t.Error(err)
	}
}

func mkfifo(path string) error { return syscall.Mkfifo(path, 0o600) }
