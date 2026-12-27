// Package netguard makes network changes reversible. Before a change the
// network configuration is copied to disk; unless the change is confirmed in
// time, the copy is put back. The guard lives in the privileged system agent,
// so it works without the browser and without the backend, and it survives a
// crash of the agent and a power cut.
package netguard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrBusy tells callers to try again later; it never means "failed".
var ErrBusy = errors.New("network_busy")

var (
	ErrUnknown  = errors.New("network_change_unknown")
	ErrTooEarly = errors.New("network_change_running")
	// ErrUnproven is for Restore: the configuration is back, but the path does
	// not work (yet), for example because the router is off.
	ErrUnproven = errors.New("previous network path does not work")
)

// Phases of a change and its outcomes.
const (
	Preparing = "preparing" // copies the configuration, nothing changed yet
	Applying  = "applying"
	Waiting   = "waiting" // applied, waits for the confirmation
	Restoring = "restoring"

	Kept          = "kept"     // done, confirmed or no confirmation needed
	Restored      = "restored" // the previous configuration is back
	RestoreFailed = "restore_failed"
)

// Change is what callers and the Admin see. It never contains configuration.
type Change struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Interface string `json:"interface"`
	Phase     string `json:"phase"`
	Step      string `json:"step,omitempty"`
	// Reason says why the change was taken back: a code, not a message.
	Reason string `json:"reason,omitempty"`
	// Remaining seconds until the previous configuration returns.
	Remaining int `json:"remaining,omitempty"`
}

type record struct {
	Change
	BootID   string        `json:"boot_id"`
	Deadline time.Duration `json:"deadline"` // since boot; the Pi has no clock
}

// Guard serialises network changes. The zero value of the hooks is not usable;
// see New.
type Guard struct {
	Dir string
	// Limit is the longest a change may take before it counts as failed.
	Limit time.Duration
	// Confirm is how long an applied change waits for the confirmation.
	Confirm time.Duration

	Snapshot func(dir string) error                      // copies configuration and state to dir
	Restore  func(ctx context.Context, dir string) error // puts them back and proves the old path
	Uptime   func() time.Duration
	BootID   func() string
	RetryGap time.Duration

	mu      sync.Mutex
	pending *record
	last    *Change
	timer   *time.Timer
	ctx     context.Context
	cancel  context.CancelFunc
}

const (
	pendingFile  = "pending.json"
	resultFile   = "result.json"
	snapshotDir  = "snapshot"
	restoreTries = 3
)

// Begin copies the configuration and starts the time limit. Nothing may be
// changed before it returns.
func (g *Guard) Begin(kind, iface string) (id string, err error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	r := &record{Change: Change{ID: hex.EncodeToString(raw), Kind: kind, Interface: iface, Phase: Preparing}}
	g.mu.Lock()
	if g.pending != nil {
		g.mu.Unlock()
		return "", ErrBusy
	}
	g.pending = r
	g.mu.Unlock()
	// The copy takes seconds; Status must answer meanwhile.
	err = g.copyConfiguration()
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		r.Phase, r.BootID, r.Deadline = Applying, g.BootID(), g.Uptime()+g.Limit
		err = g.save(r)
	}
	if err != nil {
		g.pending = nil
		_ = os.RemoveAll(filepath.Join(g.Dir, snapshotDir))
		return "", err
	}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	g.arm()
	return r.ID, nil
}

func (g *Guard) copyConfiguration() error {
	dir := filepath.Join(g.Dir, snapshotDir)
	if err := os.Remove(filepath.Join(g.Dir, pendingFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return g.Snapshot(dir)
}

// Step names what is going on for the Admin.
func (g *Guard) Step(id, step string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending != nil && g.pending.ID == id && g.pending.Phase == Applying {
		g.pending.Step = step
	}
}

// Context belongs to the work on a change; it ends when the change is taken
// back. It fails for any other id and once the work has ended.
func (g *Guard) Context(id string) (context.Context, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil || g.pending.ID != id || g.pending.Phase != Applying || g.ctx == nil {
		return nil, ErrUnknown
	}
	return g.ctx, nil
}

// Busy reports whether a change is open.
func (g *Guard) Busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pending != nil
}

// Cancel takes an applied change back on request. While the work still runs it
// refuses: the backend may be talking to wpa_supplicant and would go on in the
// restored configuration.
func (g *Guard) Cancel(id string) error {
	g.mu.Lock()
	phase := ""
	if g.pending != nil && g.pending.ID == id {
		phase = g.pending.Phase
	}
	g.mu.Unlock()
	if phase == Preparing || phase == Applying {
		return ErrTooEarly
	}
	return g.TakeBack(id, "cancelled")
}

// Applied ends the work on a change. Without confirmation it is final at once.
func (g *Guard) Applied(id string, confirm bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil || g.pending.ID != id || g.pending.Phase != Applying {
		return ErrUnknown
	}
	if !confirm {
		return g.keep()
	}
	next := *g.pending
	next.Phase, next.Step, next.Deadline = Waiting, "", g.Uptime()+g.Confirm
	if err := g.save(&next); err != nil {
		return err // the running limit takes the change back
	}
	g.pending = &next
	g.arm()
	return nil
}

// Keep confirms an applied change.
func (g *Guard) Keep(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.pending == nil || g.pending.ID != id || g.pending.Phase == Restoring:
		return ErrUnknown
	case g.pending.Phase != Waiting:
		return ErrTooEarly
	}
	return g.keep()
}

