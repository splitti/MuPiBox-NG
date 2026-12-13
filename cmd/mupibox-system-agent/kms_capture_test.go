package main

import (
	"strings"
	"testing"
)

func TestParseKMSPixelFormat(t *testing.T) {
	for _, format := range []string{"rgb565le", "bgr0", "bgra", "x2rgb10le"} {
		t.Run(format, func(t *testing.T) {
			output := "[AVHWDeviceContext @ 0x123] Opened DRM device\n[kmsgrab @ 0x456] Format is " + format + ", from DRM format 36314752 modifier 0.\n"
			got, err := parseKMSPixelFormat(output)
			if err != nil || got != format {
				t.Fatalf("got %q, %v; want %q", got, err, format)
			}
			args := strings.Join(remoteDisplayCaptureArgs("/dev/dri/card1", got), " ")
			if !strings.Contains(args, "-vf hwdownload,format="+format) {
				t.Fatal(args)
			}
		})
	}
	for _, output := range []string{
		"", "Failed to open DRM device",
		"[other] Format is bgr0, from DRM format 0",
		"[kmsgrab @ 0x1] Format is rgb565le,scale=1:1, from DRM format 0",
	} {
		if got, err := parseKMSPixelFormat(output); err == nil {
			t.Fatalf("accepted %q as %q", output, got)
		}
	}
}

func TestScreenCastVideoFilterFollowsAllInputs(t *testing.T) {
	args := screenCastFFmpegArgs("/dev/dri/card1", "/tmp/out.mp4", "rgb565le")
	lastInput, filter := -1, -1
	for i, arg := range args {
		if arg == "-i" {
			lastInput = i
		}
		if arg == "-vf" {
			filter = i
		}
	}
	if filter <= lastInput || args[filter+1] != "hwdownload,format=rgb565le" {
		t.Fatalf("video output filter must follow the KMS input: %v", args)
	}
}
