package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	remoteDisplayWidth  = 800
	remoteDisplayHeight = 480
	remoteDisplayFPS    = 15
	// A cold kmsgrab start can take around 2-3 seconds on the target Pi. Keep
	// enough margin so the first Remote Display request does not fail spuriously.
	remoteDisplayFirstFrameTimeout = 6 * time.Second

	evSyn       = 0x00
	evKey       = 0x01
	evAbs       = 0x03
	synReport   = 0x00
	btnTouch    = 0x14a
	absX        = 0x00
	absY        = 0x01
	inputDirect = 0x01
)

type uinputID struct {
	BusType uint16
	Vendor  uint16
	Product uint16
	Version uint16
}

type uinputUserDev struct {
	Name         [80]byte
	ID           uinputID
	FFEffectsMax uint32
	AbsMax       [64]int32
	AbsMin       [64]int32
	AbsFuzz      [64]int32
	AbsFlat      [64]int32
}

type inputEvent struct {
	Sec   int64
	Usec  int64
	Type  uint16
	Code  uint16
	Value int32
}

type virtualTouch struct {
	mu       sync.Mutex
	file     *os.File
	down     bool
	lastX    int
	lastY    int
	watchdog *time.Timer
}

func ioctlRaw(fd int, request, arg uintptr) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), request, arg)
	if errno != 0 {
		return errno
	}
	return nil
}

func uinputSetBit(fd int, nr uintptr, value int) error {
	request := uintptr(1<<30) | uintptr(4<<16) | uintptr('U')<<8 | nr
	return ioctlRaw(fd, request, uintptr(value))
}

// createUinputTouch creates a single-touch absolute touchscreen through
// uinput. Qt/libinput hot-plugs it like a kernel touchscreen.
func createUinputTouch(name string, width, height int) (*os.File, error) {
	file, err := os.OpenFile("/dev/uinput", os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/uinput: %w", err)
	}
	fail := func(err error) (*os.File, error) {
		_ = file.Close()
		return nil, err
	}
	for _, setting := range []struct {
		nr    uintptr
		value int
	}{
		{100, evKey}, {101, btnTouch}, {100, evAbs},
		{103, absX}, {103, absY}, {110, inputDirect},
	} {
		if err = uinputSetBit(int(file.Fd()), setting.nr, setting.value); err != nil {
			return fail(fmt.Errorf("configure uinput: %w", err))
		}
	}
	var dev uinputUserDev
	copy(dev.Name[:], name)
	dev.ID = uinputID{BusType: 0x03, Vendor: 0x4d50, Product: 0x424f, Version: 1}
	dev.AbsMin[absX], dev.AbsMin[absY] = 0, 0
	dev.AbsMax[absX], dev.AbsMax[absY] = int32(width-1), int32(height-1)
	if err = binary.Write(file, binary.LittleEndian, &dev); err != nil {
		return fail(fmt.Errorf("write uinput device: %w", err))
	}
	const uiDevCreate = uintptr(0x5501)
	if err = ioctlRaw(int(file.Fd()), uiDevCreate, 0); err != nil {
		return fail(fmt.Errorf("create uinput device: %w", err))
	}
	// Give udev/libinput a moment to expose the hot-plugged touchscreen to Qt.
	time.Sleep(150 * time.Millisecond)
	return file, nil
}

func newVirtualTouch(width, height int) (*virtualTouch, error) {
	file, err := createUinputTouch("MuPiBox Remote Touch", width, height)
	if err != nil {
		return nil, err
	}
	return &virtualTouch{file: file}, nil
}

func (t *virtualTouch) writeEvent(eventType, code uint16, value int32) error {
	now := time.Now()
	event := inputEvent{
		Sec: now.Unix(), Usec: int64(now.Nanosecond() / 1000),
		Type: eventType, Code: code, Value: value,
	}
	return binary.Write(t.file, binary.LittleEndian, &event)
}
func (t *virtualTouch) sync() error {
	return t.writeEvent(evSyn, synReport, 0)
}

