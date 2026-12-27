// Package certificate manages the optional public certificate of the box: the
// settings the administrator enters, and the certificate the web server uses.
// Obtaining it is the work of cmd/mupibox-acme, started by systemd.
package certificate

import (
	"encoding/base32"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"regexp"
	"slices"
	"strings"
)

// Provider lists what a DNS provider needs to log in.
type Provider struct {
	ID       string
	Required []string
	Optional []string
	// Delegate: credentials of this provider can be limited to one record,
	// so it can hold the record for a name that is managed elsewhere.
	Delegate bool
}

var Providers = []Provider{
	{ID: "desec", Required: []string{"token"}, Delegate: true},
	{ID: "inwx", Required: []string{"username", "password"}, Optional: []string{"totp_secret"}},
	{ID: "cloudflare", Required: []string{"token"}},
	{ID: "hetzner", Required: []string{"token"}},
	{ID: "netcup", Required: []string{"token"}},
}

func providerByID(id string) (Provider, bool) {
	i := slices.IndexFunc(Providers, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return Provider{}, false
	}
	return Providers[i], true
}

// Settings is what the administrator enters. Credentials are write-only: they
// go to the system agent and never come back.
type Settings struct {
	FQDN          string            `json:"fqdn"`
	Provider      string            `json:"provider"`
	DelegateZone  string            `json:"delegate_zone,omitempty"`
	TermsAccepted bool              `json:"terms_accepted"`
	Credentials   map[string]string `json:"credentials,omitempty"`
}

// file is the contract with cmd/mupibox-acme (testdata/config.json there).
type file struct {
	Enabled bool `json:"enabled"`
	Settings
	Revision string `json:"revision,omitempty"`
}

// fault names a mistake by the key of its translation in the Admin.
func fault(code string) error { return errors.New("certificate_error_" + code) }

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Names nobody can prove to own. fritz.box belongs to a third party.
var private = []string{"local", "localhost", "lan", "home", "internal", "intranet", "corp", "arpa", "test", "example", "invalid", "onion", "fritz.box"}

func domain(name string) (string, error) {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	labels := strings.Split(name, ".")
	if len(labels) < 2 || len(name) > 200 || net.ParseIP(name) != nil {
		return "", fault("name")
	}
	for _, l := range labels {
		if !label.MatchString(l) {
			return "", fault("name")
		}
	}
	for _, suffix := range private {
		if name == suffix || strings.HasSuffix(name, "."+suffix) {
			return "", fault("private_name")
		}
	}
	return name, nil
}

// clean validates s against what is stored. Credentials left empty keep their
// stored value, but only for the same provider.
func (s Settings) clean(old Settings) (Settings, error) {
	var err error
	out := Settings{Provider: s.Provider, TermsAccepted: s.TermsAccepted, Credentials: map[string]string{}}
	if out.FQDN, err = domain(s.FQDN); err != nil {
		return out, err
	}
	provider, ok := providerByID(s.Provider)
	if !ok {
		return out, fault("provider")
	}
	if strings.TrimSpace(s.DelegateZone) != "" {
		if !provider.Delegate {
			return out, fault("provider")
		}
		if out.DelegateZone, err = domain(s.DelegateZone); err != nil {
			return out, err
		}
		if out.FQDN == out.DelegateZone || strings.HasSuffix(out.FQDN, "."+out.DelegateZone) {
			return out, fault("delegate_inside")
		}
	}
	if !s.TermsAccepted {
		return out, fault("terms")
	}
	known := append(slices.Clone(provider.Required), provider.Optional...)
	for name := range s.Credentials {
		if !slices.Contains(known, name) {
			return out, fault("credential")
		}
	}
	for _, name := range known {
		value := strings.TrimSpace(s.Credentials[name])
		if value == "" && old.Provider == s.Provider {
			value = old.Credentials[name]
		}
		if value == "" {
			if slices.Contains(provider.Required, name) {
				return out, fault("credentials_missing")
			}
			continue
		}
		if len(value) > 512 || strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return out, fault("credential")
		}
		if name == "totp_secret" {
			value = strings.TrimRight(strings.ToUpper(strings.Join(strings.Fields(value), "")), "=")
			if _, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(value); err != nil {
				return out, fault("totp")
			}
		}
		out.Credentials[name] = value
	}
	return out, nil
}

// delegateTarget has to match cmd/mupibox-acme/config.go.
func delegateTarget(fqdn, zone string) string {
	name := strings.ReplaceAll(fqdn, ".", "-")
	if len(name) > 63 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(fqdn))
		name = strings.TrimRight(name[:54], "-") + fmt.Sprintf("-%08x", h.Sum32())
	}
	return "_acme-challenge." + name + "." + zone + "."
}
