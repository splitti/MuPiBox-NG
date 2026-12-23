package updater

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// SystemctlServices is the real ServiceController, shelling out to a
// fixed, hardcoded unit list -- never a manifest- or caller-supplied unit
// name, so an update can never be tricked into stopping/starting an
// arbitrary service (ROADMAP.md §9's privilege-boundary review point).
// Only used by cmd/mupibox-updater, which itself only runs root-invoked
// via mupibox-system-agent's "artifact-update" action or a direct root
// `mupi-update` CLI run -- never by the unprivileged mupibox-ng process.
type SystemctlServices struct {
	// Units are critical: failure to stop/start one aborts the update and,
	// after activation, triggers rollback.
	Units []string
	// OptionalUnits are stopped together with the critical units, but a
	// start failure is non-fatal. The touchscreen UI belongs here: a missing
	// or broken display must not roll back an otherwise healthy backend.
	OptionalUnits []string

	// BootTimers are timers that stop with the services and that otherwise
	// only the next boot starts again. Start starts the enabled ones, for a
	// rollback that has to go on without its reboot. A disabled or masked
	// timer stays off, as it would after a boot.
	BootTimers []string

	// SocketUnits must be quiesced BEFORE stopping the backend. Otherwise
	// systemd socket activation can restart a proxy requiring mupibox-ng and
	// cancel the backend's pending stop job (MuPiBox issue #196).
	SocketUnits []string
	// DependentUnits are proxy services that must not hold the backend
	// running during backup. Only active units are stopped.
	DependentUnits []string
	// Remember only sockets that were active: deliberately disabled ports
	// must remain disabled after the update or a rollback. An entry stays
	// until a Start restored it: a candidate whose start failed returns
	// before the listeners come back, and the rollback's own Stop then no
	// longer sees them as active.
	socketsToRestore []string

	// startIssues lists what the last Start could not bring back without
	// failing: optional units and listeners (see StartIssues).
	startIssues []string

	// run is test-only injection. Production uses runSystemctl.
	run func(context.Context, ...string) error
	// query is test-only injection for systemctl commands whose output is
	// read. Production uses querySystemctl.
	query func(context.Context, ...string) (string, error)
}

func (s SystemctlServices) command(ctx context.Context, args ...string) error {
	if s.run != nil {
		return s.run(ctx, args...)
	}
	return runSystemctl(ctx, args...)
}

func (s *SystemctlServices) Stop(ctx context.Context) error {
	// Stop listeners first; stopping only the proxy service is insufficient,
	// because a live socket can immediately reactivate it on the next HTTP
	// request. Absent/inactive units on older releases are harmless.
	for _, unit := range s.SocketUnits {
		if s.command(ctx, "is-active", "--quiet", unit) != nil {
			continue
		}
		if !slices.Contains(s.socketsToRestore, unit) {
			s.socketsToRestore = append(s.socketsToRestore, unit)
		}
		if err := s.command(ctx, "stop", unit); err != nil {
			return fmt.Errorf("stop update listener %s: %w", unit, err)
		}
		if s.command(ctx, "is-active", "--quiet", unit) == nil {
			return fmt.Errorf("update listener %s is still active after stop", unit)
		}
	}
	for _, unit := range s.DependentUnits {
		if s.command(ctx, "is-active", "--quiet", unit) != nil {
			continue
		}
		if err := s.command(ctx, "stop", unit); err != nil {
			return fmt.Errorf("stop dependent proxy %s: %w", unit, err)
		}
	}
	units := append(append([]string{}, s.Units...), s.OptionalUnits...)
	if len(units) == 0 {
		return nil
	}
	args := append([]string{"stop"}, units...)
	if err := s.command(ctx, args...); err != nil {
		// A failed stop job does not say which unit is left. Units that are
		// inactive or failed are stopped (an optional unit an older release
		// does not ship counts as inactive); anything else, or a state that
		// cannot be read, keeps the error: the database must not be backed
		// up or restored under a running process.
		running, queryErr := s.unitsNotStopped(ctx, units)
		if queryErr != nil {
			return fmt.Errorf("%w (unit state unknown: %v)", err, queryErr)
		}
		if len(running) > 0 {
			return fmt.Errorf("%w (still running: %s)", err, strings.Join(running, ", "))
		}
	}
	return nil
}

