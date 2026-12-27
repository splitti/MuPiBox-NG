package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var osPackageStateDirectory = "/var/lib/mupibox-os-updates"

type osPackagePlan struct {
	Count          int      `json:"count"`
	Packages       []string `json:"packages"`
	RemoveCount    int      `json:"remove_count"`
	RemovePackages []string `json:"remove_packages"`
}

type osPackagePreview struct {
	CheckedAt   int64         `json:"checked_at"`
	Upgrade     osPackagePlan `json:"upgrade"`
	FullUpgrade osPackagePlan `json:"full_upgrade"`
	Debian      string        `json:"debian"`
	DietPi      string        `json:"dietpi"`
}

type osPackageJob struct {
	Mode              string `json:"mode"`
	State             string `json:"state"`
	Step              string `json:"step"`
	Progress          *int   `json:"progress"`
	UpdatedAt         int64  `json:"updated_at"`
	Changed           int    `json:"changed"`
	Error             string `json:"error"`
	RebootRequired    bool   `json:"reboot_required"`
	RebootRecommended bool   `json:"reboot_recommended"`
	Debian            string `json:"debian,omitempty"`
	DietPi            string `json:"dietpi,omitempty"`
}

func readOSPackageJSON(name string, target any) error {
	file, err := os.Open(filepath.Join(osPackageStateDirectory, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewDecoder(file).Decode(target)
}

func getOSPackageState() (*osPackageJob, *osPackagePreview, error) {
	var job osPackageJob
	if err := readOSPackageJSON("status.json", &job); err != nil {
		return nil, nil, err
	}
	var preview osPackagePreview
	if err := readOSPackageJSON("preview.json", &preview); err != nil {
		return nil, nil, err
	}
	var jobPtr *osPackageJob
	if job.State != "" {
		if job.State == "running" && time.Since(time.Unix(job.UpdatedAt, 0)) > 2*time.Hour {
			job.State, job.Step, job.Error = "failed", "Abgebrochen", "Seit über zwei Stunden kein Fortschritt"
		}
		jobPtr = &job
	}
	var previewPtr *osPackagePreview
	if preview.CheckedAt > 0 {
		previewPtr = &preview
	}
	return jobPtr, previewPtr, nil
}

// Only the update history file is read by the browser. No arbitrary path or
// execution arguments can be supplied, and output is capped at 24 KiB.
func readOSPackageLog() string {
	file, err := os.Open(filepath.Join(osPackageStateDirectory, "apt.log"))
	if err != nil {
		return ""
	}
	defer file.Close()
	if info, err := file.Stat(); err == nil && info.Size() > 24*1024 {
		_, _ = file.Seek(-24*1024, io.SeekEnd)
	}
	data, _ := io.ReadAll(io.LimitReader(file, 24*1024))
	return strings.ToValidUTF8(string(data), "")
}

func (a *API) osPackageStatus(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdminProtected(w, r) {
		return
	}
	job, preview, err := getOSPackageState()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"job": job, "preview": preview, "log": readOSPackageLog(),
		"preview_valid": preview != nil && time.Since(time.Unix(preview.CheckedAt, 0)) < 30*time.Minute,
	})
}

func (a *API) osPackageStart(w http.ResponseWriter, r *http.Request) {
	// A privileged package manager operation is never available on an
	// unprotected first-run box. /api/admin/* already requires the session.
	if !a.requireAdminProtected(w, r) {
		return
	}
	var input struct {
		Mode string `json:"mode"`
	}
	if err := decode(w, r, &input); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	switch input.Mode {
	case "check", "upgrade", "full-upgrade":
	default:
		problem(w, http.StatusBadRequest, errors.New("unknown OS package update mode"))
		return
	}
	if a.Connectivity == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
		return
	}
	job, preview, err := getOSPackageState()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	if job != nil && job.State == "running" {
		problem(w, http.StatusConflict, errors.New("an OS package operation is already running"))
		return
	}
	if input.Mode != "check" {
		if !a.pluginUpdatesIdle(w) {
			return
		}
		if preview == nil || time.Since(time.Unix(preview.CheckedAt, 0)) > 30*time.Minute {
			problem(w, http.StatusConflict, errors.New("check for OS package updates before installing"))
			return
		}
		plan := preview.Upgrade
		if input.Mode == "full-upgrade" {
			plan = preview.FullUpgrade
		}
		if plan.RemoveCount > 0 {
			problem(w, http.StatusConflict, errors.New("update requires package removals and is blocked"))
			return
		}
	}
	if err := a.Connectivity.StartOSPackageUpdate(r.Context(), input.Mode); err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	jsonResponse(w, http.StatusAccepted, map[string]any{"started": true, "mode": input.Mode})
}
