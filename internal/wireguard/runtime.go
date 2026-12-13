package wireguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Settings carries an imported secret only on write. It must not be logged.
type Settings struct {
	Config     string     `json:"config,omitempty"`
	Activation Activation `json:"activation"`
	Mode       Mode       `json:"mode"`
	Targets    []string   `json:"targets"`
}

func (s Settings) String() string   { return "WireGuard settings (redacted)" }
func (s Settings) GoString() string { return s.String() }

type Home struct {
	SSID    string `json:"ssid"`
	Gateway string `json:"gateway"`
	MAC     string `json:"mac"`
}

func (h Home) valid() bool {
	ip, e := netip.ParseAddr(h.Gateway)
	mac, merr := net.ParseMAC(h.MAC)
	return e == nil && ip.IsValid() && merr == nil && len(mac) == 6
}

type persisted struct {
	Settings
	Homes []Home `json:"homes"`
}
type Status struct {
	Configured          bool       `json:"configured"`
	Activation          Activation `json:"activation"`
	Mode                Mode       `json:"mode"`
	Targets             []string   `json:"targets"`
	Homes               []Home     `json:"homes"`
	State               string     `json:"state"`
	Available           bool       `json:"available"`
	Handshake           int64      `json:"handshake"`
	Received            uint64     `json:"received"`
	Sent                uint64     `json:"sent"`
	Generation          string     `json:"generation,omitempty"`
	Error               string     `json:"error,omitempty"`
	ExternalInterfaces  []string   `json:"external_interfaces,omitempty"`
	KeyConflict         bool       `json:"key_conflict,omitempty"`
	ExternalCheckFailed bool       `json:"external_check_failed,omitempty"`
}
type Network struct {
	Fingerprint string
	Home        Home
	Device      string
	Gateway     netip.Addr
}
type Stats struct {
	Handshake      int64
	Received, Sent uint64
}
type Driver interface {
	Available() bool
	Network(context.Context) (Network, error)
	Up(context.Context, Config, []netip.Prefix, Network) error
	Down(context.Context) error
	Stats(context.Context) (Stats, error)
}
type Controller struct {
	mu              sync.Mutex
	dir             string
	driver          Driver
	settings        persisted
	status          Status
	active          bool
	fingerprint     string
	since           time.Time
	lastResolve     time.Time
	nextTry         time.Time
	wake            chan struct{}
	ready           chan struct{}
	startupError    bool
	guardKey        string
	guardKnown      bool
	guardChecked    time.Time
	externalChecked time.Time
	published       atomic.Pointer[Status]
}

