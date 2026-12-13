package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnabledDSIVideoCmdlineRepairsBlackScreenWithoutTouchingHDMI(t *testing.T) {
	const original = "console=tty1 root=/dev/mmcblk0p2 video=HDMI-A-1:1920x1080d video=DSI-2:720x1280d,rotate=270 loglevel=3\n"
	want := "console=tty1 root=/dev/mmcblk0p2 video=HDMI-A-1:1920x1080d video=DSI-2:720x1280e,rotate=270 loglevel=3\n"
	got := enabledDSIVideoCmdline(original, "DSI-2", "720x1280", 270)
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if repeat := enabledDSIVideoCmdline(got, "DSI-2", "720x1280", 270); repeat != want {
		t.Fatalf("repair was not idempotent: %q", repeat)
	}
}

func TestEnabledDSIVideoCmdlinePreservesExistingVideoOptions(t *testing.T) {
	for _, tc := range []struct{ before, want string }{
		{"video=DSI-1:720x1280,rotate=0,reflect_x=1", "video=DSI-1:720x1280e,rotate=90,reflect_x=1\n"},
		{"quiet video=DSI-1:720x1280@60d,rotate=270", "quiet video=DSI-1:720x1280e,rotate=90\n"},
		{"quiet video=DSI-1:d", "quiet video=DSI-1:720x1280e,rotate=90\n"},
		{"quiet", "quiet video=DSI-1:720x1280e,rotate=90\n"},
		{"quiet video=DSI-1:720x1280d video=DSI-1:720x1280e,rotate=180", "quiet video=DSI-1:720x1280e,rotate=90\n"},
	} {
		got := enabledDSIVideoCmdline(tc.before, "DSI-1", "720x1280", 90)
		if got != tc.want {
			t.Errorf("%q -> %q, want %q", tc.before, got, tc.want)
		}
	}
}

func TestRepairEnabledDSIVideoOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cmdline.txt")
	if err := os.WriteFile(path, []byte("root=PARTUUID=xxx video=DSI-2:720x1280d,rotate=270\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := repairEnabledDSIVideo(path, "DSI-2", "720x1280", 270); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "video=DSI-2:720x1280e,rotate=270") || !strings.Contains(string(b), "root=PARTUUID=xxx") {
		t.Fatalf("wrong repaired cmdline: %s", b)
	}
}
