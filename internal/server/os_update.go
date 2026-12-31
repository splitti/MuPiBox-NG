package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// One button on the start page brings DietPi and all Debian packages up to
// date. The box carries out the steps itself, so that the update goes on when
// the phone is put away. It only uses the existing fixed actions of the
// system agent; their safeguards (our own package step removes nothing, a fresh plan before
// every installation, one shared lock) stay in charge.

const (
	osUpdateRunning = "running"
	osUpdateDone    = "done"
	osUpdateFailed  = "failed"

	osUpdatePoll       = 2 * time.Second
	osUpdateStartLimit = 45 * time.Second // the worker has reported by then
	osUpdateIdleLimit  = 3 * time.Minute  // an earlier worker has ended by then
	osUpdateStepLimit  = 125 * time.Minute
)

type osUpdateJob struct {
	State string `json:"state"`
	// Step is dietpi-check, dietpi-install, packages-check or packages-install.
	Step     string `json:"step,omitempty"`
	Progress *int   `json:"progress,omitempty"`
	// DietPi is the version installed by this job, Packages their number.
	DietPi   string `json:"dietpi,omitempty"`
	Packages int    `json:"packages"`
	// DietPiUnchecked: DietPi could not be asked, the packages were updated.
	DietPiUnchecked bool `json:"dietpi_unchecked,omitempty"`
	// HeldBack: an update would remove packages and was left out.
	HeldBack   bool      `json:"held_back,omitempty"`
	Reboot     bool      `json:"reboot,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

type osUpdateRuntime struct {
	mu  sync.Mutex
	job *osUpdateJob

	// Test hooks.
	poll, startLimit time.Duration
	workerActive     func(context.Context) bool
}

func (s *osUpdateRuntime) snapshot() *osUpdateJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return nil
	}
	job := *s.job
	return &job
}

func (s *osUpdateRuntime) running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil && s.job.State == osUpdateRunning
}

func (s *osUpdateRuntime) start() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.State == osUpdateRunning {
		return false
	}
	s.job = &osUpdateJob{State: osUpdateRunning, StartedAt: time.Now().UTC()}
	return true
}

func (s *osUpdateRuntime) change(edit func(*osUpdateJob)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	edit(s.job)
}

// updateInProgress: the box must not switch itself off now.
func (a *API) updateInProgress() bool {
	return a.osUpdate.running() || a.pluginUpdates.running() || systemUpdateRunning() != nil
}

// updateOnDisplay names the update for which the touch interface asks to wait.
// Asked twice a second, so it only looks at the jobs in memory. MuPiBox NG and
// the workers of the system update bring their own display.
func (a *API) updateOnDisplay() string {
	switch {
	case a.osUpdate.running():
		return "system"
	case a.pluginUpdates.running():
		return "apps"
	}
	return ""
}

// systemUpdateWorkerActive also covers the moment after the result, in which
// the worker returns to the normal display and still holds the lock.
func systemUpdateWorkerActive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return strings.TrimSpace(commandText(ctx, "systemctl", "list-units", "--plain", "--no-legend",
		"--state=active,activating,deactivating", "mupibox-os-package-update@*.service", "mupibox-dietpi-update@*.service")) != ""
}

type osWorkerStatus struct {
	mode, state, err string
	updatedAt        int64
	progress         *int
}

func dietPiWorkerStatus() (osWorkerStatus, error) {
	job, err := readDietPiUpdateJob()
	if err != nil || job == nil {
		return osWorkerStatus{}, err
	}
	return osWorkerStatus{mode: job.Mode, state: job.State, err: job.Error, updatedAt: job.UpdatedAt}, nil
}

func packageWorkerStatus() (osWorkerStatus, error) {
	job, _, err := getOSPackageState()
	if err != nil || job == nil {
		return osWorkerStatus{}, err
	}
	return osWorkerStatus{mode: job.Mode, state: job.State, err: job.Error, updatedAt: job.UpdatedAt, progress: job.Progress}, nil
}

// osUpdateStep starts one worker and follows its status file to the end.
func (a *API) osUpdateStep(ctx context.Context, step, mode string, start func(context.Context, string) error, read func() (osWorkerStatus, error)) error {
	s := &a.osUpdate
	s.change(func(job *osUpdateJob) { job.Step, job.Progress = step, nil })
	poll, startLimit, active := s.poll, s.startLimit, s.workerActive
	if poll <= 0 {
		poll = osUpdatePoll
	}
	if startLimit <= 0 {
		startLimit = osUpdateStartLimit
	}
	if active == nil {
		active = systemUpdateWorkerActive
	}
	ctx, cancel := context.WithTimeout(ctx, osUpdateStepLimit)
	defer cancel()
	pause := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
			return nil
		}
	}
	for waited := time.Now(); active(ctx); {
		if time.Since(waited) > osUpdateIdleLimit {
			return errors.New("another system update is still active")
		}
		if err := pause(); err != nil {
			return err
		}
	}
	started := time.Now()
	if err := start(ctx, mode); err != nil {
		return err
	}
	for {
		if err := pause(); err != nil {
			return err
		}
		// A file that is being replaced or an old result is not an answer.
		status, err := read()
		fresh := err == nil && status.mode == mode && status.updatedAt >= started.Unix()
		switch {
		case fresh && (status.state == "ready" || status.state == "completed"):
			return nil
		case fresh && status.state != osUpdateRunning:
			if status.err == "" {
				status.err = "the update ended unexpectedly"
			}
			return errors.New(status.err)
		case fresh:
			s.change(func(job *osUpdateJob) { job.Progress = status.progress })
		}
		if time.Since(started) > startLimit && !active(ctx) {
			// The worker is gone. It may have written its result just now.
			if last, err := read(); err == nil && last.mode == mode && last.updatedAt >= started.Unix() && last.state != osUpdateRunning {
				continue
			}
			return errors.New("the system update did not start or was interrupted")
		}
	}
}

func (a *API) runOSUpdate(ctx context.Context) {
	err := a.osUpdateSteps(ctx)
	a.osUpdate.change(func(job *osUpdateJob) {
		job.State, job.Progress, job.FinishedAt = osUpdateDone, nil, time.Now().UTC()
		if err != nil {
			job.State, job.Error = osUpdateFailed, err.Error()
			log.Printf("system update: %s failed: %v", job.Step, err)
		}
	})
}

func (a *API) osUpdateSteps(ctx context.Context) error {
	s := &a.osUpdate
	if installedDietPiVersion() != "" {
		if err := a.osUpdateStep(ctx, "dietpi-check", "check", a.Connectivity.StartDietPiUpdate, dietPiWorkerStatus); err != nil {
			if ctx.Err() != nil {
				return err
			}
			// Security updates of the packages do not wait for DietPi's server.
			log.Printf("system update: DietPi check failed: %v", err)
			s.change(func(job *osUpdateJob) { job.DietPiUnchecked = true })
		} else if latest := cachedDietPiAvailableVersion(); newerDietPiVersion(installedDietPiVersion(), latest) {
			if err := a.osUpdateStep(ctx, "dietpi-install", "install", a.Connectivity.StartDietPiUpdate, dietPiWorkerStatus); err != nil {
				return err
			}
			s.change(func(job *osUpdateJob) { job.DietPi, job.Reboot = installedDietPiVersion(), true })
		}
	}
	if err := a.osUpdateStep(ctx, "packages-check", "check", a.Connectivity.StartOSPackageUpdate, packageWorkerStatus); err != nil {
		return err
	}
	_, preview, err := getOSPackageState()
	if err != nil {
		return err
	}
	if preview == nil {
		return errors.New("the package check left no result")
	}
	mode, plan := "full-upgrade", preview.FullUpgrade
	if plan.RemoveCount > 0 {
		s.change(func(job *osUpdateJob) { job.HeldBack = true })
		mode, plan = "upgrade", preview.Upgrade
	}
	if plan.Count == 0 || plan.RemoveCount > 0 {
		return nil
	}
	if err := a.osUpdateStep(ctx, "packages-install", mode, a.Connectivity.StartOSPackageUpdate, packageWorkerStatus); err != nil {
		return err
	}
	if job, _, err := getOSPackageState(); err == nil && job != nil {
		s.change(func(result *osUpdateJob) {
			result.Packages = job.Changed
			result.Reboot = result.Reboot || job.RebootRequired || job.RebootRecommended
		})
	}
	return nil
}

func (a *API) osUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdminProtected(w, r) {
		return
	}
	version, latest := installedDietPiVersion(), cachedDietPiAvailableVersion()
	answer := map[string]any{"dietpi": version, "job": a.osUpdate.snapshot()}
	if newerDietPiVersion(version, latest) {
		answer["dietpi_available"] = latest
	}
	// Started on the update page or by another browser.
	answer["busy"] = !a.osUpdate.running() && systemUpdateRunning() != nil
	jsonResponse(w, http.StatusOK, answer)
}

func (a *API) osUpdateStart(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdminProtected(w, r) {
		return
	}
	if a.Connectivity == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
		return
	}
	if !a.pluginUpdatesIdle(w) {
		return
	}
	if err := systemUpdateRunning(); err != nil {
		problem(w, http.StatusConflict, fmt.Errorf("%w; wait until this is finished", err))
		return
	}
	// A restore replaces apps and settings.
	if !a.restoreMu.TryLock() {
		problem(w, http.StatusConflict, errors.New("a backup is being restored; wait until this is finished"))
		return
	}
	started := a.osUpdate.start()
	a.restoreMu.Unlock()
	if !started {
		problem(w, http.StatusConflict, errors.New("the system update is already running"))
		return
	}
	a.runBackground(a.runOSUpdate)
	jsonResponse(w, http.StatusAccepted, map[string]any{"job": a.osUpdate.snapshot()})
}
