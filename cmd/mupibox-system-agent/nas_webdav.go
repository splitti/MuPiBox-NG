package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// WebDAV shares are mounted with rclone (FUSE) at the same target as SMB
// shares, so scanning, playback, local copies and the gallery work unchanged.
// davfs2 is deliberately not used: it downloads every opened file completely
// into its cache, which turns reading a few KB of tags into a full download.
const webDAVMountTimeout = 20 * time.Second

func webDAVUnit(id string) string {
	return "mupibox-nas-webdav-" + strings.NewReplacer(".", "-", "_", "-").Replace(id) + ".service"
}

func validateWebDAVRequest(input request) error {
	if _, err := nasTargetPath(input.NASID); err != nil {
		return err
	}
	raw := strings.TrimSpace(input.NASURL)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, " \r\n\t\x00") {
		return errors.New("invalid WebDAV URL")
	}
	for _, pair := range []struct{ name, value string }{{"username", input.NASUsername}, {"password", input.NASPassword}} {
		if strings.ContainsAny(pair.value, "\r\n\x00") {
			return fmt.Errorf("invalid NAS %s", pair.name)
		}
	}
	if !input.NASGuest && strings.TrimSpace(input.NASUsername) == "" {
		return errors.New("NAS username is required")
	}
	return nil
}

// webDAVRcloneConfig is the rclone remote definition. obscuredPassword is
// rclone's reversible obscuring (the file is 0600 and removed after mount).
func webDAVRcloneConfig(rawURL, username, obscuredPassword string) string {
	var b strings.Builder
	b.WriteString("[nas]\ntype = webdav\nvendor = other\n")
	b.WriteString("url = " + strings.TrimSpace(rawURL) + "\n")
	if username != "" {
		b.WriteString("user = " + username + "\n")
	}
	if obscuredPassword != "" {
		b.WriteString("pass = " + obscuredPassword + "\n")
	}
	return b.String()
}

// webDAVMountArgs keeps tag reads cheap: no VFS cache, a 4 KB first range
// request that doubles while a file is read on (playback), and no 16 MB
// read-ahead per open file. Directory listings carry size and mtime, so
// stats need no extra request. Measured on box .110: 64 KB first chunks
// transferred ~45 KB per scanned file, 4 KB ~5 KB at the same speed.
func webDAVMountArgs(target, configPath, cacheDir string, uid, gid int, insecureTLS bool) []string {
	args := []string{"mount", "nas:", target,
		"--config", configPath, "--cache-dir", cacheDir,
		"--read-only", "--allow-other",
		"--uid", strconv.Itoa(uid), "--gid", strconv.Itoa(gid), "--umask", "0227",
		"--vfs-cache-mode", "off",
		"--vfs-read-chunk-size", "4K", "--vfs-read-chunk-size-limit", "32M",
		"--buffer-size", "0",
		"--dir-cache-time", "1h", "--attr-timeout", "10m", "--poll-interval", "0",
		"--timeout", "60s", "--contimeout", "10s", "--low-level-retries", "3",
		"--log-level", "NOTICE",
	}
	if insecureTLS {
		args = append(args, "--no-check-certificate")
	}
	return args
}

