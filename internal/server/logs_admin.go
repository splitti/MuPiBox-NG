package server

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/debuglog"
	"mupibox/internal/logredact"
	"mupibox/internal/updater"
)

// Admin log viewer: the persistent update logs (internal/updater's
// updatelog.go) and redacted journal excerpts of fixed sources through the
// system agent.

var (
	updateLogDir     = updater.DefaultUpdateLogDir
	updateLogName    = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[A-Za-z0-9._+-]{1,64}\.log$`)
	updateLogVersion = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-(.+)\.log$`)
)

const maxUpdateLogBytes = 2 << 20

// The verbose player log switches itself off; the deadline survives a
// backend restart.
var debugLogUntilPath = "/var/lib/mupibox-ng/debug-log-until"

var debugLogDurations = map[int]bool{0: true, 1: true, 4: true, 24: true}

func loadDebugLogUntil() {
	raw, err := os.ReadFile(debugLogUntilPath)
	if err != nil {
		return
	}
	if deadline, err := time.Parse(time.RFC3339, strings.TrimSpace(string(raw))); err == nil {
		debuglog.SetUntil(deadline)
	}
}

func setDebugLogHours(hours int) error {
	if hours == 0 {
		debuglog.SetUntil(time.Time{})
		if err := os.Remove(debugLogUntilPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	deadline := time.Now().Add(time.Duration(hours) * time.Hour)
	debuglog.SetUntil(deadline)
	return os.WriteFile(debugLogUntilPath, []byte(deadline.Format(time.RFC3339)+"\n"), 0o600)
}

func debugLogState() map[string]any {
	state := map[string]any{"enabled": debuglog.Enabled()}
	if until := debuglog.Until(); !until.IsZero() {
		state["until"] = until.Format(time.RFC3339)
	}
	return state
}

type updateLogInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Started string `json:"started"`
	Size    int64  `json:"size"`
	Result  string `json:"result"` // confirmed, rolled_back, retry, failed, running, unknown
}

// updateLogResult reads the outcome from the last decisive line.
func updateLogResult(lines []string) string {
	result := "unknown"
	for _, line := range lines {
		switch {
		// Recovery results whose names contain an older one come first.
		case strings.Contains(line, "result=rolled_back_unhealthy"), strings.Contains(line, "result=rolled_back_unverified"),
			strings.Contains(line, "result=marker_unreadable"), strings.Contains(line, "result=rollback_waiting"):
			result = "failed"
		case strings.Contains(line, "result=rollback_retry_scheduled"), strings.Contains(line, "result=rollback_scheduled"):
			result = "retry"
		case strings.Contains(line, "result=rollback_restored"):
			result = "running"
		case strings.Contains(line, "result=confirmed"):
			result = "confirmed"
		case strings.Contains(line, "result=rolled_back"):
			result = "rolled_back"
		case strings.Contains(line, "result=retry_scheduled"):
			result = "retry"
		case strings.Contains(line, "result=recovery_failed"), strings.Contains(line, "result=inconsistent"):
			result = "failed"
		case strings.Contains(line, " (failed) "), strings.Contains(line, "mupibox-updater:"):
			result = "failed"
		case strings.Contains(line, "update: reboot_pending"):
			result = "running"
		case strings.Contains(line, "update wrapper finished (exit "):
			if !strings.Contains(line, "(exit 0)") && result != "running" {
				result = "failed"
			}
		}
	}
	return result
}

func readUpdateLog(name string) ([]string, error) {
	if !updateLogName.MatchString(name) {
		return nil, errors.New("invalid log name")
	}
	file, err := os.Open(filepath.Join(updateLogDir, name))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info, err := file.Stat(); err == nil && info.Size() > maxUpdateLogBytes {
		_, _ = file.Seek(info.Size()-maxUpdateLogBytes, 0)
	}
	var lines []string
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		lines = append(lines, logredact.Line(scanner.Text()))
	}
	return lines, scanner.Err()
}

func listUpdateLogs() []updateLogInfo {
	paths, _ := filepath.Glob(filepath.Join(updateLogDir, "*.log"))
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	logs := []updateLogInfo{}
	for _, path := range paths {
		name := filepath.Base(path)
		if !updateLogName.MatchString(name) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		entry := updateLogInfo{Name: name, Size: info.Size()}
		if match := updateLogVersion.FindStringSubmatch(name); match != nil {
			entry.Version = match[1]
		}
		if started, err := time.ParseInLocation("20060102-150405", name[:15], time.Local); err == nil {
			entry.Started = started.Format(time.RFC3339)
		}
		lines, _ := readUpdateLog(name)
		entry.Result = updateLogResult(lines)
		logs = append(logs, entry)
	}
	return logs
}

func (a *API) registerLogRoutes(mux *http.ServeMux) {
	loadDebugLogUntil()
	mux.HandleFunc("GET /api/admin/logs/settings", func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{"debug": debugLogState()}
		if a.Connectivity == nil {
			out["journal_error"] = "system agent unavailable"
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			storage, err := a.Connectivity.JournalStorage(ctx, nil)
			cancel()
			if err != nil {
				out["journal_error"] = err.Error()
			} else {
				out["journal"] = storage
			}
		}
		jsonResponse(w, http.StatusOK, out)
	})
	mux.HandleFunc("PUT /api/admin/logs/journal-storage", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 95*time.Second)
		defer cancel()
		storage, err := a.Connectivity.JournalStorage(ctx, &input.Enabled)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, storage)
	})
	mux.HandleFunc("PUT /api/admin/logs/debug", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Hours int `json:"hours"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if !debugLogDurations[input.Hours] {
			problem(w, http.StatusBadRequest, errors.New("hours must be 0, 1, 4 or 24"))
			return
		}
		if err := setDebugLogHours(input.Hours); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, debugLogState())
	})
	mux.HandleFunc("GET /api/admin/logs/updates", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, map[string]any{"logs": listUpdateLogs()})
	})
	mux.HandleFunc("GET /api/admin/logs/updates/{name}", func(w http.ResponseWriter, r *http.Request) {
		lines, err := readUpdateLog(r.PathValue("name"))
		if err != nil {
			problem(w, http.StatusNotFound, errors.New("update log not found"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"name": r.PathValue("name"), "lines": lines, "result": updateLogResult(lines)})
	})
	mux.HandleFunc("GET /api/admin/logs/journal", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		query := r.URL.Query()
		lines, _ := strconv.Atoi(query.Get("lines"))
		boot := 0
		if query.Get("boot") == "previous" {
			boot = -1
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		data, err := a.Connectivity.Journal(ctx, query.Get("source"), lines, boot, query.Get("priority"))
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
}