func NewController(dir string, driver Driver) *Controller {
	return &Controller{dir: dir, driver: driver, wake: make(chan struct{}, 1), ready: make(chan struct{}), settings: persisted{Settings: Settings{Activation: Disabled, Mode: NASOnly}}}
}
func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}
func (c *Controller) load() error {
	// StateDirectory is provisioned by systemd, owned by root, mode 0700.
	st, err := os.Lstat(c.dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || !ownedByCurrentUser(st) {
		return errors.New("WireGuard state directory unavailable or unsafe")
	}
	path := filepath.Join(c.dir, "client.json")
	f, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !f.Mode().IsRegular() || f.Mode().Perm() != 0600 || !ownedByCurrentUser(f) || f.Size() > 128*1024 {
		return errors.New("unsafe WireGuard state file")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return errors.New("cannot read WireGuard state")
	}
	var saved persisted
	if json.Unmarshal(b, &saved) != nil {
		return errors.New("invalid saved WireGuard state")
	}
	if _, _, err = validateSettings(saved.Settings); err != nil {
		return errors.New("invalid saved WireGuard settings")
	}
	if len(saved.Homes) > 32 {
		return errors.New("invalid trusted network list")
	}
	for _, h := range saved.Homes {
		if !h.valid() {
			return errors.New("invalid trusted network")
		}
	}
	c.settings = saved
	return nil
}
func (c *Controller) save(p persisted) error {
	data, err := json.Marshal(p)
	if err != nil {
		return errors.New("cannot encode WireGuard state")
	}
	st, err := os.Lstat(c.dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || !ownedByCurrentUser(st) {
		return errors.New("WireGuard state directory unavailable or unsafe")
	}
	f, err := os.CreateTemp(c.dir, ".client-")
	if err != nil {
		return errors.New("cannot create WireGuard state")
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return errors.New("cannot write WireGuard state")
	}
	if err = f.Sync(); err != nil {
		return errors.New("cannot sync WireGuard state")
	}
	if err = f.Close(); err != nil {
		return errors.New("cannot close WireGuard state")
	}
	if err = os.Rename(f.Name(), filepath.Join(c.dir, "client.json")); err != nil {
		return errors.New("cannot replace WireGuard state")
	}
	return nil
}
func validateSettings(s Settings) (Config, []netip.Prefix, error) {
	if s.Activation != Disabled && s.Activation != Always && s.Activation != Automatic {
		return Config{}, nil, errors.New("invalid activation")
	}
	if s.Mode != NASOnly {
		return Config{}, nil, errors.New("only NAS mode is currently supported")
	}
	if s.Config == "" {
		if s.Activation == Disabled && len(s.Targets) == 0 {
			return Config{}, nil, nil
		}
		return Config{}, nil, errors.New("import a WireGuard configuration first")
	}
	conf, err := Parse(s.Config)
	if err != nil {
		return Config{}, nil, err
	}
	if len(s.Targets) > 128 {
		return Config{}, nil, errors.New("too many NAS targets")
	}
	var ips []netip.Addr
	for _, str := range s.Targets {
		ip, e := netip.ParseAddr(strings.TrimSpace(str))
		if e != nil {
			return Config{}, nil, errors.New("NAS targets must be literal IP addresses")
		}
		ips = append(ips, ip)
	}
	if len(ips) == 0 && s.Activation == Disabled {
		return conf, nil, nil
	}
	routes, err := conf.Routes(s.Mode, ips)
	return conf, routes, err
}
func (c *Controller) notify() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
func (c *Controller) Ready() <-chan struct{} { return c.ready }
func (c *Controller) Status() Status {
	if s := c.published.Load(); s != nil {
		return *s
	}
	return Status{Activation: Disabled, Mode: NASOnly, State: "off"}
}
func (c *Controller) publish() { s := c.snapshot(); c.published.Store(&s) }
func (c *Controller) snapshot() Status {
	s := c.status
	s.Configured = c.settings.Config != ""
	s.Activation = c.settings.Activation
	s.Mode = c.settings.Mode
	s.Targets = append([]string{}, c.settings.Targets...)
	s.Homes = append([]Home{}, c.settings.Homes...)
	s.ExternalInterfaces = append([]string{}, s.ExternalInterfaces...)
	s.Available = c.driver.Available()
	if s.State == "" {
		s.State = "off"
	}
	return s
}
func (c *Controller) Update(s Settings) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publish()
	if s.Config == "" {
		s.Config = c.settings.Config
	}
	if s.Mode == "" {
		s.Mode = NASOnly
	}
	if _, _, err := validateSettings(s); err != nil {
		return c.snapshot(), err
	}
	if s.Activation != Disabled && !c.driver.Available() {
		return c.snapshot(), errors.New("WireGuard tools unavailable")
	}
	p := persisted{Settings: s, Homes: c.settings.Homes}
	if err := c.save(p); err != nil {
		return c.snapshot(), err
	}
	c.settings = p
	c.externalChecked = time.Time{}
	c.startupError = false
	c.mark("applying", "")
	c.fingerprint = ""
	c.nextTry = time.Time{}
	c.notify()
	return c.snapshot(), nil
}
func (c *Controller) Forget() (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publish()
	p := persisted{Settings: Settings{Activation: Disabled, Mode: NASOnly}}
	if err := c.save(p); err != nil {
		return c.snapshot(), err
	}
	c.settings = p
	c.externalChecked = time.Time{}
	c.startupError = false
	c.mark("applying", "")
	c.fingerprint = ""
	c.nextTry = time.Time{}
	c.notify()
	return c.snapshot(), nil
}
func (c *Controller) Trust(ctx context.Context, remove int) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publish()
	p := c.settings
	p.Homes = append([]Home{}, p.Homes...)
	if remove >= 0 {
		if remove >= len(p.Homes) {
			return c.snapshot(), errors.New("unknown trusted network")
		}
		p.Homes = append(p.Homes[:remove], p.Homes[remove+1:]...)
	} else {
		n, err := c.driver.Network(ctx)
		if err != nil || !n.Home.valid() {
			return c.snapshot(), errors.New("gateway identity unavailable; try again when connected")
		}
		for _, h := range p.Homes {
			if h == n.Home {
				return c.snapshot(), nil
			}
		}
		if len(p.Homes) >= 32 {
			return c.snapshot(), errors.New("trusted network limit reached")
		}
		p.Homes = append(p.Homes, n.Home)
	}
	if err := c.save(p); err != nil {
		return c.snapshot(), err
	}
	c.settings = p
	c.nextTry = time.Time{}
	c.notify()
	return c.snapshot(), nil
}
func (c *Controller) mark(state, reason string) {
	if state != c.status.State {
		c.status.Generation = fmt.Sprintf("%d", time.Now().UnixNano())
		log.Printf("wireguard: state %q -> %q", c.status.State, state)
	}
	if reason != "" && (state != c.status.State || reason != c.status.Error) {
		// All driver errors are deliberately sanitized, but do not log error text
		// here: future drivers may return sensitive command output.
		log.Printf("wireguard: operation failed (state=%q)", state)
	}
	c.status.State = state
	c.status.Error = reason
	if !c.active {
		c.status.Handshake = 0
		c.status.Received = 0
		c.status.Sent = 0
	}
}
func (c *Controller) down(ctx context.Context) bool {
	if err := c.driver.Down(ctx); err != nil {
		c.mark("error", "tunnel cleanup failed")
		return false
	}
	if c.active {
		log.Print("wireguard: managed tunnel stopped")
	}
	c.active = false
	c.fingerprint = ""
	return true
}

