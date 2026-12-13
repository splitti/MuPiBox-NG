package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/connectivity"
)

func TestScreenCastAudioOnlyFirstPartySinkNotMicrophone(t *testing.T) {
	args := strings.Join(screenCastAudioArgs("/tmp/record.wav"), " ")
	for _, want := range []string{
		"--target mupibox_audio_bus",
		"--properties { stream.capture.sink=true }",
		"--channels 2", "--rate 48000", "--format s16",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %s", want, args)
		}
	}
	for _, forbidden := range []string{"@DEFAULT_AUDIO_SOURCE@", "-d hw:", "microphone"} {
		if strings.Contains(args, forbidden) {
			t.Fatalf("unexpected source in %s", args)
		}
	}
}
func TestScreenCastAudioDoesNotAllowPathsOutsideRecordingDirectory(t *testing.T) {
	good := connectivity.ScreenCastStatus{Directory: screenCastRecordingDir, FileName: "MuPiBox-Screencast-2026-11-23_12-00-00.mp4"}
	if !validScreenCastFile(good) {
		t.Fatal("rejects safe agent output path")
	}
	for _, bad := range []connectivity.ScreenCastStatus{
		{Directory: "/tmp", FileName: good.FileName},
		{Directory: screenCastRecordingDir, FileName: "../../etc/shadow.mp4"},
		{Directory: screenCastRecordingDir, FileName: "video.mp4"},
		{Directory: screenCastRecordingDir, FileName: "MuPiBox-Screencast-2026-11-23_12-00-00.wav"},
	} {
		if validScreenCastFile(bad) {
			t.Fatalf("unsafe agent path accepted: %+v", bad)
		}
	}
}
func TestScreenCastAudioOffsetNotShiftedEarlierThanFirstVideoPacket(t *testing.T) {
	args := strings.Join(screenCastMuxArgs("video.mp4", "output.wav", "mux.mp4", 175*time.Millisecond), " ")
	for _, want := range []string{
		"-i video.mp4", "-itsoffset 0.175 -i output.wav",
		"-c:v copy", "-c:a aac", "-map 0:v:0", "-map 1:a:0",
		"-shortest", "-movflags +faststart",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q from %s", want, args)
		}
	}
	if strings.Contains(args, "libx264") {
		t.Fatal("mux must not re-encode the video during Stop")
	}
}
func TestScreenCastAudioStatusReflectsCaptureAndFinalMP4(t *testing.T) {
	name := "MuPiBox-Screencast-2026-11-23_12-00-00.mp4"
	screenCastAudioState.Lock()
	previousActive := screenCastAudioState.active
	previousName := screenCastAudioState.lastFile
	previousHas := screenCastAudioState.lastHasAudio
	previousErr := screenCastAudioState.lastError
	screenCastAudioState.active = &screenCastAudioSession{name: name}
	screenCastAudioState.Unlock()
	defer func() {
		screenCastAudioState.Lock()
		screenCastAudioState.active = previousActive
		screenCastAudioState.lastFile = previousName
		screenCastAudioState.lastHasAudio = previousHas
		screenCastAudioState.lastError = previousErr
		screenCastAudioState.Unlock()
	}()
	status := decorateScreenCastAudioStatus(connectivity.ScreenCastStatus{FileName: name, Recording: true})
	if !status.AudioRequested || !status.AudioRecording || status.HasAudio {
		t.Fatalf("invalid active audio status %+v", status)
	}
	screenCastAudioState.Lock()
	screenCastAudioState.active = nil
	screenCastAudioState.lastFile = name
	screenCastAudioState.lastHasAudio = true
	screenCastAudioState.Unlock()
	status = decorateScreenCastAudioStatus(connectivity.ScreenCastStatus{FileName: name})
	if !status.AudioRequested || status.AudioRecording || !status.HasAudio {
		t.Fatalf("invalid saved audio status %+v", status)
	}
}
func TestScreenCastMuxProducesAACMP4PreservingVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}
	folder := t.TempDir()
	video := filepath.Join(folder, "MuPiBox-Screencast-test.mp4")
	wav := filepath.Join(folder, "audio.wav")
	createVideo := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi",
		"-i", "color=c=blue:s=320x240:r=15:d=2", "-c:v", "libx264", "-preset", "ultrafast",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof", video)
	if out, err := createVideo.CombinedOutput(); err != nil {
		t.Fatalf("sample video: %v %s", err, out)
	}
	createWav := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi",
		"-i", "sine=frequency=660:duration=2:sample_rate=48000", "-ar", "48000", "-ac", "2", wav)
	if out, err := createWav.CombinedOutput(); err != nil {
		t.Fatalf("sample sound: %v %s", err, out)
	}
	session := &screenCastAudioSession{path: wav,
		videoFirstFrameAt:  time.Unix(12000000, 0),
		audioFirstSampleAt: time.Unix(12000000, 0).Add(80 * time.Millisecond)}
	status := connectivity.ScreenCastStatus{Directory: folder, FileName: filepath.Base(video)}
	if err := muxScreenCastAudio(context.Background(), status, session); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"v:0", "a:0"} {
		probe := exec.Command(ffprobe, "-v", "error", "-select_streams", kind,
			"-show_entries", "stream=codec_name", "-of", "default=nw=1:nk=1", video)
		out, err := probe.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		codec := strings.TrimSpace(string(out))
		if kind == "v:0" && codec != "h264" {
			t.Fatalf("video changed: %s", codec)
		}
		if kind == "a:0" && codec != "aac" {
			t.Fatalf("audio missing: %s", codec)
		}
	}
	if _, err := os.Stat(wav); err != nil {
		t.Fatal("original audio should stay until successful outer cleanup")
	}
}
func TestScreenCastAudioProbeRequiresRealPipeWireSink(t *testing.T) {
	if os.Getenv("MUPIBOX_LIVE_PIPEWIRE_TEST") != "1" {
		t.Skip("opt-in live first-party output probe")
	}
	if !screenCastOutputSinkExists(context.Background()) {
		t.Fatal("MuPiBox audio bus unavailable or not an Audio/Sink")
	}
}

