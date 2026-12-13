package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
)

const adminRecordingLimit = 120 * time.Second

type adminRecordRequest struct {
	Action           string `json:"action"`
	Path             string `json:"path,omitempty"`
	Device           string `json:"device,omitempty"`
	Data             string `json:"data,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	Token            string `json:"token,omitempty"`
}

type adminLocalRecording struct {
	app, token, path, revision string
	owner                      [32]byte
	lastSeen                   time.Time
	cancel                     context.CancelFunc
	input                      io.WriteCloser
	done                       chan struct{}
	output                     bytes.Buffer
	err                        error
}

var adminRecordMu sync.Mutex
var adminLocal *adminLocalRecording

// ALSA's procfs inventory is the allowlist, not the app-provided string.
var captureLine = regexp.MustCompile(`^\s*([0-9]+)-([0-9]+):\s*(.*)$`)
var captureCount = regexp.MustCompile(`(?:^|:)\s*capture [1-9][0-9]*\s*(?:$|:)`)
var captureCardLine = regexp.MustCompile(`^\s*([0-9]+)\s+\[([A-Za-z0-9_]+)\s*\]:\s*.*? - (.+)$`)
var legacyCaptureID = regexp.MustCompile(`^([0-9]{1,6}):([0-9]{1,6})$`)

type adminCaptureDevice struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	legacyID string
	alsa     string
}

func captureNumber(s string) (string, bool) {
	n, err := strconv.ParseUint(s, 10, 16)
	return strconv.FormatUint(n, 10), err == nil
}

func parseAdminCaptureDevices(pcm, cards string) []adminCaptureDevice {
	type card struct{ id, label string }
	inventory := make(map[string]card)
	for _, line := range strings.Split(cards, "\n") {
		if m := captureCardLine.FindStringSubmatch(line); m != nil {
			if n, ok := captureNumber(m[1]); ok {
				inventory[n] = card{m[2], strings.TrimSpace(m[3])}
			}
		}
	}
	out := []adminCaptureDevice{}
	for _, line := range strings.Split(pcm, "\n") {
		m := captureLine.FindStringSubmatch(line)
		if m == nil || !captureCount.MatchString(m[3]) {
			continue
		}
		cardNo, ok := captureNumber(m[1])
		if !ok {
			continue
		}
		devNo, ok := captureNumber(m[2])
		if !ok {
			continue
		}
		legacy := cardNo + ":" + devNo
		d := adminCaptureDevice{ID: legacy, Label: strings.TrimSpace(strings.SplitN(m[3], ":", 2)[0]), legacyID: legacy, alsa: "plughw:" + cardNo + "," + devNo}
		if c, ok := inventory[cardNo]; ok {
			d.ID = "CARD=" + c.id + ",DEV=" + devNo
			d.alsa = "plughw:" + d.ID
			d.Label = c.label + " (" + d.Label + ", PCM " + devNo + ")"
		}
		out = append(out, d)
	}
	return out
}

func adminCaptureDevices() []adminCaptureDevice {
	pcm, err := os.ReadFile("/proc/asound/pcm")
	if err != nil {
		return []adminCaptureDevice{}
	}
	cards, _ := os.ReadFile("/proc/asound/cards")
	return parseAdminCaptureDevices(string(pcm), string(cards))
}

func resolveAdminCaptureDevice(devices []adminCaptureDevice, id string) (string, bool) {
	// Accept older SDK IDs with or without leading zeroes, but never treat an
	// arbitrary app string as an ALSA device name or FFmpeg argument.
	if m := legacyCaptureID.FindStringSubmatch(id); m != nil {
		c, cok := captureNumber(m[1])
		d, dok := captureNumber(m[2])
		if !cok || !dok {
			return "", false
		}
		id = c + ":" + d
	}
	for _, device := range devices {
		if device.ID == id || device.legacyID == id {
			return device.alsa, true
		}
	}
	return "", false
}
func adminRecordingPermission(manager *pluginapps.Manager, id string) bool {
	allowed, err := manager.EffectiveAdminCapabilityGranted(id, "audio.record")
	if err != nil || !allowed {
		return false
	}
	grants, err := manager.AppPermissionGrantsGet(id)
	return err == nil && grants["shared-assets"]
}
func adminRecordingPath(app pluginapps.App, name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return (ext == ".ogg" || ext == ".webm") && adminFileAllowed(name, app.Admin.Directories)
}
func (a *API) handleAdminAudioRecord(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, app pluginapps.App, raw json.RawMessage) {
	var p adminRecordRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF {
		problem(w, 400, errors.New("invalid recording request"))
		return
	}
	if !adminRecordingPermission(manager, app.ID) {
		problem(w, 403, errors.New("recording permission required"))
		return
	}
	cookie, err := r.Cookie(adminSessionCookie)
	if err != nil {
		problem(w, 403, errors.New("admin session required"))
		return
	}
	owner := sha256.Sum256([]byte(cookie.Value))
	switch p.Action {
	case "check":
		if p.Path != "" && !adminRecordingPath(app, p.Path) {
			problem(w, 403, errors.New("recording path not allowed"))
			return
		}
		jsonResponse(w, 200, map[string]any{"allowed": true})
		return
	case "list":
		jsonResponse(w, 200, map[string]any{"devices": adminCaptureDevices()})
		return
	case "save":
		if !adminRecordingPath(app, p.Path) {
			problem(w, 403, errors.New("recording path not allowed"))
			return
		}
		if len(p.Data) > ((maxAdminFileWrite+2)/3)*4 {
			problem(w, 413, errors.New("recording too large"))
			return
		}
		data, err := base64.StdEncoding.Strict().DecodeString(p.Data)
		if err != nil {
			problem(w, 400, errors.New("invalid recording data"))
			return
		}
		a.saveAdminRecording(w, manager, app, p.Path, p.ExpectedRevision, data)
		return
	}
	adminRecordMu.Lock()
	defer adminRecordMu.Unlock()
	if p.Action == "local.start" {
		if adminLocal != nil {
			problem(w, 409, errors.New("another recording is active"))
			return
		}
		if !adminRecordingPath(app, p.Path) || !strings.HasSuffix(strings.ToLower(p.Path), ".ogg") {
			problem(w, 400, errors.New("local recording requires an allowed .ogg path"))
			return
		}
		if p.Device == "" {
			problem(w, 400, errors.New("capture device ID required (deviceId)"))
			return
		}
		alsaDevice, found := resolveAdminCaptureDevice(adminCaptureDevices(), p.Device)
		if !found {
			problem(w, 400, errors.New("capture device unavailable; refresh microphone list and select again"))
			return
		}
		token := randomAdminName()
		if token == "" {
			problem(w, 503, errors.New("recording unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), adminRecordingLimit+8*time.Second)
		rec := &adminLocalRecording{app: app.ID, owner: owner, token: token, path: p.Path, revision: p.ExpectedRevision, lastSeen: time.Now(), cancel: cancel, done: make(chan struct{})}
		cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "alsa", "-i", alsaDevice, "-vn", "-ac", "1", "-ar", "24000", "-c:a", "libopus", "-b:a", "32k", "-t", "120", "-fs", "8388608", "-f", "ogg", "pipe:1")
		cmd.Stdout = &rec.output
		rec.input, err = cmd.StdinPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err != nil {
			cancel()
			problem(w, 503, errors.New("could not open capture device"))
			return
		}
		adminLocal = rec
		go func() { rec.err = cmd.Wait(); close(rec.done) }()
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			defer cancel()
			for range ticker.C {
				adminRecordMu.Lock()
				if adminLocal != rec {
					adminRecordMu.Unlock()
					return
				}
				if time.Since(rec.lastSeen) > 6*time.Second || !a.adminAuthenticated(r) || !a.communityAppsEnabled() || !adminRecordingPermission(manager, rec.app) || ctx.Err() != nil {
					adminLocal = nil
					adminRecordMu.Unlock()
					return
				}
				adminRecordMu.Unlock()
			}
		}()
		jsonResponse(w, 200, map[string]any{"token": token})
		return
	}
	rec := adminLocal
	if rec == nil || rec.owner != owner || rec.app != app.ID || rec.token != p.Token {
		problem(w, 404, errors.New("recording session unavailable"))
		return
	}
	rec.lastSeen = time.Now()
	switch p.Action {
	case "local.status":
		done := false
		select {
		case <-rec.done:
			done = true
		default:
		}
		jsonResponse(w, 200, map[string]any{"done": done})
	case "local.cancel":
		rec.cancel()
		adminLocal = nil
		jsonResponse(w, 200, map[string]any{"cancelled": true})
	case "local.stop":
		_, _ = io.WriteString(rec.input, "q\n")
		select {
		case <-rec.done:
		case <-time.After(4 * time.Second):
			rec.cancel()
			adminLocal = nil
			problem(w, 503, errors.New("recording stop timed out"))
			return
		}
		rec.cancel()
		adminLocal = nil
		if rec.err != nil || rec.output.Len() > maxAdminFileWrite {
			problem(w, 503, errors.New("capture failed"))
			return
		}
		a.saveAdminRecording(w, manager, app, rec.path, rec.revision, rec.output.Bytes())
	default:
		problem(w, 400, errors.New("unsupported recording action"))
	}
}

func (a *API) saveAdminRecording(w http.ResponseWriter, manager *pluginapps.Manager, app pluginapps.App, name, revision string, data []byte) {
	if !adminRecordingPermission(manager, app.ID) {
		problem(w, 403, errors.New("recording permission revoked"))
		return
	}
	current, err := manager.Lookup(app.ID)
	if err != nil || current.Admin == nil || !adminRecordingPath(current, name) {
		problem(w, 403, errors.New("recording destination unavailable"))
		return
	}
	root, err := openPluginSharedRoot(app.ID)
	if err != nil {
		adminBridgeProblem(w, err)
		return
	}
	defer root.Close()
	rev, err := adminFileWrite(root, name, data, revision)
	if err != nil {
		adminBridgeProblem(w, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"path": name, "revision": rev, "size": len(data)})
}
