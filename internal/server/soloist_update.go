package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	soloistBinaryPath       = "/usr/local/lib/mupibox-ng/soloist"
	soloistUpdateStatusPath = "/var/lib/mupibox-ng/spotify/soloist-update-status.json"
	soloistLifetimeDays     = 90
	soloistAutoWindowDays   = 14
)

var soloistBuildPattern = regexp.MustCompile(`build\s+([0-9]+)`)

type soloistUpdateStatus struct {
	Installed      bool   `json:"installed"`
	Version        string `json:"version,omitempty"`
	InstalledBuild int64  `json:"installed_build,omitempty"`
	BuildDate      string `json:"build_date,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	DaysRemaining  int    `json:"days_remaining"`
	AutoUpdate     bool   `json:"auto_update"`
	AutoWindowDays int    `json:"auto_window_days"`
	State          string `json:"state,omitempty"`
	Message        string `json:"message,omitempty"`
	LatestVersion  string `json:"latest_version,omitempty"`
	LatestBuild    int64  `json:"latest_build,omitempty"`
	LastCheck      string `json:"last_check,omitempty"`
	Updated        bool   `json:"updated,omitempty"`
}

type soloistUpdateStateFile struct {
	State         string `json:"state"`
	Message       string `json:"message"`
	LatestVersion string `json:"latest_version"`
	LatestBuild   int64  `json:"latest_build"`
	LastCheck     string `json:"last_check"`
	Updated       bool   `json:"updated"`
}

func parseSoloistBuild(version string) (int64, bool) {
	match := soloistBuildPattern.FindStringSubmatch(version)
	if len(match) != 2 {
		return 0, false
	}
	build, err := strconv.ParseInt(match[1], 10, 64)
	return build, err == nil && build > 0
}

func inspectSoloistBuild(path string, now time.Time) soloistUpdateStatus {
	status := soloistUpdateStatus{AutoUpdate: true, AutoWindowDays: soloistAutoWindowDays}
	if _, err := os.Stat(path); err != nil {
		status.State = "not_installed"
		return status
	}
	output, err := exec.Command(path, "--version").CombinedOutput()
	if err != nil {
		status.State = "failed"
		status.Message = "Soloist-Version konnte nicht gelesen werden."
		return status
	}
	version := strings.TrimSpace(string(output))
	status.Installed = true
	status.Version = version
	build, ok := parseSoloistBuild(version)
	if !ok {
		status.State = "failed"
		status.Message = "Soloist-Build-Zeitstempel fehlt."
		return status
	}
	status.InstalledBuild = build
	buildTime := time.Unix(build, 0).UTC()
	expiry := buildTime.Add(soloistLifetimeDays * 24 * time.Hour)
	status.BuildDate = buildTime.Format(time.RFC3339)
	status.ExpiresAt = expiry.Format(time.RFC3339)
	remaining := int(expiry.Sub(now.UTC()).Hours() / 24)
	status.DaysRemaining = remaining
	if remaining <= soloistAutoWindowDays {
		status.State = "update_window"
	} else {
		status.State = "waiting"
	}
	return status
}

func (a *API) currentSoloistUpdateStatus() soloistUpdateStatus {
	status := inspectSoloistBuild(soloistBinaryPath, time.Now())
	raw, err := os.ReadFile(soloistUpdateStatusPath)
	if err != nil {
		return status
	}
	var saved soloistUpdateStateFile
	if json.Unmarshal(raw, &saved) != nil {
		return status
	}
	if saved.State != "" {
		status.State = saved.State
	}
	status.Message = saved.Message
	status.LatestVersion = saved.LatestVersion
	status.LatestBuild = saved.LatestBuild
	status.LastCheck = saved.LastCheck
	status.Updated = saved.Updated
	if (status.State == "checking" || status.State == "updating") && saved.LastCheck != "" {
		if checked, err := time.Parse(time.RFC3339, saved.LastCheck); err == nil && time.Since(checked) > 10*time.Minute {
			status.State = "failed"
			status.Message = "Soloist-Aktualisierung wurde nicht sauber abgeschlossen."
		}
	}
	return status
}