// Explicit opt-in only: verifies a short real KMS+PipeWire capture on an
// authorized test box. Never emits a preview, sound, user metadata or pixels;
// all temporary recordings are removed after ffprobe confirms both streams.
func TestLiveScreencastPipeWireAudioAndKMS(t *testing.T) {
	if os.Getenv("MUPIBOX_LIVE_CAPTURE_TEST") != "1" {
		t.Skip("requires opt-in physical test box")
	}
	manager := &connectivity.Manager{AgentSocket: "/run/mupibox-system-agent/control.sock"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	old, err := manager.ScreenCastStatus(ctx)
	if err != nil {
		t.Skipf("system agent has no screencast API: %v", err)
	}
	if old.Recording {
		t.Skip("another screen recording is already running")
	}
	api := &API{Connectivity: manager}
	started, err := startScreenCastWithAudio(ctx, api, true)
	if err != nil {
		t.Fatalf("start output-only recording: %v", err)
	}
	defer func() { _ = api.StopScreenCast(context.Background()) }()
	if !started.AudioRecording || !started.AudioRequested {
		t.Fatalf("audio not activated: %+v", started)
	}
	time.Sleep(3 * time.Second)
	stopped := api.StopScreenCast(ctx)
	if stopped.Error != "" || stopped.AudioError != "" || !stopped.HasAudio {
		t.Fatalf("capture failed: %+v", stopped)
	}
	if !validScreenCastFile(stopped) {
		t.Fatalf("untrusted final path %+v", stopped)
	}
	file := filepath.Join(stopped.Directory, stopped.FileName)
	defer os.Remove(file)
	probe := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type", "-of", "default=nw=1:nk=1", file)
	out, err := probe.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "video") || !strings.Contains(string(out), "audio") {
		t.Fatalf("output missing A/V tracks: %v %s", err, out)
	}
	t.Logf("verified temporary output-only KMS+PipeWire capture (video+AAC): %s", filepath.Base(file))
}

// Regression: unlike the display agent, the audio recorder and MP4 muxer
// run in the unprivileged backend. ProtectSystem=strict must not mount their
// *dedicated* output directory read-only (EROFS on os.CreateTemp).
func TestScreenCastAudioBackendSandboxHasNarrowWritePath(t *testing.T) {
	unit, err := os.ReadFile("../../deploy/mupibox-ng.service")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(unit), "\n")
	var writePaths []string
	hardened := false
	for _, line := range lines {
		if strings.TrimSpace(line) == "ProtectSystem=strict" {
			hardened = true
		}
		if strings.HasPrefix(line, "ReadWritePaths=") {
			writePaths = append(writePaths, strings.Fields(strings.TrimPrefix(line, "ReadWritePaths="))...)
		}
	}
	if !hardened {
		t.Fatal("backend must retain ProtectSystem=strict")
	}
	found := false
	for _, path := range writePaths {
		if path == screenCastRecordingDir {
			found = true
		}
		if path == "/srv/mupibox" || path == "-/srv/mupibox" {
			t.Fatal("do not make all MuPiBox storage writable to the backend")
		}
	}
	if !found {
		t.Fatalf("backend cannot create audio WAV or muxed MP4 in %s: ReadWritePaths=%v", screenCastRecordingDir, writePaths)
	}
	syncScript, err := os.ReadFile("../../scripts/sync-runtime-systemd.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(syncScript), "install -d -m 0775 -o mupibox -g mupibox "+screenCastRecordingDir) {
		t.Fatal("updater must create the directory before the sandbox starts")
	}
}
