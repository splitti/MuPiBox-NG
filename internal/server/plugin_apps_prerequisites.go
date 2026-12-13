package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const pluginWebEnginePackage = "qml6-module-qtwebengine"

type pluginWebEngineStatus struct {
	Installed    bool   `json:"installed"`
	Package      string `json:"package"`
	InstallState string `json:"install_state"`
}
type pluginCameraDeviceStatus struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Accessible bool   `json:"accessible"`
}
type pluginCameraStatus struct {
	Devices              []pluginCameraDeviceStatus `json:"devices"`
	FFmpegInstalled      bool                       `json:"ffmpeg_installed"`
	ServiceUser          string                     `json:"service_user"`
	ConfiguredVideoGroup bool                       `json:"configured_video_group"`
	ActiveVideoGroup     bool                       `json:"active_video_group"`
	RepairState          string                     `json:"repair_state"`
}
type pluginPrerequisiteStatus struct {
	WebEngine pluginWebEngineStatus `json:"webengine"`
	Camera    pluginCameraStatus    `json:"camera"`
}

// The backend and ffmpeg run as the MuPiBox service account, not the
// interactive DietPi login. Check that account and this process separately:
// group changes only affect services after they are restarted.
func pluginVideoGroupStatus() (configured, active bool) {
	group, err := user.LookupGroup("video")
	if err != nil {
		return false, false
	}
	videoGID, err := strconv.Atoi(group.Gid)
	if err != nil {
		return false, false
	}
	if account, err := user.Lookup("mupibox"); err == nil {
		if ids, err := account.GroupIds(); err == nil {
			for _, id := range ids {
				if id == group.Gid {
					configured = true
				}
			}
		}
	}
	if os.Getegid() == videoGID {
		active = true
	}
	if ids, err := os.Getgroups(); err == nil {
		for _, id := range ids {
			if id == videoGID {
				active = true
			}
		}
	}
	return
}

func pluginWebEngineAvailable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "dpkg-query", "-W", "-f=${Status}", pluginWebEnginePackage).Output()
	return err == nil && strings.TrimSpace(string(out)) == "install ok installed"
}

// Read-only status of the fixed installer units, never a caller-provided unit.
func pluginInstallerState(unit string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", "--property=LoadState,ActiveState", unit).Output()
	if err != nil {
		return "unknown"
	}
	load, active := "", ""
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "LoadState=") {
			load = strings.TrimPrefix(line, "LoadState=")
		}
		if strings.HasPrefix(line, "ActiveState=") {
			active = strings.TrimPrefix(line, "ActiveState=")
		}
	}
	if load != "loaded" {
		return "unavailable"
	}
	switch active {
	case "inactive", "active", "activating", "failed":
		return active
	default:
		return "unknown"
	}
}

func pluginCameraReadable(id string) bool {
	if !cameraDeviceID.MatchString(id) {
		return false
	}
	// access(2) does not open a capture stream or take ownership of the
	// camera. ffmpeg performs the actual read only after on-screen consent.
	return syscall.Access("/dev/"+id, 6 /* POSIX R_OK | W_OK */) == nil
}

func pluginPrerequisites() pluginPrerequisiteStatus {
	_, ffmpegErr := exec.LookPath("ffmpeg")
	configured, active := pluginVideoGroupStatus()
	username := "unknown"
	if current, err := user.Current(); err == nil {
		username = current.Username
	}
	devices := make([]pluginCameraDeviceStatus, 0)
	for _, camera := range webcamList() {
		devices = append(devices, pluginCameraDeviceStatus{
			ID: camera.ID, Name: camera.Name, Accessible: pluginCameraReadable(camera.ID),
		})
	}
	return pluginPrerequisiteStatus{
		WebEngine: pluginWebEngineStatus{Installed: pluginWebEngineAvailable(), Package: pluginWebEnginePackage, InstallState: pluginInstallerState("mupibox-plugin-webengine.service")},
		Camera: pluginCameraStatus{Devices: devices, FFmpegInstalled: ffmpegErr == nil,
			ServiceUser: username, ConfiguredVideoGroup: configured, ActiveVideoGroup: active, RepairState: pluginInstallerState("mupibox-plugin-camera-permissions.service")},
	}
}

func (a *API) registerPluginPrerequisiteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/plugin-apps/prerequisites", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, pluginPrerequisites())
	})
	mux.HandleFunc("POST /api/admin/plugin-apps/prerequisites/webengine/install", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if pluginWebEngineAvailable() {
			jsonResponse(w, http.StatusOK, map[string]bool{"installed": true})
			return
		}
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("MuPiBox system agent is unavailable"))
			return
		}
		if err := a.Connectivity.InstallPluginWebEngine(r.Context()); err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]bool{"started": true})
	})
	mux.HandleFunc("POST /api/admin/plugin-apps/prerequisites/camera/permissions", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("MuPiBox system agent is unavailable"))
			return
		}
		if err := a.Connectivity.RepairPluginCameraPermissions(r.Context()); err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]bool{"started": true})
	})
}
