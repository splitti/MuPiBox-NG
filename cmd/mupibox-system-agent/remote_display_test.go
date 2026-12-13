package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRemoteDisplayCaptureArgsUsePersistentKMSAt15FPS(t *testing.T) {
	args := strings.Join(remoteDisplayCaptureArgs("/dev/dri/card9", "rgb565le"), " ")
	checks := []string{
		"-device /dev/dri/card9",
		"-framerate 15",
		"-f kmsgrab",
		"-vf hwdownload,format=rgb565le",
		"-c:v mjpeg",
		"-q:v 7",
		"-f image2pipe",
	}
	for _, want := range checks {
		if !strings.Contains(args, want) {
			t.Fatalf("capture args %q missing %q", args, want)
		}
	}
	for _, unwanted := range []string{"-frames:v 1", "-framerate 120"} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("persistent capture args %q unexpectedly contain %q", args, unwanted)
		}
	}
}

func TestConsumeRemoteDisplayMJPEGSplitsFrames(t *testing.T) {
	frame1 := []byte{0xff, 0xd8, 'a', 'b', 0xff, 0xd9}
	frame2 := []byte{0xff, 0xd8, 'c', 'd', 'e', 0xff, 0xd9}
	stream := append([]byte("noise"), frame1...)
	stream = append(stream, frame2...)
	var got [][]byte
	if err := consumeRemoteDisplayMJPEG(bytes.NewReader(stream), func(frame []byte) {
		got = append(got, append([]byte(nil), frame...))
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !bytes.Equal(got[0], frame1) || !bytes.Equal(got[1], frame2) {
		t.Fatalf("unexpected frames %#v", got)
	}
}

func TestRemoteTouchRejectsOutOfRangeCoordinates(t *testing.T) {
	touch := &virtualTouch{}
	if err := touch.Event("down", -1, 10); err == nil {
		t.Fatal("negative x must be rejected before accessing the device")
	}
	if err := touch.Event("down", 10, remoteDisplayHeight); err == nil {
		t.Fatal("y outside the display must be rejected before accessing the device")
	}
}
