package server

// The unprivileged MuPiBox backend owns PipeWire capture. The restricted root
// system agent continues to capture only the display. This avoids giving the
// root agent access to the user's private PipeWire socket or microphones.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mupibox/internal/connectivity"
)

const screenCastAudioSink = "mupibox_audio_bus"
const screenCastAudioRuntimeDir = "/run/mupibox-pipewire"
const screenCastRecordingDir = "/srv/mupibox/screencast"

type screenCastAudioSession struct {
	name               string
	path               string
	videoFirstFrameAt  time.Time
	audioFirstSampleAt time.Time
	command            *exec.Cmd
	done               chan struct{}
	waitErr            error
	stderr             *bytes.Buffer
}

var screenCastAudioState struct {
	sync.Mutex
	active       *screenCastAudioSession
	lastFile     string
	lastHasAudio bool
	lastError    string
}

// A test seam; production always targets the first-party virtual output sink.
var screenCastAudioCommand = exec.Command
var screenCastAudioLookPath = exec.LookPath
var screenCastAudioMuxCommand = exec.Command

func screenCastAudioStatusLocked(status connectivity.ScreenCastStatus) connectivity.ScreenCastStatus {
	if screenCastAudioState.active != nil && screenCastAudioState.active.name == status.FileName {
		status.AudioRequested = true
		status.AudioRecording = status.Recording
		// Status does not reap the recorder. Stop owns the final result.
		select {
		case <-screenCastAudioState.active.done:
			status.AudioRecording = false
			status.AudioError = "PipeWire audio recorder stopped before Stop was pressed"
		default:
		}
	} else if screenCastAudioState.lastFile != "" && screenCastAudioState.lastFile == status.FileName {
		status.AudioRequested = true
		status.HasAudio = screenCastAudioState.lastHasAudio
		status.AudioError = screenCastAudioState.lastError
	}
	return status
}

func decorateScreenCastAudioStatus(status connectivity.ScreenCastStatus) connectivity.ScreenCastStatus {
	screenCastAudioState.Lock()
	defer screenCastAudioState.Unlock()
	return screenCastAudioStatusLocked(status)
}

func validScreenCastFile(status connectivity.ScreenCastStatus) bool {
	return filepath.Clean(status.Directory) == screenCastRecordingDir &&
		status.FileName != "" &&
		filepath.Base(status.FileName) == status.FileName &&
		strings.HasPrefix(status.FileName, "MuPiBox-Screencast-") &&
		strings.HasSuffix(status.FileName, ".mp4")
}

func screenCastOutputSinkExists(ctx context.Context) bool {
	path, err := screenCastAudioLookPath("pw-dump")
	if err != nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path)
	cmd.Env = append(os.Environ(),
		"PIPEWIRE_RUNTIME_DIR="+screenCastAudioRuntimeDir,
		"XDG_RUNTIME_DIR="+screenCastAudioRuntimeDir)
	data, err := cmd.Output()
	if err != nil || len(data) > (4<<20) {
		return false
	}
	var nodes []struct {
		Info struct{ Props map[string]any }
	}
	if json.Unmarshal(data, &nodes) != nil {
		return false
	}
	for _, node := range nodes {
		if node.Info.Props["node.name"] == screenCastAudioSink &&
			node.Info.Props["media.class"] == "Audio/Sink" {
			return true
		}
	}
	return false
}

func screenCastAudioArgs(path string) []string {
	return []string{
		"--target", screenCastAudioSink,
		"--properties", "{ stream.capture.sink=true }",
		"--rate", "48000",
		"--channels", "2",
		"--format", "s16",
		path,
	}
}

