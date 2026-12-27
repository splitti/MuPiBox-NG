package certificate

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeUnits struct {
	calls   []string
	running bool
}

func (f *fakeUnits) Available() bool              { return true }
func (f *fakeUnits) Running(context.Context) bool { return f.running }
func (f *fakeUnits) Start(_ context.Context, mode string) error {
	f.calls = append(f.calls, "start "+mode)
	return nil
}
func (f *fakeUnits) Timer(_ context.Context, on bool) error {
	f.calls = append(f.calls, map[bool]string{true: "timer on", false: "timer off"}[on])
	return nil
}

func setup(t *testing.T) (*Controller, *fakeUnits) {
	units := &fakeUnits{}
	return &Controller{ConfigDir: t.TempDir(), LiveDir: t.TempDir(), Services: units}, units
}

func valid() Settings {
	return Settings{FQDN: "mupibox.example.org", Provider: "inwx", TermsAccepted: true, Credentials: map[string]string{"username": "box", "password": "geheim-1234", "totp_secret": "jbsw y3dp ehpk 3pxp"}}
}

func (c *Controller) report(t *testing.T, value any) {
	t.Helper()
	raw, _ := json.Marshal(value)
	if err := os.WriteFile(filepath.Join(c.LiveDir, "status.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsAreCheckedBeforeAnythingIsStored(t *testing.T) {
	for name, change := range map[string]func(*Settings){
		"no name":                 func(s *Settings) { s.FQDN = "" },
		"single label":            func(s *Settings) { s.FQDN = "mupibox" },
		"address":                 func(s *Settings) { s.FQDN = "192.168.1.5" },
		"wildcard":                func(s *Settings) { s.FQDN = "*.example.org" },
		"URL":                     func(s *Settings) { s.FQDN = "https://mupibox.example.org" },
		"local":                   func(s *Settings) { s.FQDN = "mupibox.local" },
		"router":                  func(s *Settings) { s.FQDN = "mupibox.fritz.box" },
		"umlaut":                  func(s *Settings) { s.FQDN = "müpi.example.org" },
		"unknown provider":        func(s *Settings) { s.Provider = "exec" },
		"terms":                   func(s *Settings) { s.TermsAccepted = false },
		"no password":             func(s *Settings) { delete(s.Credentials, "password") },
		"foreign credential":      func(s *Settings) { s.Credentials["LEGO_DEBUG"] = "1" },
		"line break":              func(s *Settings) { s.Credentials["password"] = "a\nb" },
		"code instead of secret":  func(s *Settings) { s.Credentials["totp_secret"] = "123456" },
		"delegation not possible": func(s *Settings) { s.DelegateZone = "family.dedyn.io" },
		"delegation inside": func(s *Settings) {
			s.Provider, s.DelegateZone, s.Credentials = "desec", "example.org", map[string]string{"token": "x"}
		},
	} {
		c, units := setup(t)
		s := valid()
		change(&s)
		if _, err := c.Update(t.Context(), s); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "geheim") {
			t.Errorf("%s: credential in %q", name, err)
		}
		if files, _ := os.ReadDir(c.ConfigDir); len(files) != 0 || units.calls != nil {
			t.Errorf("%s: stored %v, called %v", name, files, units.calls)
		}
	}
}

func TestLifecycle(t *testing.T) {
	c, units := setup(t)
	ctx := t.Context()
	s, err := c.Status(ctx)
	if err != nil || s.Configured || units.calls != nil {
		t.Fatalf("a box that never used it: %+v %v %v", s, err, units.calls)
	}
	in := valid()
	in.FQDN = " MuPiBox.Example.org. "
	if s, err = c.Update(ctx, in); err != nil || s.FQDN != "mupibox.example.org" || s.Enabled || units.calls != nil {
		t.Fatalf("saving goes online or switches on: %+v %v %v", s, err, units.calls)
	}
	if raw, _ := json.Marshal(s); strings.Contains(string(raw), "geheim") || strings.Contains(string(raw), "JBSWY") || strings.Join(s.Stored, " ") != "password totp_secret username" {
		t.Fatalf("status: %s", raw)
	}
	path := filepath.Join(c.ConfigDir, "config.json")
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	if _, err = c.Enable(ctx, true); err == nil {
		t.Fatal("enabled without a test")
	}
	f, _ := c.load()
	if f.Credentials["totp_secret"] != "JBSWY3DPEHPK3PXP" {
		t.Errorf("secret %q", f.Credentials["totp_secret"])
	}
	if s, err = c.Test(ctx); err != nil || !s.Running || strings.Join(units.calls, ",") != "start test" {
		t.Fatalf("%+v %v %v", s, err, units.calls)
	}
	units.running = true
	if _, err = c.Update(ctx, valid()); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	units.running, units.calls = false, nil
	c.report(t, map[string]any{"test": Attempt{OK: true, Revision: "older"}})
	if _, err = c.Enable(ctx, true); err == nil {
		t.Fatal("enabled with the test of other settings")
	}
	c.report(t, map[string]any{"test": Attempt{OK: true, Revision: f.Revision}})
	if s, err = c.Enable(ctx, true); err != nil || !s.Enabled || strings.Join(units.calls, ",") != "timer on,start issue" {
		t.Fatalf("%+v %v %v", s, err, units.calls)
	}

	// New password, same name: stays in use, but counts as untested. Empty
	// fields keep what is stored.
	units.calls = nil
	in = valid()
	in.Credentials = map[string]string{"password": "neu-5678"}
	if s, err = c.Update(ctx, in); err != nil || !s.Enabled || s.Tested || units.calls != nil {
		t.Fatalf("%+v %v %v", s, err, units.calls)
	}
	if f, _ = c.load(); f.Credentials["password"] != "neu-5678" || f.Credentials["username"] != "box" {
		t.Error("credentials not merged")
	}
	// Unchanged settings keep their test result.
	c.report(t, map[string]any{"test": Attempt{OK: true, Revision: f.Revision}})
	if s, _ = c.Update(ctx, Settings{FQDN: "mupibox.example.org", Provider: "inwx", TermsAccepted: true}); !s.Tested {
		t.Error("test result lost without a change")
	}
	// Another provider must not get the old credentials.
	if _, err = c.Update(ctx, Settings{FQDN: "mupibox.example.org", Provider: "desec", TermsAccepted: true}); err == nil {
		t.Error("credentials of another provider reused")
	}
	// Another name: the old certificate is withdrawn.
	in = valid()
	in.FQDN = "box.example.org"
	if s, err = c.Update(ctx, in); err != nil || s.Enabled || strings.Join(units.calls, ",") != "timer off,start auto" {
		t.Fatalf("%+v %v %v", s, err, units.calls)
	}
	units.calls = nil
	if s, err = c.Remove(ctx); err != nil || s.Configured || strings.Join(units.calls, ",") != "timer off,start auto" {
		t.Fatalf("%+v %v %v", s, err, units.calls)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "neu-") || strings.Contains(string(raw), "example") {
		t.Errorf("left: %s", raw)
	}
}

func TestDelegation(t *testing.T) {
	c, _ := setup(t)
	s, err := c.Update(t.Context(), Settings{FQDN: "mupibox.example.org", Provider: "desec", DelegateZone: "family.dedyn.io", TermsAccepted: true, Credentials: map[string]string{"token": "abcd"}})
	if err != nil || s.DelegateSource != "_acme-challenge.mupibox.example.org." || s.DelegateTarget != "_acme-challenge.mupibox-example-org.family.dedyn.io." {
		t.Fatalf("%+v %v", s, err)
	}
}

// Both programs are built separately; this file is what they agree on.
func TestContractWithTheHelper(t *testing.T) {
	want, err := os.ReadFile("../../cmd/mupibox-acme/testdata/config.json")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(file{Enabled: true, Revision: "0011223344556677", Settings: Settings{FQDN: "mupibox.example.org", Provider: "desec", DelegateZone: "family.example.net", TermsAccepted: true, Credentials: map[string]string{"token": "synthetic-token"}}})
	var a, b map[string]any
	if json.Unmarshal(want, &a) != nil || json.Unmarshal(got, &b) != nil {
		t.Fatal("not JSON")
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if string(x) != string(y) {
		t.Errorf("helper reads %s\nagent writes %s", x, y)
	}
	helper, _ := os.ReadFile("../../cmd/mupibox-acme/provider.go")
	for _, p := range Providers {
		if !strings.Contains(string(helper), `case "`+p.ID+`":`) {
			t.Errorf("helper does not know %s", p.ID)
		}
		for _, name := range append(p.Required, p.Optional...) {
			if !strings.Contains(string(helper), `c.Credentials["`+name+`"]`) {
				t.Errorf("helper does not use %s", name)
			}
		}
	}
}

func writePair(t *testing.T, path, name string, from, to time.Time) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: from, NotAfter: to}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := x509.MarshalPKCS8PrivateKey(key)
	data := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	if err := os.WriteFile(path+".new", data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
}

func TestLiveFollowsTheFile(t *testing.T) {
	now := time.Now()
	l := &Live{Path: filepath.Join(t.TempDir(), "certificate.pem"), Now: func() time.Time { return now }}
	if l.Allows("mupibox.example.org") || (*Live)(nil).Allows("x") {
		t.Fatal("without a certificate")
	}
	start := now.Add(time.Hour)
	writePair(t, l.Path, "mupibox.example.org", start, start.AddDate(0, 0, 90))
	now = now.Add(recheck)
	if l.Allows("mupibox.example.org") {
		t.Error("used before it is valid")
	}
	now = start.Add(time.Minute) // the clock has been set
	for name, want := range map[string]bool{"mupibox.example.org": true, "MuPiBox.example.org.": true, "www.example.org": false, "example.org": false, "192.168.1.5": false, "": false} {
		if l.Allows(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
	first := l.For("mupibox.example.org")
	writePair(t, l.Path, "mupibox.example.org", start, start.AddDate(0, 0, 90))
	now = now.Add(recheck)
	if second := l.For("mupibox.example.org"); second == nil || second == first {
		t.Error("renewal not picked up")
	}
	now = start.AddDate(0, 0, 91)
	if l.Allows("mupibox.example.org") {
		t.Error("used after it expired")
	}
	now = start.Add(time.Hour)
	_ = os.WriteFile(l.Path, []byte("broken"), 0o600)
	_ = os.Chtimes(l.Path, now, now)
	if l.Allows("mupibox.example.org") {
		t.Error("broken file used")
	}
}

func TestLiveWhileTheFileChanges(t *testing.T) {
	const name = "mupibox.example.org"
	base := time.Now()
	var mu sync.Mutex
	step := 0
	l := &Live{Path: filepath.Join(t.TempDir(), "certificate.pem"), Now: func() time.Time { // every look re-reads
		mu.Lock()
		defer mu.Unlock()
		step++
		return base.Add(time.Duration(step) * recheck)
	}}
	writePair(t, l.Path, name, base, base.AddDate(5, 0, 0))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 200 {
				if cert := l.For(name); cert == nil || cert.PrivateKey == nil {
					t.Error("gap while the certificate is replaced")
					return
				}
				l.Allows("other.example.org")
			}
		})
	}
	for range 20 {
		writePair(t, l.Path, name, base, base.AddDate(5, 0, 0))
	}
	wg.Wait()
}
