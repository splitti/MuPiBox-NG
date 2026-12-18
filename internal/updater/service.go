package updater

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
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
	// must remain disabled after the update or a rollback.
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
	s.socketsToRestore = nil
	// Stop listeners first; stopping only the proxy service is insufficient,
	// because a live socket can immediately reactivate it on the next HTTP
	// request. Absent/inactive units on older releases are harmless.
	for _, unit := range s.SocketUnits {
		if s.command(ctx, "is-active", "--quiet", unit) != nil {
			continue
		}
		s.socketsToRestore = append(s.socketsToRestore, unit)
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
	for _, unit := range s.socketsToRestore {
		if err := s.command(ctx, "start", unit); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: update listener %s could not be restored: %v\n", unit, err)
		}
	}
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

// HTTPHealthChecker polls the given health endpoint once. Production
// callers should give it a short-lived context with a retry loop around
// it (a fresh restart needs a moment); kept deliberately simple here --
// the retry/backoff policy belongs to the caller, not this package.
type HTTPHealthChecker struct {
	URL string
}

func (h HTTPHealthChecker) Healthy(ctx context.Context) error {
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
