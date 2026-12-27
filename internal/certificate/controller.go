package certificate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// Attempt is the outcome of a run; Code selects the translated explanation.
type Attempt struct {
	OK       bool   `json:"ok"`
	At       int64  `json:"at"`
	Revision string `json:"revision,omitempty"`
	Code     string `json:"code,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type LiveInfo struct {
	FQDN      string `json:"fqdn"`
	NotBefore int64  `json:"not_before"`
	NotAfter  int64  `json:"not_after"`
	Issuer    string `json:"issuer"`
}

// Status never contains a credential, only which ones are stored.
type Status struct {
	Available      bool      `json:"available"`
	Configured     bool      `json:"configured"`
	Enabled        bool      `json:"enabled"`
	Running        bool      `json:"running"`
	Tested         bool      `json:"tested"` // these very settings passed a test run
	FQDN           string    `json:"fqdn,omitempty"`
	Provider       string    `json:"provider,omitempty"`
	DelegateZone   string    `json:"delegate_zone,omitempty"`
	DelegateSource string    `json:"delegate_source,omitempty"`
	DelegateTarget string    `json:"delegate_target,omitempty"`
	TermsAccepted  bool      `json:"terms_accepted"`
	Stored         []string  `json:"stored_credentials,omitempty"`
	Test           *Attempt  `json:"test,omitempty"`
	Issue          *Attempt  `json:"issue,omitempty"`
	Live           *LiveInfo `json:"live,omitempty"`
}

// Services starts and stops the units; the agent provides systemd.
type Services interface {
	Available() bool
	Running(ctx context.Context) bool
	Start(ctx context.Context, mode string) error // test, issue or auto
	Timer(ctx context.Context, enabled bool) error
}

// Controller runs in the system agent. ConfigDir is readable by root only.
type Controller struct {
	ConfigDir, LiveDir string
	Services           Services

	mu      sync.Mutex
	started bool
}

var ErrBusy = fault("busy")

func (c *Controller) load() (file, error) {
	var f file
	raw, err := os.ReadFile(filepath.Join(c.ConfigDir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &f)
	}
	return f, err
}

func (c *Controller) save(f file) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	path := filepath.Join(c.ConfigDir, "config.json")
	tmp, err := os.CreateTemp(c.ConfigDir, ".config-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (c *Controller) status(ctx context.Context, f file) Status {
	s := Status{Available: c.Services.Available(), Configured: f.FQDN != "", Enabled: f.Enabled, FQDN: f.FQDN, Provider: f.Provider, DelegateZone: f.DelegateZone, TermsAccepted: f.TermsAccepted}
	if !s.Configured {
		return s
	}
	s.Running = c.Services.Running(ctx)
	s.Stored = slices.Sorted(maps.Keys(f.Credentials))
	if f.DelegateZone != "" {
		s.DelegateSource, s.DelegateTarget = "_acme-challenge."+f.FQDN+".", delegateTarget(f.FQDN, f.DelegateZone)
	}
	var result struct {
		Test  *Attempt  `json:"test"`
		Issue *Attempt  `json:"issue"`
		Live  *LiveInfo `json:"live"`
	}
	if in, err := os.Open(filepath.Join(c.LiveDir, "status.json")); err == nil {
		defer in.Close()
		if json.NewDecoder(io.LimitReader(in, 64<<10)).Decode(&result) == nil {
			// Results of earlier settings would only confuse.
			if result.Test != nil && result.Test.Revision == f.Revision {
				s.Test, s.Tested = result.Test, result.Test.OK
			}
			if result.Live != nil && result.Live.FQDN == f.FQDN {
				s.Live, s.Issue = result.Live, result.Issue
			} else if result.Issue != nil && result.Issue.Revision == f.Revision {
				s.Issue = result.Issue
			}
		}
	}
	return s
}

func (c *Controller) Status(ctx context.Context) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, err := c.load()
	return c.status(ctx, f), err
}

// change runs one modification while nothing else is going on.
func (c *Controller) change(ctx context.Context, apply func(*file) error) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.Services.Available() {
		return Status{}, fault("unavailable")
	}
	f, err := c.load()
	if err != nil {
		return Status{}, err
	}
	if c.Services.Running(ctx) {
		return c.status(ctx, f), ErrBusy
	}
	c.started = false
	if err := apply(&f); err != nil {
		return Status{}, err
	}
	s := c.status(ctx, f)
	// The unit may still be waiting for the network.
	s.Running = s.Running || s.Configured && c.started
	return s, nil
}

func (c *Controller) start(ctx context.Context, mode string) error {
	err := c.Services.Start(ctx, mode)
	c.started = err == nil
	return err
}

func newRevision() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// Update stores the settings without going online. A certificate in use stays
// in use as long as the name is the same.
func (c *Controller) Update(ctx context.Context, s Settings) (Status, error) {
	return c.change(ctx, func(f *file) error {
		next, err := s.clean(f.Settings)
		if err != nil {
			return err
		}
		if next.FQDN == f.FQDN && next.Provider == f.Provider && next.DelegateZone == f.DelegateZone && maps.Equal(next.Credentials, f.Credentials) {
			return nil
		}
		withdraw := f.Enabled && next.FQDN != f.FQDN
		*f = file{Enabled: f.Enabled && !withdraw, Settings: next, Revision: newRevision()}
		if err := c.save(*f); err != nil || !withdraw {
			return err
		}
		return c.off(ctx)
	})
}

// off stops the timer and lets the unit withdraw the certificate, which it
// does without going online when the feature is off.
func (c *Controller) off(ctx context.Context) error {
	return errors.Join(c.Services.Timer(ctx, false), c.start(ctx, "auto"))
}

// Test asks the staging CA of Let's Encrypt; nothing is put to use.
func (c *Controller) Test(ctx context.Context) (Status, error) {
	return c.change(ctx, func(f *file) error {
		if f.FQDN == "" {
			return fault("save_first")
		}
		return c.start(ctx, "test")
	})
}

// Enable requires a passed test of the same settings: mistakes must not use
// up the limits of the real CA.
func (c *Controller) Enable(ctx context.Context, enabled bool) (Status, error) {
	return c.change(ctx, func(f *file) error {
		if enabled && !c.status(ctx, *f).Tested {
			return fault("test_first")
		}
		f.Enabled = enabled
		if err := c.save(*f); err != nil {
			return err
		}
		if !enabled {
			return c.off(ctx)
		}
		return errors.Join(c.Services.Timer(ctx, true), c.start(ctx, "issue"))
	})
}

// Remove forgets the credentials at once; the unit then deletes the
// certificate and the accounts.
func (c *Controller) Remove(ctx context.Context) (Status, error) {
	return c.change(ctx, func(f *file) error {
		*f = file{}
		if err := c.save(*f); err != nil {
			return err
		}
		return c.off(ctx)
	})
}