// setGuard is a separate optional driver capability for unit-test drivers.
func (c *Controller) setGuard(ctx context.Context, routes []netip.Prefix) bool {
	guard, ok := c.driver.(interface {
		SetNASGuard(context.Context, []netip.Prefix) error
	})
	if !ok {
		return true
	}
	var keys []string
	for _, p := range routes {
		keys = append(keys, p.String())
	}
	key := strings.Join(keys, ",")
	if c.guardKnown && c.guardKey == key && (key == "" || time.Since(c.guardChecked) < time.Minute) {
		return true
	}
	if err := guard.SetNASGuard(ctx, routes); err != nil {
		c.mark("error", err.Error())
		return false
	}
	c.guardKey = key
	c.guardKnown = true
	c.guardChecked = time.Now()
	return true
}

// Scan at most every 30 seconds in the steady state, but always before
// creating a tunnel. Never modify any external interface.
func (c *Controller) scanExternal(ctx context.Context, conf Config, force bool) {
	d, ok := c.driver.(interface {
		ExternalInterfaces(context.Context, Config) ([]string, bool, error)
	})
	if !ok || !c.driver.Available() {
		return
	}
	if !force && time.Since(c.externalChecked) < 30*time.Second {
		return
	}
	names, duplicate, err := d.ExternalInterfaces(ctx, conf)
	c.externalChecked = time.Now()
	if err != nil {
		if !c.status.ExternalCheckFailed {
			log.Print("wireguard: external interface inspection failed")
		}
		c.status.ExternalCheckFailed = true
		return
	}
	c.status.ExternalCheckFailed = false
	if strings.Join(names, "\x00") != strings.Join(c.status.ExternalInterfaces, "\x00") || duplicate != c.status.KeyConflict {
		if len(names) > 0 {
			log.Printf("wireguard: external interfaces detected %q; same client key=%t", names, duplicate)
		} else {
			log.Print("wireguard: no external interfaces remain")
		}
	}
	c.status.ExternalInterfaces = names
	c.status.KeyConflict = duplicate
}