func startScreenCastWithAudio(ctx context.Context, a *API, recordAudio bool) (connectivity.ScreenCastStatus, error) {
	if !recordAudio {
		return a.StartScreenCast(ctx)
	}
	if a.Connectivity == nil {
		return connectivity.ScreenCastStatus{}, errors.New("system agent unavailable")
	}
	screenCastAudioState.Lock()
	defer screenCastAudioState.Unlock()
	if screenCastAudioState.active != nil {
		return connectivity.ScreenCastStatus{}, errors.New("an audio screencast is already running")
	}
	recorder, err := screenCastAudioLookPath("pw-record")
	if err != nil {
		return connectivity.ScreenCastStatus{}, errors.New("PipeWire recorder is not installed; choose video-only recording")
	}
	if !screenCastOutputSinkExists(ctx) {
		return connectivity.ScreenCastStatus{}, errors.New("MuPiBox PipeWire output bus is not available; choose video-only recording")
	}
	status, err := a.StartScreenCast(ctx)
	if err != nil {
		return status, err
	}
	if !validScreenCastFile(status) {
		_, _ = a.Connectivity.StopScreenCast(context.Background())
		return connectivity.ScreenCastStatus{}, errors.New("unsafe screencast output path")
	}

	// The agent returns only after its first valid video frame. Start audio
	// immediately afterwards, then align the two tracks when Stop is pressed.
	videoFirstFrameAt := status.FirstFrameAt
	if videoFirstFrameAt.IsZero() {
		videoFirstFrameAt = time.Now()
	} // older agent
	audioFile, err := os.CreateTemp(status.Directory, ".mupibox-audio-*-capture.wav")
	if err != nil {
		_, _ = a.Connectivity.StopScreenCast(context.Background())
		return connectivity.ScreenCastStatus{}, fmt.Errorf("create audio recording: %w", err)
	}
	path := audioFile.Name()
	_ = audioFile.Close()
	command := screenCastAudioCommand(recorder, screenCastAudioArgs(path)...)
	command.Env = append(os.Environ(),
		"PIPEWIRE_RUNTIME_DIR="+screenCastAudioRuntimeDir,
		"XDG_RUNTIME_DIR="+screenCastAudioRuntimeDir)
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	stderr := &bytes.Buffer{}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		_ = os.Remove(path)
		_, _ = a.Connectivity.StopScreenCast(context.Background())
		return connectivity.ScreenCastStatus{}, fmt.Errorf("cannot start PipeWire output capture: %w", err)
	}
	session := &screenCastAudioSession{
		name:              status.FileName,
		path:              path,
		command:           command,
		videoFirstFrameAt: videoFirstFrameAt,
		done:              make(chan struct{}),
		stderr:            stderr,
	}
	go func() { session.waitErr = command.Wait(); close(session.done) }()
	deadline := time.Now().Add(1800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if info, statErr := os.Stat(path); statErr == nil && info.Size() > 44 {
			session.audioFirstSampleAt = time.Now()
			_ = os.Chmod(path, 0600)
			screenCastAudioState.active = session
			screenCastAudioState.lastFile = ""
			status.AudioRequested = true
			status.AudioRecording = true
			return status, nil
		}
		select {
		case waitErr := <-session.done:
			_, _ = a.Connectivity.StopScreenCast(context.Background())
			_ = os.Remove(path)
			return connectivity.ScreenCastStatus{}, fmt.Errorf("PipeWire output recording failed: %v: %s", waitErr, strings.TrimSpace(stderr.String()))
		case <-time.After(35 * time.Millisecond):
		}
	}
	_ = command.Process.Signal(syscall.SIGINT)
	select {
	case <-session.done:
	case <-time.After(2 * time.Second):
		_ = command.Process.Kill()
		<-session.done
	}
	_ = os.Remove(path)
	_, _ = a.Connectivity.StopScreenCast(context.Background())
	return connectivity.ScreenCastStatus{}, errors.New("no sound samples from MuPiBox PipeWire output bus; choose video-only recording")
}

func stopAudioProcess(session *screenCastAudioSession) error {
	if session == nil {
		return nil
	}
	// A recorder that died during gameplay must never be advertised as a
	// complete recording merely because it left a short nonempty WAV.
	select {
	case <-session.done:
		return fmt.Errorf("PipeWire audio recorder stopped unexpectedly: %v", session.waitErr)
	default:
	}
	_ = session.command.Process.Signal(syscall.SIGINT)
	select {
	case <-session.done:
		if session.waitErr == nil {
			return nil
		}
		// SIGINT can return 130 despite writing a valid WAV header and frames.
		var exit *exec.ExitError
		if errors.As(session.waitErr, &exit) && exit.ExitCode() == 130 {
			return nil
		}
		if info, err := os.Stat(session.path); err == nil && info.Size() > 44 {
			return nil
		}
		return fmt.Errorf("PipeWire audio capture did not finalize: %w", session.waitErr)
	case <-time.After(3 * time.Second):
		_ = session.command.Process.Kill()
		<-session.done
		return errors.New("PipeWire audio recorder did not stop cleanly")
	}
}

