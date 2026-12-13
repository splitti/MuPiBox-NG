package server

import (
	"fmt"
	"net/http"

	"mupibox/internal/telemetry"
)

func (a *API) registerTelemetryRoutes(mux *http.ServeMux) {
	authorize := func(w http.ResponseWriter, r *http.Request) bool {
		_, protected, err := a.adminPasswordHash()
		if err != nil {
			problem(w, 500, err)
			return false
		}
		if !protected || !a.adminAuthenticated(r) {
			problem(w, http.StatusUnauthorized, fmt.Errorf("administrator login required"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/telemetry", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		if a.Telemetry == nil {
			problem(w, 503, fmt.Errorf("statistics unavailable"))
			return
		}
		status, err := a.Telemetry.Status()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, status)
	})
	mux.HandleFunc("PUT /api/admin/telemetry", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		if a.Telemetry == nil {
			problem(w, 503, fmt.Errorf("statistics unavailable"))
			return
		}
		var request struct {
			Enabled *bool `json:"enabled"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		if request.Enabled == nil {
			problem(w, 400, fmt.Errorf("enabled must be true or false"))
			return
		}
		if err := a.Telemetry.SetEnabled(*request.Enabled); err != nil {
			problem(w, 500, err)
			return
		}
		status, err := a.Telemetry.Status()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, status)
	})
	mux.HandleFunc("PUT /api/admin/telemetry/notices", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		if a.Telemetry == nil {
			problem(w, 503, fmt.Errorf("statistics unavailable"))
			return
		}
		var request struct {
			Donation   *bool `json:"donation_popup_enabled"`
			Statistics *bool `json:"statistics_popup_enabled"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		if request.Donation == nil || request.Statistics == nil {
			problem(w, 400, fmt.Errorf("both popup options required"))
			return
		}
		if err := a.Telemetry.SetPopupPreferences(*request.Donation, *request.Statistics); err != nil {
			problem(w, 500, err)
			return
		}
		status, err := a.Telemetry.Status()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, status)
	})
	mux.HandleFunc("POST /api/admin/telemetry/donation-shown", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		if a.Telemetry == nil {
			problem(w, 503, fmt.Errorf("statistics unavailable"))
			return
		}
		status, err := a.Telemetry.MarkDonationShown()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, status)
	})
	mux.HandleFunc("POST /api/admin/telemetry/reminder-shown", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		if a.Telemetry == nil {
			problem(w, 503, fmt.Errorf("statistics unavailable"))
			return
		}
		status, err := a.Telemetry.MarkReminderShown()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, status)
	})
	mux.HandleFunc("POST /api/admin/telemetry/send", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		if a.Telemetry == nil {
			problem(w, 503, fmt.Errorf("statistics unavailable"))
			return
		}
		status, err := a.Telemetry.Status()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if !status.Enabled {
			problem(w, 409, fmt.Errorf("statistics opt-in required"))
			return
		}
		a.Telemetry.TriggerNow()
		jsonResponse(w, 202, map[string]bool{"queued": true})
	})
}

// Compile-time guarantee: a future refactor retains the dedicated telemetry package.
var _ = telemetry.ConsentVersion
