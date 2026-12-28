package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mupibox/internal/core"
)

// The host owns optical device access. The SDK receives only opaque srN IDs.
// No shell, arbitrary /dev paths, raw CD reading, or credential exposure.
var opticalIDPattern = regexp.MustCompile(`^sr(?:0|[1-9][0-9]?)$`)

type opticalDrive struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

var scanOpticalDrives = listUSBOpticalDrives
var readOpticalDisc = opticalDiscDetails
var opticalDriveState = opticalDeviceStatus
var opticalDeviceAction = opticalDeviceControl
var lookupOpticalAlbum = opticalLookupMetadata

func listUSBOpticalDrives() []opticalDrive {
	dirs, err := os.ReadDir("/sys/class/block")
	if err != nil {
		return []opticalDrive{}
	}
	result := make([]opticalDrive, 0, 2)
	for _, d := range dirs {
		id := d.Name()
		if !opticalIDPattern.MatchString(id) {
			continue
		}
		info, err := os.Lstat(filepath.Join("/dev", id))
		if err != nil || info.Mode()&os.ModeDevice == 0 || info.Mode()&os.ModeCharDevice != 0 {
			continue
		}
		sysPath := filepath.Join("/sys/class/block", id, "device")
		resolved, err := filepath.EvalSymlinks(sysPath)
		if err != nil || !strings.Contains(resolved, "/usb") {
			continue
		}
		kind, err := os.ReadFile(filepath.Join(sysPath, "type"))
		if err != nil || strings.TrimSpace(string(kind)) != "5" {
			continue
		}
		model, _ := os.ReadFile(filepath.Join(sysPath, "model"))
		label := strings.TrimSpace(string(model))
		if len(label) > 80 {
			label = label[:80]
		}
		if label == "" {
			label = "USB-CD/DVD-Laufwerk"
		}
		result = append(result, opticalDrive{ID: id, Name: label, Status: opticalDriveState(id)})
		if len(result) >= 8 {
			break
		}
	}
	return result
}
func knownOpticalDrive(id string) bool {
	if !opticalIDPattern.MatchString(id) {
		return false
	}
	for _, d := range scanOpticalDrives() {
		if d.ID == id {
			return true
		}
	}
	return false
}
func (a *API) opticalSourceOnDevice(id string) bool {
	if a.Player == nil {
		return false
	}
	s := a.Player.Status()
	return (s.State == "playing" || s.State == "paused") && s.FolderID == "optical:"+id &&
		s.Index >= 0 && s.Index < len(s.Queue) && s.Queue[s.Index].Provider == "optical"
}
func (a *API) opticalStopDevice(id string) {
	if a.Player != nil && a.opticalSourceOnDevice(id) {
		_ = a.Player.Execute(core.Command{Action: "optical_stop", OpticalDevice: id})
	}
}
func (a *API) handlePluginOpticalBridge(w http.ResponseWriter, r *http.Request, method string, payload json.RawMessage) {
	w.Header().Set("Cache-Control", "no-store")
	// Serialize device-changing operations with the native CD-import start.
	if method != "optical.list" && method != "optical.status" {
		a.opticalOperationMu.Lock()
		defer a.opticalOperationMu.Unlock()
		if a.cdImport.running() {
			problem(w, http.StatusConflict, errors.New("CD import in progress"))
			return
		}
	}
	if len(payload) > 512 {
		problem(w, 400, errors.New("oversized optical payload"))
		return
	}
	var input struct {
		Device   string  `json:"device"`
		DiscID   string  `json:"discId"`
		Track    int     `json:"track"`
		Action   string  `json:"action"`
		Position float64 `json:"position"`
	}
	raw := payload
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		problem(w, 400, errors.New("invalid optical request"))
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		problem(w, 400, errors.New("unexpected optical request data"))
		return
	}

	if method == "optical.list" || method == "optical.status" {
		if input.Device != "" || input.DiscID != "" || input.Track != 0 || input.Action != "" || input.Position != 0 {
			problem(w, 400, errors.New("unexpected optical arguments"))
			return
		}
		if method == "optical.list" {
			jsonResponse(w, 200, map[string]any{"devices": scanOpticalDrives()})
			return
		}
		result := map[string]any{"active": false}
		if a.Player != nil {
			state := a.Player.Status()
			if state.Index >= 0 && state.Index < len(state.Queue) && state.Queue[state.Index].Provider == "optical" &&
				(state.State == "playing" || state.State == "paused") {
				id := strings.TrimPrefix(state.FolderID, "optical:")
				// Clear a stale playback if USB media disappeared mid-track.
				driveStatus := opticalDriveState(id)
				if !knownOpticalDrive(id) || driveStatus == "unavailable" || driveStatus == "empty" || driveStatus == "tray-open" {
					a.opticalStopDevice(id)
				} else {
					result = map[string]any{"active": true, "device": id, "state": state.State, "track": state.Index + 1,
						"tracks": len(state.Queue), "position": state.Position, "duration": state.Duration, "volume": state.Volume}
				}
			}
		}
		jsonResponse(w, 200, result)
		return
	}

	if !opticalIDPattern.MatchString(input.Device) {
		problem(w, 400, errors.New("invalid USB CD drive ID"))
		return
	}
	if method == "optical.transport" && input.Action == "stop" {
		if input.Track != 0 || input.Position != 0 || !opticalMBID.MatchString(input.DiscID) {
			problem(w, 400, errors.New("invalid stop request"))
			return
		}
		if a.Player == nil {
			problem(w, 503, errors.New("audio player unavailable"))
			return
		}
		if err := a.Player.Execute(core.Command{Action: "optical_stop", OpticalDevice: input.Device}); err != nil {
			problem(w, 409, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	if !knownOpticalDrive(input.Device) {
		problem(w, 404, errors.New("USB CD drive unavailable"))
		return
	}
	switch method {
	case "optical.disc", "optical.play", "optical.metadata", "optical.transport", "optical.seek":
		if input.Action != "" && method != "optical.transport" {
			problem(w, 400, errors.New("unexpected action"))
			return
		}
		if !opticalMBID.MatchString(input.DiscID) && method != "optical.disc" {
			problem(w, 400, errors.New("current disc ID required"))
			return
		}
		disc, err := readOpticalDisc(input.Device)
		if err != nil {
			if a.opticalSourceOnDevice(input.Device) {
				a.opticalStopDevice(input.Device)
			}
			problem(w, 409, fmt.Errorf("no readable audio CD: %w", err))
			return
		}
		if method == "optical.disc" {
			if input.Track != 0 || input.DiscID != "" || input.Position != 0 {
				problem(w, 400, errors.New("unexpected disc arguments"))
				return
			}
			jsonResponse(w, 200, disc)
			return
		}
		if disc.DiscID != input.DiscID {
			a.opticalStopDevice(input.Device)
			problem(w, 409, errors.New("audio CD changed; refresh disc"))
			return
		}
		switch method {
		case "optical.metadata":
			if input.Track != 0 || input.Position != 0 {
				problem(w, 400, errors.New("unexpected metadata arguments"))
				return
			}
			album, err := lookupOpticalAlbum(r.Context(), disc)
			if err != nil {
				problem(w, 502, errors.New("no online metadata for this CD"))
				return
			}
			current, err := readOpticalDisc(input.Device)
			if err != nil || current.DiscID != disc.DiscID {
				problem(w, 409, errors.New("audio CD changed during metadata lookup"))
				return
			}
			jsonResponse(w, 200, album)
			return
		case "optical.play":
			if input.Position != 0 || input.Action != "" {
				problem(w, 400, errors.New("unexpected play arguments"))
				return
			}
			track := input.Track
			if track == 0 {
				track = disc.First
			}
			if track < disc.First || track > disc.Last {
				problem(w, 400, errors.New("track outside CD"))
				return
			}
			if a.Player == nil {
				problem(w, 503, errors.New("audio player unavailable"))
				return
			}
			// The time of the apps and the listening time are two limits.
			if err := a.parentalCommandAllowed(core.Command{Action: "optical"}); err != nil {
				problem(w, 403, err)
				return
			}
			if err := a.pauseSpotifyIfPlaying("optical"); err != nil {
				problem(w, 409, err)
				return
			}
			cmd := core.Command{Action: "optical", OpticalDevice: input.Device, OpticalFirst: disc.First,
				OpticalLast: disc.Last, OpticalTrack: track}
			if album, ok := opticalCachedAlbum(disc.DiscID); ok {
				cmd.OpticalAlbum = album.Title
				cmd.OpticalArtist = album.Artist
				cmd.OpticalTrackTitles = album.TrackTitles
			}
			if err := a.Player.Execute(cmd); err != nil {
				problem(w, 409, err)
				return
			}
			jsonResponse(w, 200, map[string]any{"playing": true, "track": track, "discId": disc.DiscID})
			return
		case "optical.transport":
			if input.Track != 0 || input.Position != 0 {
				problem(w, 400, errors.New("unexpected transport arguments"))
				return
			}
			actions := map[string]string{"toggle": "optical_toggle", "next": "optical_next", "previous": "optical_previous", "stop": "optical_stop"}
			action, ok := actions[input.Action]
			if !ok {
				problem(w, 400, errors.New("invalid CD transport action"))
				return
			}
			if a.Player == nil {
				problem(w, 503, errors.New("audio player unavailable"))
				return
			}
			if err := a.parentalCommandAllowed(core.Command{Action: action}); err != nil {
				problem(w, 403, err)
				return
			}
			if action != "optical_stop" {
				if err := a.pauseSpotifyIfPlaying("optical"); err != nil {
					problem(w, 409, err)
					return
				}
			}
			if err := a.Player.Execute(core.Command{Action: action, OpticalDevice: input.Device}); err != nil {
				problem(w, 409, err)
				return
			}
			jsonResponse(w, 200, map[string]bool{"ok": true})
			return
		case "optical.seek":
			if input.Track != 0 || input.Action != "" || math.IsNaN(input.Position) || math.IsInf(input.Position, 0) ||
				input.Position < 0 || input.Position > 7*3600 {
				problem(w, 400, errors.New("invalid CD seek position"))
				return
			}
			if a.Player == nil {
				problem(w, 503, errors.New("audio player unavailable"))
				return
			}
			if err := a.Player.Execute(core.Command{Action: "optical_seek", OpticalDevice: input.Device,
				Value: input.Position}); err != nil {
				problem(w, 409, err)
				return
			}
			jsonResponse(w, 200, map[string]bool{"ok": true})
			return
		}
	case "optical.drive":
		if input.DiscID != "" || input.Track != 0 || input.Position != 0 ||
			(input.Action != "eject" && input.Action != "close" && input.Action != "spindown") {
			problem(w, 400, errors.New("invalid drive action"))
			return
		}
		// A requested eject/spindown stops only this drive's CD, never
		// another drive or another (NAS/Spotify) source.
		if input.Action != "close" {
			a.opticalStopDevice(input.Device)
		}
		if err := opticalDeviceAction(input.Device, input.Action); err != nil {
			problem(w, 409, fmt.Errorf("USB CD tray: %w", err))
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	problem(w, 400, errors.New("unsupported optical method"))
}