func screenCastMuxArgs(video, audio, output string, offset time.Duration) []string {
	if offset < 0 {
		offset = 0
	}
	return []string{
		"-y", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", video,
		"-itsoffset", strconv.FormatFloat(offset.Seconds(), 'f', 3, 64),
		"-i", audio,
		"-map", "0:v:0", "-map", "1:a:0",
		"-c:v", "copy", "-c:a", "aac", "-b:a", "128k",
		"-af", "aresample=async=1:first_pts=0",
		"-shortest", "-movflags", "+faststart",
		"-metadata:s:a:0", "title=MuPiBox Spielton",
		output,
	}
}

func muxScreenCastAudio(ctx context.Context, status connectivity.ScreenCastStatus, session *screenCastAudioSession) error {
	video := filepath.Join(status.Directory, status.FileName)
	muxed := strings.TrimSuffix(video, ".mp4") + ".muxing.mp4"
	defer os.Remove(muxed)
	if info, err := os.Stat(session.path); err != nil || info.Size() <= 44 {
		return errors.New("audio capture is empty")
	}
	ffmpeg, err := screenCastAudioLookPath("ffmpeg")
	if err != nil {
		return errors.New("ffmpeg is missing; video has been preserved")
	}
	// Positive sample-to-first-video offset. No post-hoc invented sounds.
	offset := session.audioFirstSampleAt.Sub(session.videoFirstFrameAt)
	if offset < 0 {
		offset = 0
	}
	if offset > 4*time.Second {
		return errors.New("audio/video sync offset is implausible")
	}
	cmd := screenCastAudioMuxCommand(ffmpeg, screenCastMuxArgs(video, session.path, muxed, offset)...)
	cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start audio mux: %w", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		if err != nil {
			return fmt.Errorf("combine screencast audio: %w", err)
		}
	case <-cmdCtx.Done():
		_ = cmd.Process.Kill()
		<-waited
		return fmt.Errorf("audio encoding timed out: %w", cmdCtx.Err())
	}
	if info, err := os.Stat(muxed); err != nil || info.Size() == 0 {
		return errors.New("combined MP4 is empty")
	}
	if err := os.Chmod(muxed, 0644); err != nil {
		return err
	}
	// Rename only after successful complete encoding: preserve video if any
	// write, codec or storage error occurs.
	return os.Rename(muxed, video)
}

func stopScreenCastWithAudio(ctx context.Context, manager *connectivity.Manager) connectivity.ScreenCastStatus {
	screenCastAudioState.Lock()
	defer screenCastAudioState.Unlock()
	session := screenCastAudioState.active
	screenCastAudioState.active = nil
	status, err := manager.StopScreenCast(ctx)
	if err != nil {
		status.Error = err.Error()
	}
	if session == nil {
		return status
	}
	status.AudioRequested = true
	screenCastAudioState.lastFile = session.name
	screenCastAudioState.lastHasAudio = false
	screenCastAudioState.lastError = ""
	stopErr := stopAudioProcess(session)
	if stopErr != nil {
		status.AudioError = stopErr.Error()
	}
	if status.Error != "" || status.FileName != session.name || !validScreenCastFile(status) {
		if status.AudioError == "" {
			status.AudioError = "video recording did not finish; audio WAV retained for recovery"
		}
	} else if stopErr == nil {
		if muxErr := muxScreenCastAudio(ctx, status, session); muxErr != nil {
			status.AudioError = muxErr.Error() + "; video and separate WAV retained"
		} else {
			status.HasAudio = true
			_ = os.Remove(session.path)
		}
	}
	screenCastAudioState.lastHasAudio = status.HasAudio
	screenCastAudioState.lastError = status.AudioError
	return status
}
