package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	dietPiVersionPath          = "/boot/dietpi/.version"
	dietPiAvailablePath        = "/run/dietpi/.update_available"
	dietPiUpdateStateDirectory = "/var/lib/mupibox-dietpi-updates"
)

var dietPiVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

type dietPiUpdateJob struct {
	Mode          string `json:"mode"`
	State         string `json:"state"`
	Step          string `json:"step"`
	UpdatedAt     int64  `json:"updated_at"`
	Error         string `json:"error,omitempty"`
	TargetVersion string `json:"target_version,omitempty"`
}

func installedDietPiVersion() string {
	contents, err := os.ReadFile(dietPiVersionPath)
	if err != nil {
		return ""
	}
	components := map[string]string{}
	for _, line := range strings.Split(string(contents), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "=", 2)
		if len(parts) != 2 {
			continue
		}
		switch parts[0] {
		case "G_DIETPI_VERSION_CORE", "G_DIETPI_VERSION_SUB", "G_DIETPI_VERSION_RC":
			components[parts[0]] = parts[1]
		}
	}
	version := strings.Join([]string{
		components["G_DIETPI_VERSION_CORE"], components["G_DIETPI_VERSION_SUB"], components["G_DIETPI_VERSION_RC"],
	}, ".")
	if !dietPiVersionPattern.MatchString(version) {
		return ""
	}
	return version
}

func newerDietPiVersion(current, candidate string) bool {
	if !dietPiVersionPattern.MatchString(current) || !dietPiVersionPattern.MatchString(candidate) {
		return false
	}
	currentParts := strings.Split(current, ".")
	candidateParts := strings.Split(candidate, ".")
	for index := 0; index < 3; index++ {
		left, err1 := strconv.Atoi(currentParts[index])
		right, err2 := strconv.Atoi(candidateParts[index])
		if err1 != nil || err2 != nil {
			return false
		}
		if right > left {
			return true
		}
		if right < left {
			return false
		}
	}
	return false
}

func cachedDietPiAvailableVersion() string {
	contents, err := os.ReadFile(dietPiAvailablePath)
	if err != nil {
		return ""
	}
	candidate := strings.TrimSpace(string(contents))
	if !dietPiVersionPattern.MatchString(candidate) {
		return ""
	}
	return candidate
}

func readDietPiUpdateJob() (*dietPiUpdateJob, error) {
	file, err := os.Open(filepath.Join(dietPiUpdateStateDirectory, "status.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var job dietPiUpdateJob
	if err := json.NewDecoder(io.LimitReader(file, 16*1024)).Decode(&job); err != nil {
		return nil, err
	}
	if job.State == "running" && time.Since(time.Unix(job.UpdatedAt, 0)) > 2*time.Hour {
		job.State = "interrupted"
		job.Step = "Update status is stale. Check DietPi version and update logs."
	}
	return &job, nil
}

func readDietPiUpdateLog() string {
	file, err := os.Open(filepath.Join(dietPiUpdateStateDirectory, "dietpi.log"))
	if err != nil {
		return ""
	}
	defer file.Close()
	if stat, err := file.Stat(); err == nil && stat.Size() > 24*1024 {
		_, _ = file.Seek(-24*1024, io.SeekEnd)
	}
	data, _ := io.ReadAll(io.LimitReader(file, 24*1024))
	return strings.ToValidUTF8(string(data), "")
}

func (a *API) dietPiUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdminProtected(w, r) {
		return
	}
	job, err := readDietPiUpdateJob()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	installed := installedDietPiVersion()
	latest := cachedDietPiAvailableVersion()
	jsonResponse(w, http.StatusOK, map[string]any{
		"installed":        installed,
		"available":        latest,
		"update_available": newerDietPiVersion(installed, latest),
		"supported":        installed != "",
		"job":              job,
		"log":              readDietPiUpdateLog(),
	})
}

func (a *API) dietPiUpdateStart(w http.ResponseWriter, r *http.Request) {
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
	if input.Mode != "check" && input.Mode != "install" {
		problem(w, http.StatusBadRequest, errors.New("invalid DietPi update mode"))
		return
	}
	if installedDietPiVersion() == "" {
		problem(w, http.StatusConflict, errors.New("DietPi is not installed"))
		return
	}
	if a.Connectivity == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
		return
	}
	job, err := readDietPiUpdateJob()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	if job != nil && job.State == "running" {
		problem(w, http.StatusConflict, errors.New("DietPi maintenance is already running"))
		return
	}
	if osJob, _, err := getOSPackageState(); err == nil && osJob != nil && osJob.State == "running" {
		problem(w, http.StatusConflict, errors.New("Debian package update is in progress"))
		return
	}
	if _, err := os.Stat("/opt/mupibox-release/state/pending.json"); err == nil {
		problem(w, http.StatusConflict, errors.New("MuPiBox release confirmation or rollback is pending"))
		return
	}
	if input.Mode == "install" {
		if !a.pluginUpdatesIdle(w) {
			return
		}
		current, latest := installedDietPiVersion(), cachedDietPiAvailableVersion()
		if !newerDietPiVersion(current, latest) {
			problem(w, http.StatusConflict, errors.New("check for a new DietPi release before installing"))
			return
		}
	}
	if err := a.Connectivity.StartDietPiUpdate(r.Context(), input.Mode); err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	jsonResponse(w, http.StatusAccepted, map[string]any{"started": true, "mode": input.Mode})
}
