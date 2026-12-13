package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const cameraPreviewLimit = 512 << 10
const cameraPreviewIdle = 2 * time.Second

type cameraSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (s cameraSize) String() string { return fmt.Sprintf("%dx%d", s.Width, s.Height) }
func (s cameraSize) validCapture() bool {
	return s == (cameraSize{}) || (s.Width >= 160 && s.Width <= 3840 && s.Height >= 120 && s.Height <= 2160)
}
func (s cameraSize) validPreview() bool {
	return s == (cameraSize{}) || (s.Width >= 160 && s.Width <= 640 && s.Height >= 120 && s.Height <= 480)
}
func jpegConfig(raw []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(raw)) }

var webcamCaptureSized = captureV4LFrameSized
var webcamModes = listCameraModes
var cameraModePattern = regexp.MustCompile(`Size: Discrete ([0-9]{1,4})x([0-9]{1,4})`)

func listCameraModes(ctx context.Context, id string) ([]cameraSize, error) {
	if !knownCameraDevice(id) || !pluginCameraReadable(id) {
		return nil, errors.New("camera unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "v4l2-ctl", "-d", filepath.Join("/dev", id), "--list-formats-ext")
	out := &sizeLimitedWriter{limit: 128 << 10}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("camera modes unavailable: %w", err)
	}
	return parseCameraModes(out.buf.String()), nil
}
func parseCameraModes(data string) []cameraSize {
	modes := []cameraSize{}
	seen := map[cameraSize]bool{}
	for _, m := range cameraModePattern.FindAllStringSubmatch(data, -1) {
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		s := cameraSize{w, h}
		if s.validCapture() && !seen[s] {
			seen[s] = true
			modes = append(modes, s)
		}
		if len(modes) >= 64 {
			break
		}
	}
	return modes
}

// One bounded worker for a camera session. Only the newest frame is retained.
// A client that stops polling cannot keep the camera open indefinitely.
type cameraPreview struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	ready   chan struct{}
	mu      sync.Mutex
	latest  []byte
	err     error
	lastUse time.Time
}

var webcamPreviewRun = runCameraPreview

func newCameraPreview(parent context.Context, device string, size cameraSize, fps int) *cameraPreview {
	ctx, cancel := context.WithCancel(parent)
	p := &cameraPreview{ctx: ctx, cancel: cancel, done: make(chan struct{}), ready: make(chan struct{}), lastUse: time.Now()}
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-p.done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.mu.Lock()
				idle := time.Since(p.lastUse) > cameraPreviewIdle
				p.mu.Unlock()
				if idle {
					cancel()
					return
				}
			}
		}
	}()
	go func() {
		defer close(p.done)
		defer cancel()
		err := webcamPreviewRun(ctx, device, size, fps, func(raw []byte) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.latest == nil {
				close(p.ready)
			}
			p.latest = raw
		})
		p.mu.Lock()
		p.err = err
		p.mu.Unlock()
	}()
	return p
}
func (p *cameraPreview) frame(ctx context.Context) ([]byte, error) {
	p.mu.Lock()
	p.lastUse = time.Now()
	p.mu.Unlock()
	timeout := time.NewTimer(2500 * time.Millisecond)
	defer timeout.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, errors.New("preview stopped")
	case <-timeout.C:
		return nil, errors.New("preview not ready")
	case <-p.ready:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil || p.latest == nil {
		return nil, errors.New("preview stopped")
	}
	return p.latest, nil
}
func (s *touchCameraConsent) nextPreview(token string) (cameraSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[token]
	if !ok || session.ctx == nil || session.ctx.Err() != nil {
		return cameraSession{}, errors.New("webcam requires on-screen confirmation")
	}
	fps := session.fps
	if fps == 0 {
		fps = 15
	}
	if time.Since(session.lastPreview) < time.Second/time.Duration(fps) {
		return cameraSession{}, errors.New("webcam preview rate limited")
	}
	session.lastPreview = time.Now()
	s.sessions[token] = session
	return session, nil
}
func (s *touchCameraConsent) previewFrame(ctx context.Context, token string, session cameraSession) ([]byte, error) {
	s.mu.Lock()
	current, ok := s.sessions[token]
	if !ok || current.ctx != session.ctx || session.ctx.Err() != nil {
		s.mu.Unlock()
		return nil, errors.New("camera session revoked")
	}
	p := current.preview
	if p != nil && p.ctx.Err() != nil {
		select {
		case <-p.done:
			p = nil
		default:
			s.mu.Unlock()
			return nil, errors.New("camera restarting")
		}
	}
	if p == nil {
		size := current.size
		if size.Width == 0 {
			size = cameraSize{640, 480}
		}
		fps := current.fps
		if fps == 0 {
			fps = 15
		}
		p = newCameraPreview(current.ctx, current.device, size, fps)
		current.preview = p
		s.sessions[token] = current
	}
	s.mu.Unlock()
	return p.frame(ctx)
}
func (s *touchCameraConsent) stopPreview(ctx context.Context, token string, session cameraSession) error {
	s.mu.Lock()
	current, ok := s.sessions[token]
	if !ok || current.ctx != session.ctx {
		s.mu.Unlock()
		return errors.New("camera session revoked")
	}
	p := current.preview
	if p != nil {
		p.cancel()
	}
	s.mu.Unlock()
	if p != nil {
		select {
		case <-p.done:
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
			return errors.New("preview still stopping")
		}
	}
	return nil
}
func runCameraPreview(ctx context.Context, id string, size cameraSize, fps int, deliver func([]byte)) error {
	if !knownCameraDevice(id) || !pluginCameraReadable(id) {
		return errors.New("camera unavailable")
	}
	select {
	case webcamCaptureGate <- struct{}{}:
		defer func() { <-webcamCaptureGate }()
	default:
		return errors.New("camera busy")
	}
	// Static arguments only. Request a native capture mode; never upscale.
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-f", "video4linux2", "-video_size", size.String(), "-framerate", strconv.Itoa(fps), "-i", filepath.Join("/dev", id), "-an", "-threads", "1", "-q:v", "7", "-f", "image2pipe", "-c:v", "mjpeg", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	reader := bufio.NewReaderSize(stdout, 32<<10)
	for {
		raw, err := readCameraJPEG(reader)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		deliver(raw)
	}
}
func readCameraJPEG(r *bufio.Reader) ([]byte, error) {
	// FFmpeg emits re-encoded JPEGs without arbitrary source metadata.
	prev := byte(0)
	for scanned := 0; scanned < cameraPreviewLimit; scanned++ {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if prev == 0xff && b == 0xd8 {
			raw := make([]byte, 2, 32<<10)
			raw[0], raw[1] = 0xff, 0xd8
			prev = b
			for len(raw) < cameraPreviewLimit {
				b, err = r.ReadByte()
				if err != nil {
					return nil, err
				}
				raw = append(raw, b)
				if prev == 0xff && b == 0xd9 {
					return raw, nil
				}
				prev = b
			}
			return nil, errors.New("preview frame too large")
		}
		prev = b
	}
	return nil, io.ErrUnexpectedEOF
}
