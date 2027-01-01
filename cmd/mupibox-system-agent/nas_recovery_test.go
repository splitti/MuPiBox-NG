package main

import (
	"slices"
	"testing"
)

func TestSMBRecoveryOptionsAndMountGuard(t *testing.T) {
	for _, opt := range []string{"ro", "nosuid", "nodev", "noexec", "soft", "nosharesock", "echo_interval=10"} {
		if !slices.Contains(smbReadOnlyOptions(), opt) {
			t.Fatalf("missing %s", opt)
		}
	}
	target := "/var/lib/mupibox-ng/mounts/nas/test"
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"10 1 0:42 / " + target + " ro,nosuid - cifs //example/share ro", true},
		{"10 1 0:42 / " + target + " rw,nosuid - cifs //example/share rw", false},
		{"10 1 0:42 / " + target + " ro,nosuid - fuse.rclone example ro", false},
		{"10 1 0:42 / " + target + "-other ro,nosuid - cifs //example/share ro", false},
	} {
		if got := readOnlyCIFSMount(tc.line, target); got != tc.want {
			t.Errorf("%q: %v", tc.line, got)
		}
	}
}

func TestShutdownOnlyDetachesManagedReadOnlyCIFS(t *testing.T) {
	root := "/var/lib/mupibox-ng/mounts/nas/"
	raw := "1 0 0:42 / " + root + "good ro,nosuid - cifs //example/share ro\n" +
		"2 0 0:43 / " + root + "write rw - cifs //example/share rw\n" +
		"3 0 0:44 / " + root + "webdav ro - fuse.rclone example ro\n" +
		"4 0 0:45 / " + root + "nested/child ro - cifs //example/share ro\n" +
		"5 0 0:46 / /mnt/unrelated ro - cifs //example/share ro\n" +
		"6 0 0:47 / " + root + "stacked ro - cifs //example/share ro\n" +
		"7 0 0:48 / " + root + "stacked rw - tmpfs tmpfs rw\n" +
		"8 20 0:49 / " + root + "copied ro shared:1 master:9 - cifs //example/share ro\n" +
		"9 21 0:49 / " + root + "copied ro shared:2 master:9 - cifs //example/share ro\n"
	if got := readOnlyCIFSNASMounts(raw); !slices.Equal(got, []string{root + "good", root + "copied"}) {
		t.Fatalf("unsafe or missing shutdown target: %v", got)
	}
}
