package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWebDAVRequestValidation(t *testing.T) {
	valid := request{NASID: "nas-abc", NASURL: "https://nas.local:8443/Multimedia", NASUsername: "kind", NASPassword: "geheim"}
	if err := validateWebDAVRequest(valid); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	for name, mutate := range map[string]func(*request){
		"ftp scheme":      func(r *request) { r.NASURL = "ftp://nas/x" },
		"credentials":     func(r *request) { r.NASURL = "https://user:pw@nas/x" },
		"query":           func(r *request) { r.NASURL = "https://nas/x?a=b" },
		"newline in url":  func(r *request) { r.NASURL = "https://nas/x\n[evil]" },
		"newline in user": func(r *request) { r.NASUsername = "a\ntype = local" },
		"newline in pass": func(r *request) { r.NASPassword = "a\nb" },
		"missing user":    func(r *request) { r.NASUsername = "" },
		"invalid id":      func(r *request) { r.NASID = "../x" },
		"no host":         func(r *request) { r.NASURL = "https:///x" },
	} {
		r := valid
		mutate(&r)
		if err := validateWebDAVRequest(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	guest := valid
	guest.NASGuest, guest.NASUsername, guest.NASPassword = true, "", ""
	if err := validateWebDAVRequest(guest); err != nil {
		t.Fatalf("guest rejected: %v", err)
	}
}

func TestWebDAVRcloneConfigAndMountArguments(t *testing.T) {
	config := webDAVRcloneConfig(" https://nas/dav ", "kind", "OBSCURED")
	for _, line := range []string{"[nas]", "type = webdav", "url = https://nas/dav", "user = kind", "pass = OBSCURED"} {
		if !strings.Contains(config, line+"\n") {
			t.Fatalf("config lacks %q:\n%s", line, config)
		}
	}
	if strings.Contains(webDAVRcloneConfig("https://nas", "", ""), "user =") {
		t.Fatal("guest config must not contain a user")
	}
	args := webDAVMountArgs("/mnt/x", "/run/x.conf", "/run/cache", 1001, 1002, false)
	for _, want := range [][]string{{"--read-only"}, {"--allow-other"}, {"--vfs-cache-mode", "off"}, {"--buffer-size", "0"}, {"--vfs-read-chunk-size", "4K"},
		{"--uid", "1001"}, {"--gid", "1002"}, {"--umask", "0227"}, {"--config", "/run/x.conf"}} {
		i := slices.Index(args, want[0])
		if i < 0 || (len(want) == 2 && (i+1 >= len(args) || args[i+1] != want[1])) {
			t.Fatalf("missing %v in %v", want, args)
		}
	}
	if slices.Contains(args, "--no-check-certificate") {
		t.Fatal("certificate checks must stay on by default")
	}
	if !slices.Contains(webDAVMountArgs("/mnt/x", "c", "d", 1, 1, true), "--no-check-certificate") {
		t.Fatal("insecure TLS option ignored")
	}
	for _, arg := range args {
		if strings.Contains(arg, "OBSCURED") || strings.Contains(arg, "pass") {
			t.Fatalf("credential on the command line: %q", arg)
		}
	}
}

func TestWebDAVErrorSummaryIsUnderstandable(t *testing.T) {
	for output, want := range map[string]string{
		"2026/10/16 ERROR : : error listing: couldn't list files: 401 Unauthorized":               "password rejected",
		"Failed to lsf: Get \"https://nas:8443/\": x509: certificate signed by unknown authority": "certificate",
		"dial tcp 192.168.249.5:8081: connect: connection refused":                                  "not reachable",
		"directory not found": "404",
	} {
		if got := webDAVErrorSummary(output); !strings.Contains(got, want) {
			t.Errorf("%q -> %q, want %q", output, got, want)
		}
	}
}

func TestWebDAVAccessCheckLeavesTimeForTheMount(t *testing.T) {
	// nas-mount has 20 s in total; the listing must not use them up.
	if webDAVAccessTimeout+5*time.Second > 20*time.Second {
		t.Fatalf("access check %s leaves too little of the 20 s agent budget", webDAVAccessTimeout)
	}
	args := strings.Join(webDAVAccessArgs("/run/x.conf", true), " ")
	for _, want := range []string{"--timeout 10s", "--contimeout 8s", "--no-check-certificate", "--config /run/x.conf"} {
		if !strings.Contains(args, want) {
			t.Fatalf("access check args %q miss %q", args, want)
		}
	}
}

func TestWebDAVToolPaths(t *testing.T) {
	lookup := func(available map[string]bool) func(string) (string, error) {
		return func(name string) (string, error) {
			if available[name] {
				return "/usr/bin/" + name, nil
			}
			return "", fmt.Errorf("%s not installed", name)
		}
	}
	for _, tc := range []struct {
		name        string
		installed   map[string]bool
		wantMissing []string
	}{
		{"both installed", map[string]bool{"rclone": true, "fusermount3": true}, nil},
		{"both missing", map[string]bool{}, []string{"rclone", "fuse3"}},
		{"only rclone present", map[string]bool{"rclone": true}, []string{"fuse3"}},
		{"only fuse3 present", map[string]bool{"fusermount3": true}, []string{"rclone"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rclone, missing := webDAVToolPaths(lookup(tc.installed))
			if !slices.Equal(missing, tc.wantMissing) {
				t.Fatalf("missing tools = %v; want %v", missing, tc.wantMissing)
			}
			if tc.installed["rclone"] && rclone != "/usr/bin/rclone" {
				t.Fatalf("unexpected rclone path: %q", rclone)
			}
		})
	}
}
