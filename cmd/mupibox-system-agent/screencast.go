package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	screenCastFPS = 15
	// KMS capture on the Pi can need more than two seconds before ffmpeg writes
	// the first MP4 bytes, especially on the first capture after boot.
	screenCastStartupTimeout = 6 * time.Second
)

var screenCastDirectory = "/srv/mupibox/screencast"

type agentScreenCastStatus struct {
	Recording    bool      `json:"recording"`
	StartedAt    time.Time `json:"started_at,omitempty"`
	FileName     string    `json:"file_name,omitempty"`
	Directory    string    `json:"directory"`
	FPS          int       `json:"fps"`
	Error        string    `json:"error,omitempty"`
	FirstFrameAt time.Time `json:"first_frame_at,omitempty"`
}

type screenCastProcess struct {
	session      uint64
	startedAt    time.Time
	firstFrameAt time.Time
	fileName     string
	finalPath    string
	tempPath     string
	command      *exec.Cmd
	done         chan struct{}
	stderr       *bytes.Buffer
	stopping     bool
}

var screenCastRuntime struct {
	sync.Mutex
	session uint64
	active  *screenCastProcess
	last    agentScreenCastStatus
}

var (
	screenCastLookPath = exec.LookPath
	screenCastCommand  = exec.Command
	screenCastCard     = func() (string, error) { return activeDRMCard("/sys/class/drm") }
	// Validation also catches a non-empty but unplayable MP4 (missing moov).
	// ffprobe normally ships together with ffmpeg; older installations fall
	// back to file-size checks when ffprobe is not present.
	screenCastProbe = func(path string) error {
		probe, err := exec.LookPath("ffprobe")
		if err != nil {
			return nil
		}
		out, err := exec.Command(probe, "-v", "error", "-select_streams", "v:0",
			"-show_entries", "stream=codec_type", "-of",
			"default=noprint_wrappers=1:nokey=1", path).Output()
		if err != nil || !strings.Contains(string(out), "video") {
			return errors.New("MP4 is incomplete or unreadable")
		}
		return nil
	}
)

func screenCastStatusLocked() agentScreenCastStatus {
	if screenCastRuntime.active == nil {
		status := screenCastRuntime.last
		status.Recording = false
		status.Directory = screenCastDirectory
		status.FPS = screenCastFPS
		return status
	}
	active := screenCastRuntime.active
	return agentScreenCastStatus{
		Recording:    true,
		StartedAt:    active.startedAt,
		FileName:     active.fileName,
		Directory:    screenCastDirectory,
		FPS:          screenCastFPS,
		FirstFrameAt: active.firstFrameAt,
	}
}

func screenCastStatus() agentScreenCastStatus {
	screenCastRuntime.Lock()
	defer screenCastRuntime.Unlock()
	return screenCastStatusLocked()
}

// The root agent captures video only. The unprivileged backend records the
// exact MuPiBox PipeWire sink; automatic audio probing here was unsafe because
// it could silently return a video-only file (no pactl on stock DietPi).
func screenCastFFmpegArgs(card, output, pixelFormat string) []string {
	return screenCastFFmpegArgsRotated(card, output, pixelFormat, 0)
}

// The capture is the raw KMS plane. Apply the inverse of the trusted Qt
// scene transform before encoding, with fixed filters (no user expressions).
func screenCastFFmpegArgsRotated(card, output, pixelFormat string, rotation int) []string {
	filter := kmsDownloadFilter(pixelFormat)
	switch rotation {
	case 90:
		filter += ",transpose=cclock"
	case 180:
		filter += ",hflip,vflip"
	case 270:
		filter += ",transpose=clock"
	}
	return []string{
		"-y", "-nostdin", "-hide_banner", "-loglevel", "warning",
		"-device", card,
		"-framerate", strconv.Itoa(screenCastFPS),
		"-f", "kmsgrab", "-i", "-",
		"-an",
		"-vf", filter,
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "23",
		"-g", "15",
		"-pix_fmt", "yuv420p",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", output,
	}
}