func (c *Controller) reconcile(parent context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.publish()
	ctx, cancel := context.WithTimeout(parent, 18*time.Second)
	defer cancel()
	if c.startupError {
		return
	}
	if c.settings.Activation == Disabled {
		if time.Since(c.externalChecked) >= 30*time.Second {
			conf, _, _ := validateSettings(c.settings.Settings)
			c.scanExternal(ctx, conf, false)
		}
		if c.active || c.status.State == "error" {
			if !c.down(ctx) {
				return
			}
		}
		if !c.setGuard(ctx, nil) {
			return
		}
		c.mark("off", "")
		return
	}
	conf, routes, err := validateSettings(c.settings.Settings)
	if err != nil {
		c.mark("error", "invalid saved tunnel settings")
		return
	}
	c.scanExternal(ctx, conf, false)
	n, err := c.driver.Network(ctx)
	if err != nil || n.Fingerprint == "" {
		if !c.setGuard(ctx, routes) {
			return
		}
		if c.active {
			log.Print("wireguard: physical network unavailable -> tunnel off")
			if !c.down(ctx) {
				return
			}
		}
		c.mark("waiting_network", "")
		return
	}
	trusted := false
	if n.Home.valid() {
		for _, h := range c.settings.Homes {
			if h == n.Home {
				trusted = true
				break
			}
		}
	}
	if !DesiredUp(c.settings.Activation, true, trusted) {
		if c.active && !c.down(ctx) {
			return
		}
		if !c.setGuard(ctx, nil) {
			return
		}
		if c.status.State != "home" {
			log.Printf("wireguard: trusted home network detected (SSID=%q) -> tunnel off", n.Home.SSID)
		}
		c.mark("home", "")
		return
	}
	if !c.setGuard(ctx, routes) {
		return
	}
	now := time.Now()
	if c.status.KeyConflict {
		if c.active && !c.down(ctx) {
			return
		}
		c.mark("error", "external WireGuard interface uses the same client key")
		return
	}
	if c.active && c.fingerprint == n.Fingerprint {
		stats, e := c.driver.Stats(ctx)
		if e == nil {
			c.status.Handshake = stats.Handshake
			c.status.Received = stats.Received
			c.status.Sent = stats.Sent
			age := now.Sub(c.since)
			if stats.Handshake > 0 {
				age = now.Sub(time.Unix(stats.Handshake, 0))
			}
			if age < 180*time.Second {
				if time.Since(c.lastResolve) >= 5*time.Minute {
					if resolver, ok := c.driver.(interface {
						RefreshEndpoint(context.Context, Config) error
					}); ok {
						// A DNS outage must not tear down a healthy peer. Retry periodically,
						// and the stale-handshake path still rebuilds if the peer is lost.
						if resolver.RefreshEndpoint(ctx, conf) != nil {
							log.Print("wireguard: endpoint refresh failed; retaining healthy tunnel")
						}
					}
					c.lastResolve = now
				}
				if stats.Handshake > 0 {
					c.mark("connected", "")
				} else {
					c.mark("connecting", "")
				}
				return
			}
			log.Printf("wireguard: no recent handshake for %d s -> rebuild", int64(age/time.Second))
		} else {
			log.Print("wireguard: handshake status unavailable -> rebuild")
		}
		if !c.down(ctx) {
			return
		}
	}
	if c.active {
		log.Print("wireguard: physical network changed -> rebuild")
		if !c.down(ctx) {
			return
		}
	}
	if now.Before(c.nextTry) {
		return
	}
	if !c.driver.Available() {
		c.mark("error", "WireGuard tools unavailable")
		c.nextTry = now.Add(30 * time.Second)
		return
	}
	if time.Since(c.externalChecked) > time.Second {
		c.scanExternal(ctx, conf, true)
	}
	if c.status.ExternalCheckFailed || c.status.KeyConflict {
		reason := "cannot inspect external WireGuard interfaces"
		if c.status.KeyConflict {
			reason = "external WireGuard interface uses the same client key"
		}
		c.mark("error", reason)
		c.nextTry = now.Add(30 * time.Second)
		return
	}
	if c.settings.Activation == Automatic {
		log.Print("wireguard: foreign network detected -> tunnel on")
	} else {
		log.Print("wireguard: activation always -> tunnel on")
	}
	if err = c.driver.Up(ctx, conf, routes, n); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		_ = c.driver.Down(cleanup)
		cancel()
		c.mark("error", err.Error())
		c.nextTry = now.Add(30 * time.Second)
		return
	}
	c.status.Handshake = 0
	c.status.Received = 0
	c.status.Sent = 0
	c.status.Generation = fmt.Sprintf("%d", time.Now().UnixNano())
	c.active = true
	log.Print("wireguard: managed tunnel started; awaiting handshake")
	c.fingerprint = n.Fingerprint
	c.since = now
	c.lastResolve = now
	c.nextTry = time.Time{}
	c.mark("connecting", "")
}

// Run reconciles network changes and stale handshakes; disabled installations
// do not poll physical networking; a bounded external-interface check runs every 30 seconds.
func (c *Controller) Run(ctx context.Context, events <-chan struct{}) {
	c.mu.Lock()
	err := c.load()
	cleanup, cancel := context.WithTimeout(ctx, 5*time.Second)
	downErr := c.driver.Down(cleanup)
	cancel()
	if err != nil {
		c.startupError = true
		c.mark("error", err.Error())
	} else if downErr != nil {
		c.mark("error", "tunnel cleanup failed")
	}
	c.publish()
	c.mu.Unlock()
	close(c.ready)
	c.reconcile(ctx)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if c.active || c.status.State == "error" {
			c.down(stop)
		}
		if c.settings.Activation == Disabled {
			c.setGuard(stop, nil)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-c.wake:
		case _, ok := <-events:
			if !ok {
				events = nil
			}
		}
		c.reconcile(ctx)
	}
}