func rcloneObscure(ctx context.Context, rclone, password string) (string, error) {
	cmd := exec.CommandContext(ctx, rclone, "obscure", "-")
	cmd.Stdin = strings.NewReader(password)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("rclone obscure: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// webDAVToolPaths checks both requirements. rclone can be installed while
// fuse3 is absent, so testing only rclone is not sufficient.
func webDAVToolPaths(lookup func(string) (string, error)) (string, []string) {
	rclone, rcloneErr := lookup("rclone")
	_, fuseErr := lookup("fusermount3")
	var missing []string
	if rcloneErr != nil {
		missing = append(missing, "rclone")
	}
	if fuseErr != nil {
		missing = append(missing, "fuse3")
	}
	return rclone, missing
}

func mountWebDAV(ctx context.Context, input request) error {
	if err := validateWebDAVRequest(input); err != nil {
		return err
	}
	rclone, missing := webDAVToolPaths(exec.LookPath)
	var err error
	if len(missing) > 0 {
		// Never block a 20-second NAS request on apt. The dedicated systemd
		// oneshot installs only WebDAV packages without interrupting playback.
		if err := runCommand(ctx, "systemctl", "start", "--no-block", "mupibox-webdav-dependencies.service"); err != nil {
			return fmt.Errorf("WebDAV needs %s; automatic installation could not be started: %w", strings.Join(missing, ", "), err)
		}
		return fmt.Errorf("WebDAV is installing %s automatically; please retry the connection shortly", strings.Join(missing, ", "))
	}
	target, _ := nasTargetPath(input.NASID)
	if err := os.MkdirAll(target, 0750); err != nil {
		return err
	}
	account, err := user.Lookup("mupibox")
	if err != nil {
		return fmt.Errorf("lookup mupibox account: %w", err)
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return err
	}
	obscured := ""
	if !input.NASGuest && input.NASPassword != "" {
		if obscured, err = rcloneObscure(ctx, rclone, input.NASPassword); err != nil {
			return err
		}
	}
	username := ""
	if !input.NASGuest {
		username = strings.TrimSpace(input.NASUsername)
	}
	runtimeDir := "/run/mupibox-system-agent"
	if err := os.MkdirAll(runtimeDir, 0700); err != nil {
		return err
	}
	configPath := filepath.Join(runtimeDir, "nas-"+input.NASID+".rclone.conf")
	if err := os.WriteFile(configPath, []byte(webDAVRcloneConfig(input.NASURL, username, obscured)), 0600); err != nil {
		return fmt.Errorf("write WebDAV configuration: %w", err)
	}
	// rclone reads the remote once at start; the credentials file only has
	// to exist until the mount is up.
	defer os.Remove(configPath)
	// rclone mount authenticates lazily: with a wrong password or URL the
	// mount still comes up and only every listing fails. One listing first
	// turns that into a clear error before anything is mounted.
	if err := checkWebDAVAccess(ctx, rclone, configPath, input.NASInsecureTLS); err != nil {
		return err
	}
	unit := webDAVUnit(input.NASID)
	_ = runCommand(ctx, "systemctl", "stop", unit)
	_ = runCommand(ctx, "systemctl", "reset-failed", unit)
	args := append([]string{"--quiet", "--collect", "--unit", unit, "--property", "Type=simple", rclone},
		webDAVMountArgs(target, configPath, filepath.Join(runtimeDir, "rclone-cache"), uid, gid, input.NASInsecureTLS)...)
	if err := runCommand(ctx, "systemd-run", args...); err != nil {
		return fmt.Errorf("start WebDAV mount: %w", err)
	}
	deadline := time.Now().Add(webDAVMountTimeout)
	for !hostMountPoint(target) {
		if time.Now().After(deadline) || ctx.Err() != nil || runCommand(ctx, "systemctl", "is-active", "--quiet", unit) != nil {
			detail := webDAVFailureDetail(unit)
			_ = runCommand(context.Background(), "systemctl", "stop", unit)
			if detail != "" {
				return fmt.Errorf("WebDAV mount failed: %s", detail)
			}
			return errors.New("WebDAV mount failed (check URL, credentials and certificate)")
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

// webDAVAccessTimeout bounds the pre-mount listing. The agent gives the
// whole nas-mount request 20 s, so the check must leave room for rclone
// mount to come up; a slower server fails here with a readable message.
const webDAVAccessTimeout = 12 * time.Second

func checkWebDAVAccess(ctx context.Context, rclone, configPath string, insecureTLS bool) error {
	checkCtx, cancel := context.WithTimeout(ctx, webDAVAccessTimeout)
	defer cancel()
	args := webDAVAccessArgs(configPath, insecureTLS)
	out, err := exec.CommandContext(checkCtx, rclone, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	return fmt.Errorf("WebDAV access failed: %s", webDAVErrorSummary(string(out)))
}

func webDAVAccessArgs(configPath string, insecureTLS bool) []string {
	args := []string{"lsf", "nas:", "--config", configPath, "--max-depth", "1", "--dirs-only",
		"--timeout", "10s", "--contimeout", "8s", "--low-level-retries", "1", "--retries", "1"}
	if insecureTLS {
		args = append(args, "--no-check-certificate")
	}
	return args
}

// webDAVErrorSummary maps rclone's output to a short message. rclone never
// prints the password (it only lives in the 0600 config file).
func webDAVErrorSummary(output string) string {
	lower := strings.ToLower(output)
	switch {
	case strings.Contains(lower, "401") || strings.Contains(lower, "unauthorized"):
		return "user name or password rejected (401)"
	case strings.Contains(lower, "403") || strings.Contains(lower, "forbidden"):
		return "access to this folder is not allowed (403)"
	case strings.Contains(lower, "404") || strings.Contains(lower, "not found"):
		return "folder not found (404) - check the WebDAV address"
	case strings.Contains(lower, "x509") || strings.Contains(lower, "certificate"):
		return "certificate not trusted - for a self-signed NAS certificate enable the option in the share settings"
	case strings.Contains(lower, "connection refused") || strings.Contains(lower, "no such host") || strings.Contains(lower, "timeout") || strings.Contains(lower, "no route"):
		return "server not reachable - check address and port"
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if len(last) > 200 {
		last = last[:200]
	}
	if last == "" {
		return "unknown error"
	}
	return last
}

// webDAVFailureDetail returns rclone's last error line without credentials
// (the config file holds them, never the command line or the log).
func webDAVFailureDetail(unit string) string {
	out, err := exec.Command("journalctl", "-u", unit, "-n", "15", "--no-pager", "-o", "cat").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.Contains(line, "ERROR") || strings.Contains(line, "Fatal") || strings.Contains(line, "CRITICAL") {
			if len(line) > 300 {
				line = line[:300]
			}
			return line
		}
	}
	return ""
}

// stopWebDAVMount ends the rclone unit of a share, if any; rclone unmounts
// its FUSE filesystem when stopped.
func stopWebDAVMount(ctx context.Context, id string) {
	unit := webDAVUnit(id)
	if runCommand(ctx, "systemctl", "is-active", "--quiet", unit) == nil {
		_ = runCommand(ctx, "systemctl", "stop", unit)
	}
}