func nextAgentScreenCastPaths(now time.Time) (fileName, finalPath, tempPath string) {
	base := "MuPiBox-Screencast-" + now.Format("2006-01-02_15-04-05")
	for suffix := 0; ; suffix++ {
		name := base
		if suffix > 0 {
			name += fmt.Sprintf("-%d", suffix+1)
		}
		name += ".mp4"
		final := filepath.Join(screenCastDirectory, name)
		temp := filepath.Join(screenCastDirectory, strings.TrimSuffix(name, ".mp4")+".recording.mp4")
		if _, err := os.Stat(final); errors.Is(err, os.ErrNotExist) {
			if _, err = os.Stat(temp); errors.Is(err, os.ErrNotExist) {
				return name, final, temp
			}
		}
	}
}

func chownScreenCastPath(path string) {
	account, err := user.Lookup("mupibox")
	if err != nil {
		return
	}
	uid, uidErr := strconv.Atoi(account.Uid)
	gid, gidErr := strconv.Atoi(account.Gid)
	if uidErr == nil && gidErr == nil {
		_ = os.Chown(path, uid, gid)
	}
}

func ensureScreenCastDirectory() error {
	if err := os.MkdirAll(screenCastDirectory, 0o775); err != nil {
		return err
	}
	// The restricted root agent intentionally does not have CAP_DAC_OVERRIDE.
	// It runs with group=mupibox, so the recording directory must remain
	// group-writable instead of relying on unrestricted root DAC bypass.
	if err := os.Chmod(screenCastDirectory, 0o775); err != nil {
		return err
	}
	chownScreenCastPath(screenCastDirectory)
	return nil
}

func finalizeAgentScreenCast(process *screenCastProcess, waitErr error) {
	status := agentScreenCastStatus{
		Recording: false,
		StartedAt: process.startedAt,
		FileName:  process.fileName,
		Directory: screenCastDirectory,
		FPS:       screenCastFPS,
	}

	screenCastRuntime.Lock()
	stopping := process.stopping
	screenCastRuntime.Unlock()

	info, statErr := os.Stat(process.tempPath)
	validTemp := statErr == nil && info.Size() > 0
	// ffmpeg deliberately exits with code 255 after SIGINT even though it has
	// written and finalized a perfectly valid MP4. Treat that exit as success
	// only for an explicit Stop request and only when a non-empty file exists.
	expectedInterrupt := stopping && waitErr != nil && validTemp
	if waitErr != nil && !expectedInterrupt {
		detail := strings.TrimSpace(process.stderr.String())
		if detail == "" {
			status.Error = fmt.Sprintf("ffmpeg: %v", waitErr)
		} else {
			status.Error = fmt.Sprintf("ffmpeg: %v: %s", waitErr, detail)
		}
		_ = os.Remove(process.tempPath)
	} else if !validTemp {
		err := statErr
		if err == nil {
			err = errors.New("recording file is empty")
		}
		status.Error = fmt.Sprintf("finalize screencast: %v", err)
		_ = os.Remove(process.tempPath)
	} else if err := screenCastProbe(process.tempPath); err != nil {
		status.Error = fmt.Sprintf("validate screencast: %v", err)
		// Keep the broken fragment for possible offline recovery instead of
		// telling the user it was saved successfully.
		broken := strings.TrimSuffix(process.finalPath, ".mp4") + ".incomplete.mp4"
		if renameErr := os.Rename(process.tempPath, broken); renameErr != nil {
			status.Error += fmt.Sprintf(" (could not retain incomplete file: %v)", renameErr)
		} else {
			status.Error += " (partial data retained at " + broken + ")"
		}
	} else if err := os.Rename(process.tempPath, process.finalPath); err != nil {
		status.Error = fmt.Sprintf("finalize screencast: %v", err)
		_ = os.Remove(process.tempPath)
	} else {
		_ = os.Chmod(process.finalPath, 0o644)
		chownScreenCastPath(process.finalPath)
	}

	screenCastRuntime.Lock()
	if screenCastRuntime.active == process {
		screenCastRuntime.active = nil
		screenCastRuntime.last = status
	}
	screenCastRuntime.Unlock()
	close(process.done)
}

func startScreenCast() (agentScreenCastStatus, error) {
	return startScreenCastRotated(0)
}

