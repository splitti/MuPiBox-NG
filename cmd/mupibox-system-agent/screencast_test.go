package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func resetAgentScreenCastForTest(t *testing.T) {
	t.Helper()
	_ = stopScreenCast()
	screenCastRuntime.Lock()
	screenCastRuntime.session = 0
	screenCastRuntime.active = nil
	screenCastRuntime.last = agentScreenCastStatus{}
	screenCastRuntime.Unlock()
}

func TestScreenCastFFmpegArgsUseDirectKMSAt15FPS(t *testing.T) {
	args := strings.Join(screenCastFFmpegArgs("/dev/dri/card1", "/tmp/out.mp4", "rgb565le"), " ")
	for _, want := range []string{
		"-device /dev/dri/card1",
		"-framerate 15",
		"-f kmsgrab",
		"-vf hwdownload,format=rgb565le",
		"-c:v libx264",
		"-preset ultrafast",
		"-g 15",
		"-movflags +frag_keyframe+empty_moov+default_base_moof",
		"-pix_fmt yuv420p",
		"/tmp/out.mp4",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("args %q missing %q", args, want)
		}
	}
}

func TestScreenCastSystemAgentNeverCapturesUserAudio(t *testing.T) {
	args := strings.Join(screenCastFFmpegArgs("/dev/dri/card1", "/tmp/out.mp4", "bgr0"), " ")
	if !strings.Contains(args, " -an ") || strings.Contains(args, " -f pulse ") ||
		strings.Contains(args, " -i alsa") {
		t.Fatalf("the restricted root agent must capture only video: %s", args)
	}
}

func TestAgentScreenCastStartsAndFinalizesOnStop(t *testing.T) {
	resetAgentScreenCastForTest(t)
	oldDir, oldLook, oldCommand, oldCard, oldProbe := screenCastDirectory, screenCastLookPath, screenCastCommand, screenCastCard, screenCastProbe
	screenCastDirectory = t.TempDir()
	screenCastLookPath = func(string) (string, error) { return "/fake/ffmpeg", nil }
	screenCastCard = func() (string, error) { return "/dev/dri/card7", nil }
	oldDetect := detectKMSPixelFormat
	detectKMSPixelFormat = func(context.Context, string, string) (string, error) { return "rgb565le", nil }
	t.Cleanup(func() { detectKMSPixelFormat = oldDetect })
	screenCastProbe = func(string) error { return nil } // mock ffmpeg writes sample bytes only
	var capturedArgs []string
	screenCastCommand = func(_ string, args ...string) *exec.Cmd {
		capturedArgs = append([]string(nil), args...)
		output := args[len(args)-1]
		return exec.Command("sh", "-c", `trap 'printf video >> "$1"; exit 0' INT TERM; printf head > "$1"; while :; do :; done`, "sh", output)
	}
	t.Cleanup(func() {
		_ = stopScreenCast()
		screenCastDirectory, screenCastLookPath, screenCastCommand, screenCastCard, screenCastProbe = oldDir, oldLook, oldCommand, oldCard, oldProbe
		resetAgentScreenCastForTest(t)
	})

	started, err := startScreenCast()
	if err != nil {
		t.Fatal(err)
	}
	if !started.Recording || started.FPS != 15 {
		t.Fatalf("unexpected start status %#v", started)
	}
	if !strings.Contains(strings.Join(capturedArgs, " "), "-framerate 15") {
		t.Fatalf("unexpected ffmpeg args: %v", capturedArgs)
	}

	stopped := stopScreenCast()
	if stopped.Recording || stopped.Error != "" {
		t.Fatalf("unexpected stop status %#v", stopped)
	}
	if stopped.FileName == "" || stopped.Directory != screenCastDirectory {
		t.Fatalf("missing output path %#v", stopped)
	}
	data, err := os.ReadFile(filepath.Join(stopped.Directory, stopped.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "headvideo" {
		t.Fatalf("unexpected finalized data %q", data)
	}
	if info, err := os.Stat(filepath.Join(stopped.Directory, stopped.FileName)); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("unexpected final file mode info=%v err=%v", info, err)
	}
}

func TestAgentScreenCastStatusReflectsUnexpectedFFmpegExit(t *testing.T) {
	resetAgentScreenCastForTest(t)
	oldDir, oldLook, oldCommand, oldCard := screenCastDirectory, screenCastLookPath, screenCastCommand, screenCastCard
	screenCastDirectory = t.TempDir()
	screenCastLookPath = func(string) (string, error) { return "/fake/ffmpeg", nil }
	screenCastCard = func() (string, error) { return "/dev/dri/card7", nil }
	oldDetect := detectKMSPixelFormat
	detectKMSPixelFormat = func(context.Context, string, string) (string, error) { return "rgb565le", nil }
	t.Cleanup(func() { detectKMSPixelFormat = oldDetect })
	screenCastCommand = func(_ string, _ ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "echo capture-failed >&2; exit 7")
	}
	t.Cleanup(func() {
		_ = stopScreenCast()
		screenCastDirectory, screenCastLookPath, screenCastCommand, screenCastCard = oldDir, oldLook, oldCommand, oldCard
		resetAgentScreenCastForTest(t)
	})

	status, err := startScreenCast()
	if err == nil || !strings.Contains(err.Error(), "capture-failed") {
		t.Fatalf("expected immediate ffmpeg failure, status=%#v err=%v", status, err)
	}
	if status.Recording || !strings.Contains(status.Error, "capture-failed") {
		t.Fatalf("unexpected failed status %#v", status)
	}
}

