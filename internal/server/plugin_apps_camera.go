package server

// Camera is a touch-only capability for installed plugins. The HTML app is an
// opaque-origin iframe and cannot enable a camera itself: only the trusted
// parent may send camera.enable, after either a local confirmation or an
// explicit persistent parental approval for this installed app.
// Device contents are not saved by the host and never uploaded to the cloud.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
)

type cameraDeviceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var cameraDeviceID = regexp.MustCompile(`^video(?:0|[1-9][0-9]{0,2})$`)

const cameraInterval = 900 * time.Millisecond
const cameraTimeout = 4500 * time.Millisecond
const cameraImageLimit = 256 << 10

var webcamCaptureGate = make(chan struct{}, 1)
var webcamList = listV4LCameras
var webcamCapture = captureV4LFrame

func listV4LCameras() []cameraDeviceInfo {
	items, err := os.ReadDir("/dev")
	if err != nil {
		return []cameraDeviceInfo{}
	}
	result := make([]cameraDeviceInfo, 0, 3)
	for _, item := range items {
		name := item.Name()
		if !cameraDeviceID.MatchString(name) {
			continue
		}
		stat, err := os.Lstat(filepath.Join("/dev", name))
		if err != nil || stat.Mode()&os.ModeCharDevice == 0 {
			continue
		}
		label, _ := os.ReadFile(filepath.Join("/sys/class/video4linux", name, "name"))
		clean := strings.TrimSpace(string(label))
		if clean == "" {
			clean = "USB/V4L2 Kamera"
		}
		if len(clean) > 100 {
			clean = clean[:100]
		}
		result = append(result, cameraDeviceInfo{ID: name, Name: clean})
		if len(result) >= 8 {
			break
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}
func knownCameraDevice(id string) bool {
	if !cameraDeviceID.MatchString(id) {
		return false
	}
	for _, camera := range webcamList() {
		if camera.ID == id {
			return true
		}
	}
	return false
}

type sizeLimitedWriter struct {
	buf   bytes.Buffer
	limit int
}

func (w *sizeLimitedWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.limit {
		return 0, errors.New("camera frame exceeds size limit")
	}
	return w.buf.Write(p)
}
func captureV4LFrame(ctx context.Context, id string) ([]byte, error) {
	return captureV4LFrameSized(ctx, id, cameraSize{})
}
func captureV4LFrameSized(ctx context.Context, id string, size cameraSize) ([]byte, error) {
	if !knownCameraDevice(id) {
		return nil, errors.New("webcam not attached")
	}
	select {
	case webcamCaptureGate <- struct{}{}:
		defer func() { <-webcamCaptureGate }()
	default:
		return nil, errors.New("camera busy")
	}
	if !pluginCameraReadable(id) {
		return nil, errors.New("camera access denied: check video group for mupibox and /dev/video permissions")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, errors.New("ffmpeg is not installed: camera capture needs ffmpeg")
	}
	ctx, cancel := context.WithTimeout(ctx, cameraTimeout)
	defer cancel()
	// Exec with a static argument vector; id has already been checked against
	// the actual character devices. Never allow plugins to provide paths/args.
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-f", "video4linux2"}
	limit := cameraImageLimit
	if size.Width != 0 {
		args = append(args, "-video_size", size.String())
		limit = int(pluginapps.MaxPhotoBytes)
	}
	args = append(args, "-i", filepath.Join("/dev", id), "-frames:v", "1")
	if size.Width == 0 {
		args = append(args, "-vf", "scale=320:240", "-q:v", "7")
	} else {
		args = append(args, "-q:v", "2")
	}
	args = append(args, "-threads", "1", "-f", "image2pipe", "-c:v", "mjpeg", "pipe:1")
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	out := &sizeLimitedWriter{limit: limit}
	diagnostic := &sizeLimitedWriter{limit: 4 << 10}
	cmd.Stdout = out
	cmd.Stderr = diagnostic
	if err := cmd.Run(); err != nil {
		// ffmpeg may reject a metadata-only /dev/videoN endpoint or a mode
		// unsupported by the UVC device. Keep its bounded diagnostic.
		message := strings.TrimSpace(diagnostic.buf.String())
		if message != "" {
			return nil, fmt.Errorf("camera capture failed: %s: %w", message, err)
		}
		return nil, fmt.Errorf("camera capture failed: %w", err)
	}
	bytes := out.buf.Bytes()
	if len(bytes) < 100 || !bytesHasJPEGFrame(bytes) {
		return nil, errors.New("invalid camera image")
	}
	return bytes, nil
}
func bytesHasJPEGFrame(p []byte) bool {
	return len(p) > 4 && p[0] == 0xff && p[1] == 0xd8 && p[len(p)-2] == 0xff && p[len(p)-1] == 0xd9
}

// Capture sessions remain short-lived even when the parent has approved an
// app. Persistent approval belongs to trusted box settings, not plugin storage.
// Frames from preapproved sessions are rechecked on every request.
type cameraSession struct {
	device      string
	appID       string
	preapproved bool
	lastFrame   time.Time
	lastPreview time.Time
	ctx         context.Context
	cancel      context.CancelFunc
	preview     *cameraPreview
	size        cameraSize
	fps         int
}
type touchCameraConsent struct {
	mu       sync.Mutex
	sessions map[string]cameraSession
}

var touchCameraSessions = touchCameraConsent{sessions: map[string]cameraSession{}}

func (s *touchCameraConsent) allow(token, device, appID string, preapproved bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.allowLocked(token, device, appID, preapproved, cameraSize{}, 0)
}
func (s *touchCameraConsent) allowLocked(token, device, appID string, preapproved bool, size cameraSize, fps int) {
	if old, ok := s.sessions[token]; ok && old.cancel != nil {
		old.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.sessions[token] = cameraSession{device: device, appID: appID, preapproved: preapproved, ctx: ctx, cancel: cancel, size: size, fps: fps}
}
func (s *touchCameraConsent) revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session, ok := s.sessions[token]; ok && session.cancel != nil {
		session.cancel()
	}
	delete(s.sessions, token)
}
func (s *touchCameraConsent) revokeApp(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, session := range s.sessions {
		if session.appID == id {
			if session.cancel != nil {
				session.cancel()
			}
			delete(s.sessions, token)
		}
	}
}
func (s *touchCameraConsent) stillAllowed(token, device string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.sessions[token]
	return ok && current.device == device
}
func (s *touchCameraConsent) nextFrame(token string) (cameraSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[token]
	if !ok {
		return cameraSession{}, errors.New("webcam requires on-screen confirmation")
	}
	if time.Since(session.lastFrame) < cameraInterval {
		return cameraSession{}, errors.New("webcam frame rate limited")
	}
	session.lastFrame = time.Now()
	s.sessions[token] = session
	return session, nil
}

// parentalCameraApproved is a host-side decision only, never an app flag.
func (a *API) parentalCameraApproved(id string) bool {
	settings := a.parentalSettings()
	if !settings.Enabled {
		return false
	}
	for _, approvedID := range settings.CameraApprovedApps {
		if approvedID == id {
			return true
		}
	}
	return false
}

func (a *API) handlePluginCameraBridge(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string, data []byte) {
	app, err := manager.Lookup(id)
	if err != nil {
		problem(w, 404, err)
		return
	}
	approved := false
	effective, grantErr := manager.EffectivePermissions(id)
	if grantErr == nil {
		for _, permission := range effective {
			if permission == "camera" {
				approved = true
			}
		}
	}
	if !approved || !app.Enabled {
		problem(w, 403, errors.New("camera permission not granted"))
		return
	}
	var input struct {
		Method  string          `json:"method"`
		Payload json.RawMessage `json:"payload"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		problem(w, 400, err)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		problem(w, 400, errors.New("invalid camera request"))
		return
	}
	token := r.Header.Get("X-MuPiBox-Touch-Session")
	switch input.Method {
	case "camera.modes":
		var body struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(input.Payload, &body) != nil || !knownCameraDevice(body.ID) {
			problem(w, 400, errors.New("invalid camera ID"))
			return
		}
		modes, err := webcamModes(r.Context(), body.ID)
		if err != nil {
			problem(w, 503, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"modes": modes})
	case "camera.list":
		jsonResponse(w, 200, map[string]any{"devices": webcamList()})
	case "camera.enable":
		var body struct {
			ID               string     `json:"id"`
			ParentalApproved bool       `json:"parental_approved"`
			Preview          cameraSize `json:"preview"`
			FPS              int        `json:"fps"`
		}
		if err := json.Unmarshal(input.Payload, &body); err != nil {
			problem(w, 400, err)
			return
		}
		if !knownCameraDevice(body.ID) {
			problem(w, 404, errors.New("USB webcam not found"))
			return
		}
		if body.ParentalApproved && !a.parentalCameraApproved(id) {
			problem(w, 403, errors.New("parental camera approval was revoked"))
			return
		}
		if !body.Preview.validPreview() || (body.FPS != 0 && (body.FPS < 5 || body.FPS > 15)) {
			problem(w, 400, errors.New("invalid preview size or fps"))
			return
		}
		if body.Preview.Width == 0 {
			body.Preview = cameraSize{640, 480}
		}
		if body.FPS == 0 {
			body.FPS = 15
		}
		touchCameraSessions.mu.Lock()
		touchCameraSessions.allowLocked(token, body.ID, id, body.ParentalApproved, body.Preview, body.FPS)
		touchCameraSessions.mu.Unlock()
		jsonResponse(w, 200, map[string]any{"enabled": true, "device": body.ID})
	case "camera.disable":
		touchCameraSessions.revoke(token)
		jsonResponse(w, 200, map[string]bool{"enabled": false})
	case "camera.preview", "camera.frame":
		var size cameraSize
		if len(input.Payload) > 0 && json.Unmarshal(input.Payload, &size) != nil {
			problem(w, 400, errors.New("invalid capture size"))
			return
		}
		if !size.validCapture() {
			problem(w, 400, errors.New("invalid capture size"))
			return
		}
		var session cameraSession
		var err error
		if input.Method == "camera.preview" {
			session, err = touchCameraSessions.nextPreview(token)
		} else {
			session, err = touchCameraSessions.nextFrame(token)
		}
		if err != nil {
			problem(w, 403, err)
			return
		}
		if session.preapproved && (session.appID != id || !a.parentalCameraApproved(id)) {
			touchCameraSessions.revoke(token)
			problem(w, 403, errors.New("parental camera approval was revoked"))
			return
		}
		if !knownCameraDevice(session.device) {
			touchCameraSessions.revoke(token)
			problem(w, 404, errors.New("webcam disconnected"))
			return
		}
		var jpeg []byte
		if input.Method == "camera.preview" {
			jpeg, err = touchCameraSessions.previewFrame(r.Context(), token, session)
		} else {
			if err = touchCameraSessions.stopPreview(r.Context(), token, session); err == nil {
				captureCtx, cancel := context.WithCancel(r.Context())
				stop := context.AfterFunc(session.ctx, cancel)
				defer func() { stop(); cancel() }()
				if size.Width == 0 {
					jpeg, err = webcamCapture(captureCtx, session.device)
				} else {
					jpeg, err = webcamCaptureSized(captureCtx, session.device, size)
				}
			}
		}
		if err != nil {
			problem(w, 503, err)
			return
		}
		if session.ctx.Err() != nil || !touchCameraSessions.stillAllowed(token, session.device) {
			problem(w, 403, errors.New("camera session was revoked"))
			return
		}
		if session.preapproved && !a.parentalCameraApproved(id) {
			touchCameraSessions.revoke(token)
			problem(w, 403, errors.New("parental camera approval was revoked"))
			return
		}
		limit := cameraImageLimit
		if input.Method == "camera.preview" {
			limit = cameraPreviewLimit
		} else if size.Width != 0 {
			limit = int(pluginapps.MaxPhotoBytes)
		}
		if len(jpeg) > limit || !bytesHasJPEGFrame(jpeg) {
			problem(w, 502, errors.New("invalid or oversized camera frame"))
			return
		}
		// Capture data is in memory only: no recordings, snapshots or stored bytes.
		w.Header().Set("Cache-Control", "no-store")
		width, height := 320, 240
		if input.Method == "camera.preview" || size.Width != 0 {
			config, e := jpegConfig(jpeg)
			if e != nil {
				problem(w, 502, e)
				return
			}
			width, height = config.Width, config.Height
		}
		jsonResponse(w, 200, map[string]any{"image": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpeg), "width": width, "height": height})
	default:
		problem(w, 400, errors.New("unsupported camera method"))
	}
}
