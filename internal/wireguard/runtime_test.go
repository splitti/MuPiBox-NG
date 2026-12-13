package wireguard

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeDriver struct {
	network  Network
	stats    Stats
	up, down int
	guard    []netip.Prefix
}

func (d *fakeDriver) Available() bool                                           { return true }
func (d *fakeDriver) Network(context.Context) (Network, error)                  { return d.network, nil }
func (d *fakeDriver) Up(context.Context, Config, []netip.Prefix, Network) error { d.up++; return nil }
func (d *fakeDriver) Down(context.Context) error                                { d.down++; return nil }
func (d *fakeDriver) Stats(context.Context) (Stats, error)                      { return d.stats, nil }
func (d *fakeDriver) SetNASGuard(_ context.Context, r []netip.Prefix) error {
	d.guard = append([]netip.Prefix{}, r...)
	return nil
}

func TestControllerRoamingAndSecrets(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	home := Home{SSID: "home", Gateway: "192.168.178.1", MAC: "02:98:00:00:00:01"}
	d := &fakeDriver{network: Network{Fingerprint: "home", Home: home}}
	c := NewController(dir, d)
	ctx := context.Background()
	c.reconcile(ctx)
	if c.Status().State != "off" || d.up != 0 {
		t.Fatal("disabled startup changed networking")
	}
	if _, err := c.Trust(ctx, -1); err != nil {
		t.Fatal(err)
	}
	s := Settings{Config: sample(), Activation: Automatic, Mode: NASOnly, Targets: []string{"192.168.178.42"}}
	if _, err := c.Update(s); err != nil {
		t.Fatal(err)
	}
	c.reconcile(ctx)
	if c.Status().State != "home" || d.up != 0 || len(d.guard) != 0 {
		t.Fatal("trusted home should stay direct")
	}
	d.network = Network{Fingerprint: "away", Home: Home{SSID: "home", Gateway: home.Gateway, MAC: "02:98:00:00:00:02"}}
	c.reconcile(ctx)
	if c.Status().State != "connecting" || d.up != 1 || len(d.guard) != 1 {
		t.Fatal("same SSID/gateway but different MAC must activate VPN")
	}
	d.stats = Stats{Handshake: time.Now().Unix(), Received: 100, Sent: 50}
	c.reconcile(ctx)
	if c.Status().State != "connected" || c.Status().Received != 100 {
		t.Fatal("handshake not reported")
	}
	d.stats.Handshake = time.Now().Add(-4 * time.Minute).Unix()
	c.reconcile(ctx)
	if d.up != 2 || d.down != 1 || c.Status().State != "connecting" {
		t.Fatal("stale handshake did not rebuild")
	}
	d.network = Network{}
	c.reconcile(ctx)
	if c.Status().State != "waiting_network" || d.down != 2 || len(d.guard) != 1 {
		t.Fatal("offline tunnel or guard state incorrect")
	}
	d.network = Network{Fingerprint: "home", Home: home}
	c.reconcile(ctx)
	if c.Status().State != "home" || len(d.guard) != 0 {
		t.Fatal("home return not restored")
	}
	// Private configuration is persisted only in the owner-only file.
	f := filepath.Join(dir, "client.json")
	st, err := os.Stat(f)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("invalid secret file mode")
	}
	raw, err := json.Marshal(c.Status())
	if err != nil || strings.Contains(string(raw), sampleKey('a')) || strings.Contains(string(raw), sampleKey('c')) {
		t.Fatal("secret in status")
	}
	restored := NewController(dir, d)
	if err = restored.load(); err != nil {
		t.Fatal(err)
	}
	if restored.settings.Config != s.Config || len(restored.settings.Homes) != 1 {
		t.Fatal("saved settings not restored")
	}
	if _, err = c.Forget(); err != nil {
		t.Fatal(err)
	}
	c.reconcile(ctx)
	raw, err = os.ReadFile(f)
	if err != nil || strings.Contains(string(raw), sampleKey('a')) || c.Status().Configured || c.Status().State != "off" {
		t.Fatal("forget left configured secret")
	}
}
func TestUnsafeStateAndFullModeRejected(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	d := &fakeDriver{}
	c := NewController(dir, d)
	if _, err := c.Update(Settings{Config: sample(), Activation: Always, Mode: FullTunnel}); err == nil {
		t.Fatal("unsupported full mode activated")
	}
	if err := os.WriteFile(filepath.Join(dir, "client.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := c.load(); err == nil {
		t.Fatal("accepted readable secret file")
	}
}

type externalDriver struct {
	fakeDriver
	names     []string
	conflict  bool
	fail      bool
	refreshes int
}

func (d *externalDriver) ExternalInterfaces(context.Context, Config) ([]string, bool, error) {
	if d.fail {
		return nil, false, errors.New("inspection failed")
	}
	return d.names, d.conflict, nil
}
func (d *externalDriver) RefreshEndpoint(context.Context, Config) error {
	d.refreshes++
	return errors.New("DNS unavailable")
}
func TestExternalInterfacesAndJournal(t *testing.T) {
	var journal bytes.Buffer
	old := log.Writer()
	log.SetOutput(&journal)
	defer log.SetOutput(old)
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	home := Home{SSID: "home\nforged", Gateway: "192.168.178.1", MAC: "02:98:00:00:00:01"}
	d := &externalDriver{fakeDriver: fakeDriver{network: Network{Fingerprint: "home", Home: home}}, names: []string{"wg0"}, conflict: true}
	c := NewController(dir, d)
	ctx := context.Background()
	c.reconcile(ctx)
	if len(c.Status().ExternalInterfaces) != 1 || d.up != 0 || d.down != 0 {
		t.Fatal("disabled inspection changed tunnel or missed warning")
	}
	if _, e := c.Trust(ctx, -1); e != nil {
		t.Fatal(e)
	}
	s := Settings{Config: sample(), Activation: Automatic, Mode: NASOnly, Targets: []string{"192.168.178.42"}}
	if _, e := c.Update(s); e != nil {
		t.Fatal(e)
	}
	c.reconcile(ctx)
	if c.Status().State != "home" || !c.Status().KeyConflict {
		t.Fatal("home warning missing")
	}
	d.network = Network{Fingerprint: "away"}
	c.reconcile(ctx)
	if d.up != 0 || d.down != 0 || c.Status().State != "error" || len(d.guard) != 1 {
		t.Fatal("duplicate key should block only managed tunnel")
	}
	d.conflict = false
	c.externalChecked = time.Time{}
	c.reconcile(ctx)
	if d.up != 1 || c.Status().State != "connecting" {
		t.Fatal("different external key should not block tunnel")
	}
	d.stats.Handshake = time.Now().Unix()
	c.reconcile(ctx)
	c.lastResolve = time.Now().Add(-6 * time.Minute)
	c.reconcile(ctx)
	if d.refreshes != 1 || d.down != 0 || c.Status().State != "connected" {
		t.Fatal("failed DNS refresh disrupted healthy tunnel")
	}
	d.stats.Handshake = time.Now().Add(-4 * time.Minute).Unix()
	c.reconcile(ctx)
	if d.up != 2 || d.down != 1 {
		t.Fatal("stale handshake not rebuilt")
	}
	d.conflict = true
	c.externalChecked = time.Time{}
	c.reconcile(ctx)
	if d.down != 2 || c.Status().State != "error" {
		t.Fatal("late conflict did not stop managed tunnel")
	}
	d.conflict = false
	d.fail = true
	c.externalChecked = time.Time{}
	c.reconcile(ctx)
	if d.up != 2 || !c.Status().ExternalCheckFailed {
		t.Fatal("inspection failure must block new tunnel")
	}
	d.fail = false
	c.externalChecked = time.Time{}
	c.nextTry = time.Time{}
	c.reconcile(ctx)
	if d.up != 3 {
		t.Fatal("inspection recovery did not restore tunnel")
	}
	d.network = Network{Fingerprint: "home", Home: home}
	c.reconcile(ctx)
	count := journal.Len()
	c.reconcile(ctx)
	if journal.Len() != count {
		t.Fatal("unchanged state spammed journal")
	}
	logged := journal.String()
	for _, want := range []string{"trusted home network detected", "foreign network detected", "no recent handshake", "endpoint refresh failed", "external interfaces detected", "managed tunnel stopped"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("missing journal event: %s", want)
		}
	}
	if strings.Contains(logged, sampleKey('a')) || strings.Contains(logged, sampleKey('c')) || strings.Contains(logged, "home\nforged") {
		t.Fatal("secret or unescaped newline in journal")
	}
}
func TestExternalInterfaceKeyComparison(t *testing.T) {
	c, e := Parse(sample())
	if e != nil {
		t.Fatal(e)
	}
	raw, e := base64.StdEncoding.DecodeString(c.privateKey)
	if e != nil {
		t.Fatal(e)
	}
	k, e := ecdh.X25519().NewPrivateKey(raw)
	if e != nil {
		t.Fatal(e)
	}
	pub := base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
	names, duplicate, e := externalInterfaces("mupiwg0 "+pub+"\nwg-other (none)", c, func(n string) bool { return n == iface })
	if e != nil || duplicate || len(names) != 1 || names[0] != "wg-other" {
		t.Fatal("managed interface was not excluded")
	}
	names, duplicate, e = externalInterfaces("wg2 "+pub+"\nwg1 (none)", c, func(string) bool { return false })
	if e != nil || !duplicate || strings.Join(names, ",") != "wg1,wg2" {
		t.Fatal("duplicate client key not detected")
	}
	_, duplicate, e = externalInterfaces("mupiwg0 "+pub, c, func(string) bool { return false })
	if e != nil || !duplicate {
		t.Fatal("unowned reserved interface ignored")
	}
}
