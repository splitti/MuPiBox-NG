package updater

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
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

	// run is test-only injection. Production uses runSystemctl.
	run func(context.Context, ...string) error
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
	return s.command(ctx, args...)
}

func (s *SystemctlServices) Start(ctx context.Context) error {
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
		}
	}
	s.socketsToRestore = notRestored
	return nil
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
