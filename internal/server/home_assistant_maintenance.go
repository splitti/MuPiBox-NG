package server

import (
	"net/http"
	"sync"
	"time"
)

type haMaintenanceJob struct {
	State      string     `json:"state"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}
type haMaintenance struct {
	mu   sync.Mutex
	jobs map[string]haMaintenanceJob
}

func (m *haMaintenance) snapshot() map[string]haMaintenanceJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]haMaintenanceJob{"refresh_library": {State: "idle"}, "restart_ui": {State: "idle"}}
	for k, v := range m.jobs {
		out[k] = v
	}
	return out
}

// One in-flight operation per box, with a cooldown after completion. Requests
// never queue an unbounded set of scans or repeatedly restart the display.
func (m *haMaintenance) start(action string, work func() error) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.State == "running" {
			return false
		}
	}
	if j := m.jobs[action]; j.FinishedAt != nil && time.Since(*j.FinishedAt) < 30*time.Second {
		return false
	}
	if m.jobs == nil {
		m.jobs = make(map[string]haMaintenanceJob)
	}
	m.jobs[action] = haMaintenanceJob{State: "running"}
	go func() {
		state := "succeeded"
		if work() != nil {
			state = "failed"
		}
		now := time.Now().UTC()
		m.mu.Lock()
		m.jobs[action] = haMaintenanceJob{State: state, FinishedAt: &now}
		m.mu.Unlock()
	}()
	return true
}
func (a *API) registerHAMaintenanceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ha/v1/maintenance", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string `json:"action"`
		}
		// Authenticate before parsing or revealing any operation.
		if !a.haV1Check(w, r, "read") {
			return
		}
		if !haV1Parse(w, r, &req) {
			return
		}
		var work func() error
		switch req.Action {
		case "refresh_library":
			if !a.haV1Check(w, r, "library_refresh") {
				return
			}
			if a.librarySnapshot() == nil {
				haV1Error(w, 503, "temporarily_unavailable", "Library unavailable")
				return
			}
			work = a.rescanLibrary
		case "restart_ui":
			if !a.haV1Check(w, r, "ui_restart") {
				return
			}
			if a.haV1CurrentDisplay() != nil || a.HAV1.pairingPending() {
				haV1Error(w, 409, "provider_unavailable", "Pairing active")
				return
			}
			work = func() error { a.uiRestartGeneration.Add(1); return nil }
		default:
			haV1Error(w, 400, "invalid_value", "Unknown maintenance action")
			return
		}
		if !a.haMaintenance.start(req.Action, work) {
			haV1Error(w, 409, "busy", "Maintenance busy or cooling down")
			return
		}
		jsonResponse(w, 202, map[string]any{"success": true, "accepted": true})
	})
}