func (t *virtualTouch) releaseLocked() error {
	if !t.down || t.file == nil {
		return nil
	}
	if err := t.writeEvent(evAbs, absX, int32(t.lastX)); err != nil {
		return err
	}
	if err := t.writeEvent(evAbs, absY, int32(t.lastY)); err != nil {
		return err
	}
	if err := t.writeEvent(evKey, btnTouch, 0); err != nil {
		return err
	}
	t.down = false
	return t.sync()
}

func (t *virtualTouch) resetWatchdogLocked() {
	if t.watchdog != nil {
		t.watchdog.Stop()
	}
	t.watchdog = time.AfterFunc(2500*time.Millisecond, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		_ = t.releaseLocked()
	})
}
func (t *virtualTouch) Event(phase string, x, y int) error {
	if x < 0 || x >= remoteDisplayWidth || y < 0 || y >= remoteDisplayHeight {
		return errors.New("remote touch coordinates out of range")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.file == nil {
		return errors.New("remote touch device is closed")
	}
	t.lastX, t.lastY = x, y
	switch phase {
	case "down":
		if err := t.writeEvent(evAbs, absX, int32(x)); err != nil {
			return err
		}
		if err := t.writeEvent(evAbs, absY, int32(y)); err != nil {
			return err
		}
		if !t.down {
			if err := t.writeEvent(evKey, btnTouch, 1); err != nil {
				return err
			}
			t.down = true
		}
		t.resetWatchdogLocked()
		return t.sync()
	case "move":
		if !t.down {
			return errors.New("remote touch is not pressed")
		}
		if err := t.writeEvent(evAbs, absX, int32(x)); err != nil {
			return err
		}
		if err := t.writeEvent(evAbs, absY, int32(y)); err != nil {
			return err
		}
		t.resetWatchdogLocked()
		return t.sync()
	case "up", "cancel":
		if t.watchdog != nil {
			t.watchdog.Stop()
			t.watchdog = nil
		}
		return t.releaseLocked()
	default:
		return errors.New("invalid remote touch phase")
	}
}
func (t *virtualTouch) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.watchdog != nil {
		t.watchdog.Stop()
		t.watchdog = nil
	}
	_ = t.releaseLocked()
	if t.file == nil {
		return
	}
	const uiDevDestroy = uintptr(0x5502)
	_ = ioctlRaw(int(t.file.Fd()), uiDevDestroy, 0)
	_ = t.file.Close()
	t.file = nil
}