func startScreenCastRotated(rotation int) (agentScreenCastStatus, error) {
	switch rotation {
	case 0, 90, 180, 270:
	default:
		return agentScreenCastStatus{}, errors.New("invalid screencast rotation")
	}
	screenCastRuntime.Lock()
	if screenCastRuntime.active != nil {
		status := screenCastStatusLocked()
		screenCastRuntime.Unlock()
		return status, errors.New("screencast recording is already running")
	}
	screenCastRuntime.Unlock()

	if err := ensureScreenCastDirectory(); err != nil {
		return agentScreenCastStatus{}, fmt.Errorf("prepare screencast directory: %w", err)
	}
	ffmpeg, err := screenCastLookPath("ffmpeg")
	if err != nil {
		return agentScreenCastStatus{}, errors.New("ffmpeg is not installed")
	}
	card, err := screenCastCard()
	if err != nil {
		return agentScreenCastStatus{}, err
	}
	pixelFormat, err := detectKMSPixelFormat(context.Background(), ffmpeg, card)
	if err != nil {
		return agentScreenCastStatus{}, err
	}
	now := time.Now()
	fileName, finalPath, tempPath := nextAgentScreenCastPaths(now)
	stderr := &bytes.Buffer{}
	// PipeWire belongs to the unprivileged backend user, not the root agent.
	// The backend starts the first-party audio monitor and merges on Stop.
	command := screenCastCommand(ffmpeg, screenCastFFmpegArgsRotated(card, tempPath, pixelFormat, rotation)...)
	command.Stderr = stderr
	if err = command.Start(); err != nil {
		return agentScreenCastStatus{}, fmt.Errorf("start ffmpeg: %w", err)
	}
	process := &screenCastProcess{
		startedAt: now,
		fileName:  fileName,
		finalPath: finalPath,
		tempPath:  tempPath,
		command:   command,
		done:      make(chan struct{}),
		stderr:    stderr,
	}

	screenCastRuntime.Lock()
	if screenCastRuntime.active != nil {
		screenCastRuntime.Unlock()
		_ = command.Process.Signal(syscall.SIGINT)
		_ = command.Wait()
		_ = os.Remove(tempPath)
		return agentScreenCastStatus{}, errors.New("screencast recording is already running")
	}
	screenCastRuntime.session++
	process.session = screenCastRuntime.session
	screenCastRuntime.active = process
	screenCastRuntime.last = agentScreenCastStatus{}
	status := screenCastStatusLocked()
	screenCastRuntime.Unlock()

	go func() {
		finalizeAgentScreenCast(process, command.Wait())
	}()

	// Return "recording" only after ffmpeg has created a non-empty MP4.
	// This catches bad DRM/card/codec setups immediately instead of showing a
	// running recording that will only fail when Stop is pressed.
	deadline := time.Now().Add(screenCastStartupTimeout)
	for time.Now().Before(deadline) {
		if info, statErr := os.Stat(tempPath); statErr == nil && info.Size() > 0 {
			screenCastRuntime.Lock()
			process.firstFrameAt = time.Now()
			status.FirstFrameAt = process.firstFrameAt
			screenCastRuntime.Unlock()
			return status, nil
		}
		select {
		case <-process.done:
			failed := screenCastStatus()
			if failed.Error == "" {
				failed.Error = "ffmpeg stopped before producing video"
			}
			return failed, errors.New(failed.Error)
		case <-time.After(25 * time.Millisecond):
		}
	}
	stopped := stopScreenCast()
	if stopped.Error == "" {
		stopped.Error = "ffmpeg did not produce a video frame in time"
	}
	return stopped, errors.New(stopped.Error)
}

func stopScreenCast() agentScreenCastStatus {
	screenCastRuntime.Lock()
	process := screenCastRuntime.active
	if process == nil {
		status := screenCastStatusLocked()
		screenCastRuntime.Unlock()
		return status
	}
	process.stopping = true
	screenCastRuntime.Unlock()

	if process.command != nil && process.command.Process != nil {
		_ = process.command.Process.Signal(syscall.SIGINT)
	}
	select {
	case <-process.done:
	case <-time.After(10 * time.Second):
		if process.command != nil && process.command.Process != nil {
			_ = process.command.Process.Kill()
		}
		select {
		case <-process.done:
		case <-time.After(2 * time.Second):
		}
	}
	return screenCastStatus()
}
