package pluginapps

// An executable Qt package needs its own per-version owner approval in
// addition to the manifest's ordinary SDK capabilities. This is a policy
// gate, NOT a substitute for the isolated systemd/Wayland runtime.
import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type QtRuntimeApproval struct {
	Approved       bool   `json:"approved"`
	Version        string `json:"version,omitempty"`
	ManifestSHA256 string `json:"manifest_sha256,omitempty"`
	ConsentEpoch   string `json:"consent_epoch,omitempty"`
}

func (m *Manager) qtGlobalConsentPath() string {
	return filepath.Join(m.Root, "security", "qt-runtime-consent.json")
}

// Global consent is an owner decision, separate from the per-package approval.
// Even if true it NEVER permits installation or unsandboxed execution.
type qtConsentState struct {
	Enabled bool   `json:"enabled"`
	Epoch   string `json:"epoch"`
}

func (m *Manager) qtRuntimeConsentRead() qtConsentState {
	info, err := os.Lstat(m.qtGlobalConsentPath())
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return qtConsentState{}
	}
	raw, err := os.ReadFile(m.qtGlobalConsentPath())
	if err != nil || len(raw) > 256 {
		return qtConsentState{}
	}
	var value qtConsentState
	if json.Unmarshal(raw, &value) != nil || len(value.Epoch) != 32 {
		return qtConsentState{}
	}
	if _, err = hex.DecodeString(value.Epoch); err != nil {
		return qtConsentState{}
	}
	return value
}
func (m *Manager) QtRuntimeConsentGet() bool { return m.qtRuntimeConsentRead().Enabled }

func (m *Manager) QtRuntimeConsentSet(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir := filepath.Dir(m.qtGlobalConsentPath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm()&0077 != 0 {
		return os.ErrPermission
	}
	var nonce [16]byte
	// Every opt-in gets a new epoch. Disabling and later re-enabling
	// cannot revive old app approvals without fresh owner confirmation.
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	data, _ := json.Marshal(qtConsentState{Enabled: enabled, Epoch: hex.EncodeToString(nonce[:])})
	tmp, err := os.CreateTemp(dir, ".qt-consent-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), m.qtGlobalConsentPath()); err != nil {
		return err
	}
	if d, e := os.Open(dir); e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func (m *Manager) qtApprovalPath(id string) string {
	return filepath.Join(m.dataDir(), id, ".admin", "qt-runtime-approval.json")
}

// QtRuntimeApproved fails closed for malformed state, changed packages,
// disabled apps, and all non-Qt runtimes. No approval survives an update.
func (m *Manager) QtRuntimeApproved(id string) bool {
	if id != NotesID {
		return false
	}
	app, err := m.Lookup(id)
	return err == nil && app.Enabled && m.QtRuntimeApprovalCurrent(app)
}

// QtRuntimeApprovalCurrent reports the version-bound grant for Admin. It
// includes disabled apps so their owners can still see and revoke a grant.
func (m *Manager) QtRuntimeApprovalCurrent(app App) bool {
	id := app.ID
	if id != NotesID || app.Runtime != NotesRuntime {
		return false
	}
	consent := m.qtRuntimeConsentRead()
	if !consent.Enabled {
		return false
	}
	info, err := os.Lstat(m.qtApprovalPath(id))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return false
	}
	raw, err := os.ReadFile(m.qtApprovalPath(id))
	if err != nil || len(raw) > 1024 {
		return false
	}
	var state QtRuntimeApproval
	if json.Unmarshal(raw, &state) != nil || !state.Approved || state.Version != app.Version || state.ConsentEpoch != consent.Epoch {
		return false
	}
	manifest, err := os.ReadFile(filepath.Join(m.appsDir(), id, "manifest.json"))
	if err != nil || len(manifest) > 1<<20 {
		return false
	}
	sum := sha256.Sum256(manifest)
	return state.ManifestSHA256 == hex.EncodeToString(sum[:])
}

var ErrQtApprovalVersionChanged = errors.New("app version changed since confirmation")

func (m *Manager) QtRuntimeApprovalSet(id string, approved bool, expectedVersion string) (QtRuntimeApproval, error) {
	if !CheckID(id) {
		return QtRuntimeApproval{}, os.ErrPermission
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	app, err := m.Lookup(id)
	if err != nil {
		return QtRuntimeApproval{}, err
	}
	if expectedVersion != "" && app.Version != expectedVersion {
		return QtRuntimeApproval{}, ErrQtApprovalVersionChanged
	}
	if app.Runtime != "qtquick" {
		return QtRuntimeApproval{}, errors.New("app does not request executable Qt runtime")
	}
	manifest, err := os.ReadFile(filepath.Join(m.appsDir(), id, "manifest.json"))
	if err != nil || len(manifest) > 1<<20 {
		return QtRuntimeApproval{}, os.ErrPermission
	}
	sum := sha256.Sum256(manifest)
	consent := m.qtRuntimeConsentRead()
	if approved && !consent.Enabled {
		return QtRuntimeApproval{}, os.ErrPermission
	}
	state := QtRuntimeApproval{Approved: approved, Version: app.Version, ManifestSHA256: hex.EncodeToString(sum[:]), ConsentEpoch: consent.Epoch}
	value, err := json.Marshal(state)
	if err != nil {
		return QtRuntimeApproval{}, err
	}
	dir := filepath.Dir(m.qtApprovalPath(id))
	if err = os.MkdirAll(dir, 0700); err != nil {
		return QtRuntimeApproval{}, err
	}
	// Never write an owner approval through an app-supplied symlink.
	if fi, e := os.Lstat(dir); e != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm()&0077 != 0 {
		return QtRuntimeApproval{}, os.ErrPermission
	}
	tmp, err := os.CreateTemp(dir, ".qt-runtime-")
	if err != nil {
		return QtRuntimeApproval{}, err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0600); err != nil {
		tmp.Close()
		return QtRuntimeApproval{}, err
	}
	if _, err = tmp.Write(value); err != nil {
		tmp.Close()
		return QtRuntimeApproval{}, err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return QtRuntimeApproval{}, err
	}
	if err = tmp.Close(); err != nil {
		return QtRuntimeApproval{}, err
	}
	if err = os.Rename(tmp.Name(), m.qtApprovalPath(id)); err != nil {
		return QtRuntimeApproval{}, err
	}
	if d, e := os.Open(dir); e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return state, nil
}