func (s SystemctlServices) unitsNotStopped(ctx context.Context, units []string) ([]string, error) {
	var running []string
	for _, unit := range units {
		state, err := s.activeState(ctx, unit)
		if err != nil {
			return nil, err
		}
		if state != "inactive" && state != "failed" {
			running = append(running, unit+" ("+state+")")
		}
	}
	return running, nil
}

func (s SystemctlServices) activeState(ctx context.Context, unit string) (string, error) {
	switch {
	case s.query != nil:
		return s.query(ctx, "show", "--property=ActiveState", "--value", unit)
	case s.run != nil:
		return "", fmt.Errorf("no state query configured")
	}
	return querySystemctl(ctx, "show", "--property=ActiveState", "--value", unit)
}

// StartIssues returns what the last Start left out without failing: optional
// units that did not start and listeners that were not restored. Empty after
// a complete start.
func (s *SystemctlServices) StartIssues() []string {
	return append([]string(nil), s.startIssues...)
}

func (s *SystemctlServices) Start(ctx context.Context) error {
	s.startIssues = nil
	if len(s.Units) > 0 {
		args := append([]string{"start"}, s.Units...)
		if err := s.command(ctx, args...); err != nil {
			return err
		}
	}
	if len(s.OptionalUnits) > 0 {
		args := append([]string{"start"}, s.OptionalUnits...)
		if err := s.command(ctx, args...); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: optional service start failed: %v\n", err)
			s.startIssues = append(s.startIssues, "optional services did not start")
		}
	}
	for _, unit := range s.BootTimers {
		if s.command(ctx, "is-enabled", "--quiet", unit) != nil {
			continue
		}
		if err := s.command(ctx, "start", unit); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: timer %s could not be started: %v\n", unit, err)
		}
	}
	for _, unit := range s.BootTimers {
		if s.command(ctx, "is-enabled", "--quiet", unit) != nil {
			continue
		}
		if err := s.command(ctx, "start", unit); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: timer %s could not be started: %v\n", unit, err)
		}
	}
	// Restore the original listener state only after the backend is up.
	// A port-80 conflict must not turn a healthy :8090 installation into
	// a rollback; logging a warning keeps the underlying error visible.
	var notRestored []string
	for _, unit := range s.socketsToRestore {
		if err := s.command(ctx, "start", unit); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: update listener %s could not be restored: %v\n", unit, err)
			notRestored = append(notRestored, unit)
			s.startIssues = append(s.startIssues, "listener "+unit+" not restored")
		}
	}
	s.socketsToRestore = notRestored
	return nil
}

func querySystemctl(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
	if err != nil {
		return "", fmt.Errorf("systemctl %v: %w", args, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func runSystemctl(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %v: %w: %s", args, err, out)
	}
	return nil
}

// DefaultHealthRequestTimeout bounds one health request. /api/health does
// no I/O, so a backend that has not answered by then is hanging, and the
// caller's retry loop gets the next attempt instead of losing its whole
// budget (or the install context) to one stuck connection.
const DefaultHealthRequestTimeout = 5 * time.Second

// HTTPHealthChecker polls the given health endpoint once. Production
// callers should give it a short-lived context with a retry loop around
// it (a fresh restart needs a moment); kept deliberately simple here --
// the retry/backoff policy belongs to the caller, not this package.
type HTTPHealthChecker struct {
	URL string
	// Timeout bounds one request; zero means DefaultHealthRequestTimeout.
	Timeout time.Duration
}

func (h HTTPHealthChecker) Healthy(ctx context.Context) error {
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = DefaultHealthRequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.URL, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check %s: HTTP %d", h.URL, resp.StatusCode)
	}
	return nil
}