func TestScreenCastInvalidMP4NeverReportsSuccess(t *testing.T) {
	resetAgentScreenCastForTest(t)
	oldDir, oldProbe := screenCastDirectory, screenCastProbe
	screenCastDirectory = t.TempDir()
	screenCastProbe = func(string) error { return errors.New("missing moov atom") }
	t.Cleanup(func() {
		screenCastDirectory, screenCastProbe = oldDir, oldProbe
		resetAgentScreenCastForTest(t)
	})
	file := "bad.mp4"
	tmp := filepath.Join(screenCastDirectory, "bad.recording.mp4")
	final := filepath.Join(screenCastDirectory, file)
	if err := os.WriteFile(tmp, []byte("not actually an mp4"), 0600); err != nil {
		t.Fatal(err)
	}
	proc := &screenCastProcess{
		fileName: file, finalPath: final, tempPath: tmp,
		done: make(chan struct{}), stopping: true,
	}
	screenCastRuntime.Lock()
	screenCastRuntime.active = proc
	screenCastRuntime.Unlock()
	finalizeAgentScreenCast(proc, nil)
	status := screenCastStatus()
	if status.Error == "" || !strings.Contains(status.Error, "missing moov") {
		t.Fatalf("broken mp4 should fail visibly: %+v", status)
	}
	if _, err := os.Stat(final); !os.IsNotExist(err) {
		t.Fatalf("corrupt file exposed as playable: %v", err)
	}
	partial := filepath.Join(screenCastDirectory, "bad.incomplete.mp4")
	if _, err := os.Stat(partial); err != nil {
		t.Fatalf("partial video should be retained: %v", err)
	}
}

func TestScreenCastSceneOrientation(t *testing.T) {
	for rotation, want := range map[int]string{
		0:   "hwdownload,format=rgb565le",
		90:  "hwdownload,format=rgb565le,transpose=cclock",
		180: "hwdownload,format=rgb565le,hflip,vflip",
		270: "hwdownload,format=rgb565le,transpose=clock",
	} {
		args := screenCastFFmpegArgsRotated("/dev/dri/card1", "/tmp/out.mp4", "rgb565le", rotation)
		for i, arg := range args {
			if arg == "-vf" && args[i+1] != want {
				t.Fatalf("rotation %d: %s != %s", rotation, args[i+1], want)
			}
		}
	}
	if _, err := startScreenCastRotated(45); err == nil {
		t.Fatal("invalid angle accepted")
	}
}