func (g *Guard) keep() error {
	change := g.pending.Change
	change.Phase, change.Step = Kept, ""
	// Writing the result is what makes the change final; see Recover.
	raw, err := json.Marshal(change)
	if err != nil {
		return err
	}
	if err = WriteFile(filepath.Join(g.Dir, resultFile), raw, 0o600); err != nil {
		return err
	}
	if err = os.Remove(filepath.Join(g.Dir, pendingFile)); err != nil {
		log.Printf("network change record: %v", err)
	}
	syncDir(g.Dir)
	g.finish(change, false)
	return nil
}

// TakeBack restores the previous configuration. It returns at once.
func (g *Guard) TakeBack(id, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil || g.pending.ID != id || g.pending.Phase == Restoring {
		return ErrUnknown
	}
	if g.pending.Phase == Preparing {
		return ErrTooEarly
	}
	g.restore(reason)
	return nil
}

// Status returns the open change, or the last finished one with open false.
func (g *Guard) Status() (change *Change, open bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil {
		if g.last == nil {
			return nil, false
		}
		copy := *g.last
		return &copy, false
	}
	copy := g.pending.Change
	if copy.Phase == Waiting {
		copy.Remaining = max(0, int((g.pending.Deadline-g.Uptime())/time.Second))
	}
	return &copy, true
}

// Recover continues after a restart of the agent. A change that was open when
// the box went down is taken back: nobody can have confirmed it.
func (g *Guard) Recover() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if raw, err := os.ReadFile(filepath.Join(g.Dir, resultFile)); err == nil {
		var last Change
		if json.Unmarshal(raw, &last) == nil && last.ID != "" {
			g.last = &last
		}
	}
	raw, err := os.ReadFile(filepath.Join(g.Dir, pendingFile))
	if err != nil {
		_ = os.RemoveAll(filepath.Join(g.Dir, snapshotDir))
		return
	}
	var r record
	if json.Unmarshal(raw, &r) != nil || r.ID == "" {
		// Written atomically, so this is a damaged card. The snapshot is complete:
		// it was finished before the record.
		r = record{Change: Change{ID: "damaged"}}
	}
	if g.last != nil && g.last.ID == r.ID && g.last.Phase == Kept {
		// Confirmed; only the record was not removed any more.
		_ = os.Remove(filepath.Join(g.Dir, pendingFile))
		_ = os.RemoveAll(filepath.Join(g.Dir, snapshotDir))
		return
	}
	g.pending = &r
	switch {
	case r.BootID != g.BootID():
		g.restore("reboot")
	case r.Phase == Waiting:
		g.arm()
	default:
		// The work itself died with the agent.
		g.restore("interrupted")
	}
}

func (g *Guard) arm() {
	if g.timer != nil {
		g.timer.Stop()
	}
	id, reason := g.pending.ID, "timeout"
	if g.pending.Phase == Waiting {
		reason = "unconfirmed"
	}
	g.timer = time.AfterFunc(max(0, g.pending.Deadline-g.Uptime()), func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		// A timer that was replaced while it fired must not hit the new phase.
		if g.pending != nil && g.pending.ID == id && g.pending.Phase != Restoring && g.Uptime() >= g.pending.Deadline {
			g.restore(reason)
		}
	})
}

// restore runs with the lock held and works in the background.
func (g *Guard) restore(reason string) {
	if g.timer != nil {
		g.timer.Stop()
	}
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	r := g.pending
	r.Phase, r.Step, r.Reason = Restoring, "", reason
	// Best effort: without it the next start restores for its own reason.
	_ = g.save(r)
	log.Printf("network change %s on %s is taken back: %s", r.Kind, r.Interface, reason)
	go func() {
		var err error
		for try := range restoreTries {
			if try > 0 {
				time.Sleep(g.RetryGap)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			err = g.Restore(ctx, filepath.Join(g.Dir, snapshotDir))
			cancel()
			if err == nil {
				break
			}
			log.Printf("previous network configuration, attempt %d: %v", try+1, err)
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		change := r.Change
		change.Phase = Restored
		if err != nil {
			change.Phase = RestoreFailed
			if !errors.Is(err, ErrUnproven) {
				// The record and the copy stay: the next start of the box tries again.
				g.finish(change, true)
				return
			}
		}
		if removeErr := os.Remove(filepath.Join(g.Dir, pendingFile)); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			log.Printf("network change record: %v", removeErr)
		}
		syncDir(g.Dir)
		g.finish(change, false)
	}()
}

func (g *Guard) finish(change Change, keepCopy bool) {
	if g.timer != nil {
		g.timer.Stop()
	}
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	g.pending, g.last = nil, &change
	if raw, err := json.Marshal(change); err == nil {
		if err := WriteFile(filepath.Join(g.Dir, resultFile), raw, 0o600); err != nil {
			log.Printf("network change result: %v", err)
		}
	}
	if !keepCopy {
		// It holds Wi-Fi keys and is of no use any more.
		_ = os.RemoveAll(filepath.Join(g.Dir, snapshotDir))
	}
}

func (g *Guard) save(r *record) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return WriteFile(filepath.Join(g.Dir, pendingFile), raw, 0o600)
}

// WriteFile replaces a file so that a power cut leaves the old or the new one.
func WriteFile(path string, content []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	err = errors.Join(err, tmp.Chmod(mode), tmp.Sync(), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err == nil {
		syncDir(filepath.Dir(path))
	}
	return err
}

func syncDir(path string) {
	if d, err := os.Open(path); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
