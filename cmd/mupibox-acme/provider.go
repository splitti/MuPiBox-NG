package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-acme/lego/v5/challenge"
	"github.com/go-acme/lego/v5/challenge/dns01"
	"github.com/go-acme/lego/v5/providers/dns/cloudflare"
	"github.com/go-acme/lego/v5/providers/dns/desec"
	"github.com/go-acme/lego/v5/providers/dns/hetzner"
	"github.com/go-acme/lego/v5/providers/dns/inwx"
	"github.com/go-acme/lego/v5/providers/dns/netcupv1"
)

// Failure codes: the administration has one translated explanation for each.
const (
	codeConfig      = "config"      // settings incomplete
	codeCNAME       = "cname"       // the delegation record is missing or points elsewhere
	codeProvider    = "provider"    // the DNS provider refused (credentials, zone)
	codePropagation = "propagation" // the record did not become visible in time
	codeRateLimit   = "rate_limit"  // Let's Encrypt asks to wait
	codeCA          = "ca"          // Let's Encrypt refused
	codeNetwork     = "network"     // nothing reachable
	codeCertificate = "certificate" // result failed the final check
	codeInterrupted = "interrupted" // shut down in the middle, not a failure
	codeInternal    = "internal"
)

type failure struct {
	code string
	err  error
}

func (f *failure) Error() string { return f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

func fail(code string, format string, args ...any) error {
	return &failure{code, fmt.Errorf(format, args...)}
}

// newProvider sets every credential explicitly; lego's own environment
// variables are never used.
var newProvider = func(c config) (challenge.Provider, error) {
	switch c.Provider {
	case "inwx":
		conf := inwx.NewDefaultConfig()
		conf.Username, conf.Password, conf.SharedSecret = c.Credentials["username"], c.Credentials["password"], c.Credentials["totp_secret"]
		return inwx.NewDNSProviderConfig(conf)
	case "desec":
		conf := desec.NewDefaultConfig()
		conf.Token = c.Credentials["token"]
		return desec.NewDNSProviderConfig(conf)
	case "cloudflare":
		conf := cloudflare.NewDefaultConfig()
		conf.AuthToken = c.Credentials["token"]
		return cloudflare.NewDNSProviderConfig(conf)
	case "hetzner":
		conf := hetzner.NewDefaultConfig()
		conf.APIToken = c.Credentials["token"]
		return hetzner.NewDNSProviderConfig(conf)
	case "netcup":
		conf := netcupv1.NewDefaultConfig()
		conf.APIKey = c.Credentials["token"]
		return netcupv1.NewDNSProviderConfig(conf)
	}
	return nil, fmt.Errorf("unknown DNS provider %q", c.Provider)
}

const cleanupTime = 90 * time.Second

// guard stands between lego and the DNS provider. It refuses to write
// anywhere but at the one expected name, and removes the record exactly once,
// also when the run is being cancelled.
type guard struct {
	inner challenge.Provider
	conf  config

	mu      sync.Mutex
	pending func()
	code    string
}

func (g *guard) expected() string {
	if g.conf.DelegateZone != "" {
		return delegateTarget(g.conf.FQDN, g.conf.DelegateZone)
	}
	return "_acme-challenge." + g.conf.FQDN + "."
}

func (g *guard) setCode(code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.code = code
}

func (g *guard) Present(ctx context.Context, domain, token, keyAuth string) error {
	if domain != g.conf.FQDN {
		g.setCode(codeInternal)
		return errors.New("unexpected name in the ACME order")
	}
	target := dns01.GetChallengeInfo(ctx, domain, keyAuth).EffectiveFQDN
	if !strings.EqualFold(target, g.expected()) {
		g.setCode(codeCNAME)
		return fmt.Errorf("_acme-challenge.%s leads to %s, expected %s", domain, target, g.expected())
	}
	written := false
	g.mu.Lock()
	// Also after an error: the record may exist although the answer got lost.
	g.pending = func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTime)
		defer cancel()
		if err := g.inner.CleanUp(ctx, domain, token, keyAuth); err != nil && written {
			fmt.Println("mupibox-acme: the DNS record could not be removed")
		}
	}
	g.code = codeProvider
	g.mu.Unlock()
	if err := g.inner.Present(ctx, domain, token, keyAuth); err != nil {
		return err
	}
	written = true
	g.setCode(codePropagation)
	return ctx.Err()
}

// visible wraps lego's check that all name servers of the zone answer with
// the new record. lego keeps polling a cancelled run; this ends it.
func (g *guard) visible(ctx context.Context, _, fqdn, value string, check dns01.PreCheckFunc) (bool, error) {
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	ok, err := check(ctx, fqdn, value)
	if ok && err == nil {
		g.setCode(codeCA)
	}
	return ok, err
}

func (g *guard) CleanUp(context.Context, string, string, string) error {
	g.cleanUp()
	return nil
}

func (g *guard) cleanUp() {
	g.mu.Lock()
	pending := g.pending
	g.pending = nil
	g.mu.Unlock()
	if pending != nil {
		pending()
	}
}

func (g *guard) Timeout() (timeout, interval time.Duration) {
	if p, ok := g.inner.(challenge.ProviderTimeout); ok {
		return p.Timeout()
	}
	return dns01.DefaultPropagationTimeout, dns01.DefaultPollingInterval
}
