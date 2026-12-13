package updater

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// State is the coarse outcome; Stage is where within an in-progress
// install/update the engine currently is. Two axes (not one big enum)
// because "Failed" and "RolledBack" need to say which Stage failed.
type State string

const (
	StateIdle    State = "idle"
	StateRunning State = "running"
	StateFailed  State = "failed"
	StateDone    State = "complete"
)

type Stage string

const (
	StagePreparing         Stage = "preparing"
	StageDownloading       Stage = "downloading"
	StageVerifying         Stage = "verifying"
	StageBackingUp         Stage = "backing_up"
	StageStaging           Stage = "staging"
	StageRecoveryBootstrap Stage = "recovery_bootstrap"
	StageInstalling        Stage = "installing"
	StageMigrating         Stage = "migrating"
	StageRestarting        Stage = "restarting"
	StageHealthCheck       Stage = "health_check"
	StageSyncingRuntime    Stage = "syncing_runtime"
	StageRebootPending     Stage = "reboot_pending"
	StageComplete          Stage = "complete"
	StageFailed            Stage = "failed"
	StageRollingBack       Stage = "rollback"
)

// Status is the shared progress model every frontend (Admin UI,
// mupi-update, a future physical display or Home Assistant integration)
// reads -- see ROADMAP.md's Install/Update Display Status API round.
// Progress is nullable and never fabricated: most stages (download aside)
// have no meaningfully measurable percentage, so they report Stage +
// Message instead of a fake number.
type Status struct {
	State          State   `json:"state"`
	Stage          Stage   `json:"stage"`
	CurrentVersion string  `json:"current_version"`
	TargetVersion  string  `json:"target_version,omitempty"`
	Channel        Channel `json:"channel,omitempty"`
	Message        string  `json:"message,omitempty"`
	Progress       *int    `json:"progress,omitempty"`
	Error          string  `json:"error,omitempty"`
}

// StatusStore persists Status as JSON at a single well-known path
// (/var/lib/mupibox-ng/updates/status.json in production) so the
// privileged updater process (which may itself restart mupibox-ng mid-
// update, see ROADMAP.md §41.5) and the unprivileged mupibox-ng API can
// share one status without an IPC channel that would itself go away
// during the restart it's reporting on.
type StatusStore struct {
	mu   sync.Mutex
	path string
}

func NewStatusStore(path string) *StatusStore {
	return &StatusStore{path: path}
}

func (s *StatusStore) Write(status Status) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *StatusStore) Read() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return Status{State: StateIdle, Stage: StagePreparing}, nil
	}
	if err != nil {
		return Status{}, err
	}
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, err
	}
	return status, nil
}