type agentRemoteDisplayStatus struct {
	Enabled        bool      `json:"enabled"`
	FrameReady     bool      `json:"frame_ready"`
	TouchAvailable bool      `json:"touch_available"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	FPS            int       `json:"fps"`
	ExpiresAt      time.Time `json:"expires_at,omitempty"`
	Error          string    `json:"error,omitempty"`
}

var remoteDisplayRuntime struct {
	sync.Mutex
	session      uint64
	enabled      bool
	expiresAt    time.Time
	frameReady   bool
	captureError string
	card         string
	frame        []byte
	captureCmd   *exec.Cmd
	captureDone  chan struct{}
	timer        *time.Timer
	touch        *virtualTouch
}

func remoteDisplayStatusLocked() agentRemoteDisplayStatus {
	return agentRemoteDisplayStatus{
		Enabled:        remoteDisplayRuntime.enabled,
		FrameReady:     remoteDisplayRuntime.frameReady,
		TouchAvailable: remoteDisplayRuntime.touch != nil,
		Width:          remoteDisplayWidth,
		Height:         remoteDisplayHeight,
		FPS:            remoteDisplayFPS,
		ExpiresAt:      remoteDisplayRuntime.expiresAt,
		Error:          remoteDisplayRuntime.captureError,
	}
}

func remoteDisplayStatus() agentRemoteDisplayStatus {
	remoteDisplayRuntime.Lock()
	defer remoteDisplayRuntime.Unlock()
	return remoteDisplayStatusLocked()
}

func stopRemoteDisplaySession(session uint64, clearError bool) agentRemoteDisplayStatus {
	remoteDisplayRuntime.Lock()
	if session != 0 && session != remoteDisplayRuntime.session {
		status := remoteDisplayStatusLocked()
		remoteDisplayRuntime.Unlock()
		return status
	}
	remoteDisplayRuntime.session++
	remoteDisplayRuntime.enabled = false
	remoteDisplayRuntime.expiresAt = time.Time{}
	remoteDisplayRuntime.frameReady = false
	remoteDisplayRuntime.frame = nil
	remoteDisplayRuntime.card = ""
	if clearError {
		remoteDisplayRuntime.captureError = ""
	}
	timer := remoteDisplayRuntime.timer
	touch := remoteDisplayRuntime.touch
	captureCmd := remoteDisplayRuntime.captureCmd
	captureDone := remoteDisplayRuntime.captureDone
	remoteDisplayRuntime.timer = nil
	remoteDisplayRuntime.touch = nil
	remoteDisplayRuntime.captureCmd = nil
	remoteDisplayRuntime.captureDone = nil
	status := remoteDisplayStatusLocked()
	remoteDisplayRuntime.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if captureCmd != nil && captureCmd.Process != nil {
		_ = captureCmd.Process.Signal(syscall.SIGTERM)
		if captureDone != nil {
			select {
			case <-captureDone:
			case <-time.After(1500 * time.Millisecond):
				_ = captureCmd.Process.Kill()
				select {
				case <-captureDone:
				case <-time.After(500 * time.Millisecond):
				}
			}
		}
	}
	if touch != nil {
		touch.Close()
	}
	return status
}

func stopRemoteDisplay() agentRemoteDisplayStatus {
	return stopRemoteDisplaySession(0, true)
}

func remoteDisplayCaptureArgs(card, pixelFormat string) []string {
	return []string{
		"-nostdin",
		"-hide_banner", "-loglevel", "warning",
		"-device", card,
		"-framerate", fmt.Sprint(remoteDisplayFPS),
		"-f", "kmsgrab",
		"-i", "-",
		"-vf", kmsDownloadFilter(pixelFormat),
		"-an",
		"-c:v", "mjpeg",
		"-q:v", "7",
		"-f", "image2pipe",
		"-",
	}
}

func consumeRemoteDisplayMJPEG(reader io.Reader, onFrame func([]byte)) error {
	const maxPending = 4 << 20
	startMarker := []byte{0xff, 0xd8}
	endMarker := []byte{0xff, 0xd9}
	pending := make([]byte, 0, 256*1024)
	chunk := make([]byte, 64*1024)
	for {
		n, err := reader.Read(chunk)
		if n > 0 {
			pending = append(pending, chunk[:n]...)
			for {
				start := bytes.Index(pending, startMarker)
				if start < 0 {
					if len(pending) > 1 {
						pending = append(pending[:0], pending[len(pending)-1])
					}
					break
				}
				if start > 0 {
					pending = pending[start:]
				}
				end := bytes.Index(pending[2:], endMarker)
				if end < 0 {
					if len(pending) > maxPending {
						return errors.New("remote display MJPEG frame exceeds safety limit")
					}
					break
				}
				end += 4
				frame := append([]byte(nil), pending[:end]...)
				onFrame(frame)
				pending = pending[end:]
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func startRemoteDisplay(duration time.Duration) (agentRemoteDisplayStatus, error) {
	if duration < time.Minute || duration > time.Hour {
		return agentRemoteDisplayStatus{}, errors.New("remote display duration must be between 1 and 60 minutes")
	}
	stopRemoteDisplay()

	touch, err := newVirtualTouch(remoteDisplayWidth, remoteDisplayHeight)
	if err != nil {
		return agentRemoteDisplayStatus{}, err
	}
	card, err := activeDRMCard("/sys/class/drm")
	if err != nil {
		touch.Close()
		return agentRemoteDisplayStatus{}, err
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		touch.Close()
		return agentRemoteDisplayStatus{}, errors.New("ffmpeg is not installed")
	}
	pixelFormat, err := detectKMSPixelFormat(context.Background(), ffmpeg, card)
	if err != nil {
		touch.Close()
		return agentRemoteDisplayStatus{}, err
	}
	command := exec.Command(ffmpeg, remoteDisplayCaptureArgs(card, pixelFormat)...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		touch.Close()
		return agentRemoteDisplayStatus{}, fmt.Errorf("remote display capture stdout: %w", err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err = command.Start(); err != nil {
		touch.Close()
		return agentRemoteDisplayStatus{}, fmt.Errorf("start remote display capture: %w", err)
	}

	done := make(chan struct{})
	firstFrame := make(chan struct{})
	var firstFrameOnce sync.Once

	remoteDisplayRuntime.Lock()
	remoteDisplayRuntime.session++
	session := remoteDisplayRuntime.session
	remoteDisplayRuntime.enabled = true
	remoteDisplayRuntime.expiresAt = time.Now().Add(duration)
	remoteDisplayRuntime.frameReady = false
	remoteDisplayRuntime.captureError = ""
	remoteDisplayRuntime.card = card
	remoteDisplayRuntime.frame = nil
	remoteDisplayRuntime.captureCmd = command
	remoteDisplayRuntime.captureDone = done
	remoteDisplayRuntime.touch = touch
	remoteDisplayRuntime.timer = time.AfterFunc(duration, func() {
		stopRemoteDisplaySession(session, true)
	})
	remoteDisplayRuntime.Unlock()

	go func() {
		readErr := consumeRemoteDisplayMJPEG(stdout, func(frame []byte) {
			remoteDisplayRuntime.Lock()
			if remoteDisplayRuntime.enabled && remoteDisplayRuntime.session == session {
				remoteDisplayRuntime.frame = frame
				remoteDisplayRuntime.frameReady = true
				remoteDisplayRuntime.captureError = ""
				firstFrameOnce.Do(func() { close(firstFrame) })
			}
			remoteDisplayRuntime.Unlock()
		})
		waitErr := command.Wait()
		if readErr == nil {
			readErr = waitErr
		}
		remoteDisplayRuntime.Lock()
		if remoteDisplayRuntime.enabled && remoteDisplayRuntime.session == session {
			if readErr == nil {
				readErr = errors.New("remote display capture stopped unexpectedly")
			}
			detail := stderr.String()
			if detail != "" {
				remoteDisplayRuntime.captureError = fmt.Sprintf("%v: %s", readErr, detail)
			} else {
				remoteDisplayRuntime.captureError = readErr.Error()
			}
			remoteDisplayRuntime.frameReady = false
		}
		remoteDisplayRuntime.Unlock()
		close(done)
	}()

	select {
	case <-firstFrame:
		return remoteDisplayStatus(), nil
	case <-done:
		status := stopRemoteDisplaySession(session, false)
		if status.Error == "" {
			status.Error = "remote display capture stopped before the first frame"
		}
		return status, errors.New(status.Error)
	case <-time.After(remoteDisplayFirstFrameTimeout):
		remoteDisplayRuntime.Lock()
		if remoteDisplayRuntime.enabled && remoteDisplayRuntime.session == session {
			remoteDisplayRuntime.captureError = "remote display capture timed out before the first frame"
		}
		remoteDisplayRuntime.Unlock()
		status := stopRemoteDisplaySession(session, false)
		return status, errors.New(status.Error)
	}
}

func remoteDisplayFrame(_ context.Context) ([]byte, error) {
	remoteDisplayRuntime.Lock()
	defer remoteDisplayRuntime.Unlock()
	if !remoteDisplayRuntime.enabled {
		return nil, errors.New("remote display is disabled")
	}
	if !remoteDisplayRuntime.frameReady || len(remoteDisplayRuntime.frame) == 0 {
		if remoteDisplayRuntime.captureError != "" {
			return nil, errors.New(remoteDisplayRuntime.captureError)
		}
		return nil, errors.New("remote display frame is not ready")
	}
	return append([]byte(nil), remoteDisplayRuntime.frame...), nil
}

func remoteDisplayTouch(phase string, x, y int) error {
	remoteDisplayRuntime.Lock()
	if !remoteDisplayRuntime.enabled {
		remoteDisplayRuntime.Unlock()
		return errors.New("remote display is disabled")
	}
	touch := remoteDisplayRuntime.touch
	remoteDisplayRuntime.Unlock()
	if touch == nil {
		return errors.New("remote touch is unavailable")
	}
	return touch.Event(phase, x, y)
}
