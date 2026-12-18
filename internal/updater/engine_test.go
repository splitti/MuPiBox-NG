package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeServices/fakeHealth let engine_test cover the full orchestration
// (stop/backup/activate/start/health-check/rollback) without systemd,
// root, or a real HTTP server -- exactly this round's "mocked/local
// services" instruction.
type fakeServices struct {
	stopCalls, startCalls int
	failStart, failStop   bool
}

func (f *fakeServices) Stop(ctx context.Context) error {
	f.stopCalls++
	if f.failStop {
		return errors.New("simulated service stop failure")
	}
	return nil
}
func (f *fakeServices) Start(ctx context.Context) error {
	f.startCalls++
	if f.failStart {
		return errors.New("simulated service start failure")
	}
	return nil
}

type fakeHealth struct{ fail bool }

func (f fakeHealth) Healthy(ctx context.Context) error {
	if f.fail {
		return errors.New("simulated health check failure")
	}
	return nil
}

// versionHealth fails only while one release is active: a candidate that
// never becomes healthy, with a healthy previous release.
type versionHealth struct {
	layout    Layout
	unhealthy string
}

func (h versionHealth) Healthy(ctx context.Context) error {
	if current, _ := h.layout.CurrentVersion(); current == h.unhealthy {
		return errors.New("simulated health check failure of " + current)
	}
	return nil
}

// fakeSystemManager lets tests cover release-runtime sync, the
// confirmation reboot and its retry/fallback without systemd or root.
type fakeSystemManager struct {
	daemonReloadCalls int
	disabledUnits     []string
	enabledUnits      []string
	rebootCalls       int
	failReboot        bool
	noBlockStarted    []string
}

func (f *fakeSystemManager) DaemonReload(ctx context.Context) error {
	f.daemonReloadCalls++
	return nil
}
func (f *fakeSystemManager) DisableNow(ctx context.Context, unit string) error {
	f.disabledUnits = append(f.disabledUnits, unit)
	return nil
}
func (f *fakeSystemManager) Enable(ctx context.Context, unit string) error {
	f.enabledUnits = append(f.enabledUnits, unit)
	return nil
}
func (f *fakeSystemManager) Reboot(ctx context.Context) error {
	f.rebootCalls++
	if f.failReboot {
		return errors.New("simulated reboot failure")
	}
	return nil
}
func (f *fakeSystemManager) StartNoBlock(ctx context.Context, unit string) error {
	f.noBlockStarted = append(f.noBlockStarted, unit)
	return nil
}

// buildArtifact creates a release-shaped tar.gz with the same single
// top-level directory public MuPiBox artifacts use. Every release is
// assumed to ship the INST-001 recovery bootstrap (bin/mupibox-boot-
// confirm + its unit) by default -- omit lets a test build a release
// payload that predates the mechanism entirely (see
// TestEngineInstallInstallsRecoveryBootstrapBeforeAnyTransactionalState's
// missing-bootstrap case).
func buildArtifact(t *testing.T, dir, version string, files map[string]string, omit ...string) (path, sum string) {
	t.Helper()
	path = filepath.Join(dir, "artifact-"+version+".tar.gz")
	root := "mupibox-ng-" + version + "-linux-arm64"
	all := map[string]string{
		"VERSION":                             version + "\n",
		"bin/mupibox":                         "binary",
		"bin/mupibox-system-agent":            "system-agent",
		"bin/mupibox-updater":                 "updater",
		"bin/mupi-update":                     "update-cli",
		"bin/mupibox-boot-confirm":            "boot-confirm-" + version,
		"deploy/mupibox-boot-confirm.service": "[Unit]\nDescription=test boot-confirm " + version + "\n",
		"deploy/mupibox-ng.service":           "[Unit]\nDescription=test mupibox-ng " + version + "\n",
	}
	for name, content := range files {
		all[name] = content
	}
	for _, name := range omit {
		delete(all, name)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, content := range all {
		name = root + "/" + name
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(content)), Mode: 0755}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(data)
	return path, hex.EncodeToString(h[:])
}

func newTestEngine(t *testing.T, services *fakeServices, health HealthChecker, system SystemManager) (*Engine, Layout, string) {
	t.Helper()
	root := t.TempDir()
	// SystemdUnitDir MUST be a temp directory, never the zero value (the
	// real /etc/systemd/system) -- InstallRecoveryBootstrap/
	// SyncReleaseRuntime write there.
	layout := Layout{Root: filepath.Join(root, "release"), SystemdUnitDir: filepath.Join(root, "systemd-units")}
	if err := os.MkdirAll(layout.SystemdUnitDir, 0755); err != nil {
		t.Fatal(err)
	}
	backupRoot := filepath.Join(root, "backups")
	statusPath := filepath.Join(root, "updates", "status.json")
	paths := PersistentPaths{
		Database:     filepath.Join(root, "state", "mupibox.db"),
		SystemConfig: filepath.Join(root, "state", "config.json"),
	}
	if err := os.MkdirAll(filepath.Dir(paths.Database), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Database, []byte("original-db"), 0644); err != nil {
		t.Fatal(err)
	}
	engine := New(layout, paths, backupRoot, NewStatusStore(statusPath), services, health, system)
	return engine, layout, root
}

func TestEngineInstallHappyPath(t *testing.T) {
	services := &fakeServices{}
	system := &fakeSystemManager{}
	engine, layout, root := newTestEngine(t, services, fakeHealth{}, system)

	artifactPath, sum := buildArtifact(t, root, "0.1.0-alpha.1", map[string]string{"bin/mupibox": "binary-v1"})
	release := &Release{Version: "0.1.0-alpha.1", Artifact: "artifact.tar.gz", ArtifactURL: "file://" + artifactPath, SHA256: sum, Architecture: "arm64"}
	var hostSynced []string
	engine.HostSync = func(_ context.Context, dir string) error {
		hostSynced = append(hostSynced, dir)
		if system.rebootCalls != 0 {
			t.Error("host preparation must run before the confirmation reboot")
		}
		return nil
	}

	if err := engine.Install(context.Background(), ChannelAlpha, release); err != nil {
		t.Fatalf("expected install to succeed, got: %v", err)
	}
	if wantDir, _ := layout.ReleaseDir("0.1.0-alpha.1"); len(hostSynced) != 1 || hostSynced[0] != wantDir {
		t.Fatalf("host preparation ran for %v, want the activated release once", hostSynced)
	}
	if services.stopCalls != 1 || services.startCalls != 1 {
		t.Fatalf("expected exactly one stop and one start, got stop=%d start=%d", services.stopCalls, services.startCalls)
	}
	current, err := layout.CurrentVersion()
	if err != nil || current != "0.1.0-alpha.1" {
		t.Fatalf("expected current version 0.1.0-alpha.1, got %q err %v", current, err)
	}
	releaseDir, _ := layout.ReleaseDir("0.1.0-alpha.1")
	data, err := os.ReadFile(filepath.Join(releaseDir, "bin", "mupibox"))
	if err != nil || string(data) != "binary-v1" {
		t.Fatalf("expected the staged binary to be activated, got %q err %v", data, err)
	}

	// A successful live health check must NOT be treated as confirmed
	// (see INST-001 design): pending.json stays open until a real boot
	// confirms it, and the final status reflects that, not "complete".
	status, err := engine.Status.Read()
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateRunning || status.Stage != StageRebootPending {
		t.Fatalf("expected a reboot-pending status (not yet confirmed), got %+v", status)
	}
	marker, err := layout.ReadPendingMarker()
	if err != nil || marker == nil {
		t.Fatalf("expected an open pending marker after install, got %v err %v", marker, err)
	}
	if marker.Phase != PhaseAwaitingBootConfirmation || marker.CandidateVersion != "0.1.0-alpha.1" || marker.PreviousVersion != "" {
		t.Fatalf("unexpected pending marker: %+v", marker)
	}
	if marker.BackupDir == "" {
		t.Fatal("expected pending marker to record the backup directory taken for this update")
	}

	// The recovery bootstrap must be installed at its stable path,
	// independent of CurrentLink.
	recoveryBin, err := os.ReadFile(layout.RecoveryBinPath())
	if err != nil || string(recoveryBin) != "boot-confirm-0.1.0-alpha.1" {
		t.Fatalf("expected recovery bootstrap binary installed, got %q err %v", recoveryBin, err)
	}
	recoveryUnit, err := os.ReadFile(filepath.Join(layout.SystemdUnitDir, "mupibox-boot-confirm.service"))
	if err != nil || !strings.Contains(string(recoveryUnit), "0.1.0-alpha.1") {
		t.Fatalf("expected recovery bootstrap unit installed, got %q err %v", recoveryUnit, err)
	}
	recoveryVersion, err := os.ReadFile(layout.RecoveryVersionPath())
	if err != nil || strings.TrimSpace(string(recoveryVersion)) != "0.1.0-alpha.1" {
		t.Fatalf("expected recovery/VERSION to record the installed version, got %q err %v", recoveryVersion, err)
	}

	// The release's own units must be synced into the (fake) systemd unit
	// directory, and NOT include the recovery unit's name in the wanted
	// set (it is handled exclusively by InstallRecoveryBootstrap).
	if _, err := os.Stat(filepath.Join(layout.SystemdUnitDir, "mupibox-ng.service")); err != nil {
		t.Fatalf("expected release-runtime unit installed: %v", err)
	}
	if system.daemonReloadCalls == 0 {
		t.Fatal("expected daemon-reload to be called by the release-runtime sync")
	}
	if system.rebootCalls != 1 {
		t.Fatalf("expected exactly one confirmation reboot to be triggered, got %d", system.rebootCalls)
	}
	// Regression test for a real hardware-testing finding: the recovery
	// unit was installed but never enabled, so it silently never ran at
	// boot. systemctl enable must be called explicitly -- unlike every
	// other release-runtime unit, it has no earlier install to rely on.
	if len(system.enabledUnits) != 1 || system.enabledUnits[0] != "mupibox-boot-confirm.service" {
		t.Fatalf("expected the recovery unit to be explicitly enabled, got %v", system.enabledUnits)
	}
}

func TestEngineInstallRejectsChecksumMismatch(t *testing.T) {
	services := &fakeServices{}
	engine, layout, root := newTestEngine(t, services, fakeHealth{}, &fakeSystemManager{})

	artifactPath, _ := buildArtifact(t, root, "0.1.0-alpha.1", map[string]string{"bin/mupibox": "binary-v1"})
	release := &Release{Version: "0.1.0-alpha.1", ArtifactURL: "file://" + artifactPath, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Architecture: "arm64"}

	if err := engine.Install(context.Background(), ChannelAlpha, release); err == nil {
		t.Fatal("expected install to fail on checksum mismatch")
	}
	if services.stopCalls != 0 {
		t.Fatal("services must never be stopped when the checksum check fails before backup/activation")
	}
	if current, _ := layout.CurrentVersion(); current != "" {
		t.Fatalf("expected no release to be activated after a checksum failure, got %q", current)
	}
	status, _ := engine.Status.Read()
	if status.State != StateFailed || status.Stage != StageFailed {
		t.Fatalf("expected a failed status, got %+v", status)
	}
}

func TestEngineInstallRollsBackOnHealthCheckFailure(t *testing.T) {
	services := &fakeServices{}
	engine, layout, root := newTestEngine(t, services, fakeHealth{fail: true}, &fakeSystemManager{})

	// First install a known-good v1 release so there's something to roll
	// back to.
	artifactV1, sumV1 := buildArtifact(t, root, "0.1.0-alpha.1", map[string]string{"bin/mupibox": "binary-v1"})
	releaseV1 := &Release{Version: "0.1.0-alpha.1", ArtifactURL: "file://" + artifactV1, SHA256: sumV1, Architecture: "arm64"}
	engine.Health = fakeHealth{fail: false}
	if err := engine.Install(context.Background(), ChannelAlpha, releaseV1); err != nil {
		t.Fatalf("expected v1 install to succeed as test setup: %v", err)
	}
	// Simulate a real boot having already confirmed v1 -- Install() itself
	// never does this (a live health check is not a boot confirmation,
	// see INST-001 design), and Install() refuses to start a second
	// update while a marker is still open.
	if err := layout.DeletePendingMarker(); err != nil {
		t.Fatalf("failed to simulate v1 boot confirmation: %v", err)
	}

	// Now attempt v2 with a failing health check.
	engine.Health = versionHealth{layout: layout, unhealthy: "0.1.0-alpha.2"}
	artifactV2, sumV2 := buildArtifact(t, root, "0.1.0-alpha.2", map[string]string{"bin/mupibox": "binary-v2"})
	releaseV2 := &Release{Version: "0.1.0-alpha.2", ArtifactURL: "file://" + artifactV2, SHA256: sumV2, Architecture: "arm64"}
	if err := engine.Install(context.Background(), ChannelAlpha, releaseV2); err == nil {
		t.Fatal("expected install to fail when the post-activation health check fails")
	}

	current, err := layout.CurrentVersion()
	if err != nil || current != "0.1.0-alpha.1" {
		t.Fatalf("expected rollback to 0.1.0-alpha.1 after a failed health check, got %q err %v", current, err)
	}
	status, _ := engine.Status.Read()
	if status.State != StateFailed || status.Stage != StageFailed {
		t.Fatalf("expected a failed status after rollback, got %+v", status)
	}
	// The engine calls Start twice more after the initial v1 install's
	// Start (once trying to bring v2 up, once restarting after rollback).
	if services.startCalls != 3 {
		t.Fatalf("expected 3 total start calls (v1 install, v2 attempt, rollback restart), got %d", services.startCalls)
	}
	// This rollback ran synchronously within Install() itself -- nothing
	// is left open for a later boot to confirm or resume.
	if marker, err := layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("expected no open pending marker after an in-process rollback, got %+v err %v", marker, err)
	}
}

func TestEngineCheckReportsUpdateAvailability(t *testing.T) {
	engine, _, root := newTestEngine(t, &fakeServices{}, fakeHealth{}, &fakeSystemManager{})
	manifestPath := filepath.Join(root, "manifest.json")
	manifest := Manifest{Schema: 1, Channels: map[Channel]*Release{
		ChannelAlpha: {Version: "0.1.0-alpha.5", ArtifactURL: "file:///tmp/x", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Architecture: "arm64"},
	}}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0644); err != nil {
		t.Fatal(err)
	}

	release, available, err := engine.Check(context.Background(), "file://"+manifestPath, ChannelAlpha)
	if err != nil {
		t.Fatal(err)
	}
	if !available || release.Version != "0.1.0-alpha.5" {
		t.Fatalf("expected an available update to 0.1.0-alpha.5, got release=%v available=%v", release, available)
	}

	if _, available, err := engine.Check(context.Background(), "file://"+manifestPath, ChannelStable); err != nil || available {
		t.Fatalf("expected no update available on an unpublished channel, got available=%v err=%v", available, err)
	}
}

func TestEngineCheckCustomBoxBuildUsesEmbeddedBaseVersion(t *testing.T) {
	engine, layout, root := newTestEngine(t, &fakeServices{}, fakeHealth{}, &fakeSystemManager{})
	custom := "0.2.0-alpha.60-test-device-plugin-exit-test"
	dir, err := layout.ReleaseDir(custom)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("0.2.0-alpha.60\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := layout.Activate(custom); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(root, "manifest-alpha61.json")
	data, err := json.Marshal(Manifest{Schema: 1, Channels: map[Channel]*Release{
		ChannelAlpha: {Version: "0.2.0-alpha.61", ArtifactURL: "file:///tmp/x",
			SHA256: strings.Repeat("a", 64), Architecture: "arm64"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0644); err != nil {
		t.Fatal(err)
	}
	for _, channel := range []Channel{ChannelAlpha, ChannelAuto} {
		rel, available, err := engine.Check(context.Background(), "file://"+manifestPath, channel)
		if err != nil || rel == nil || rel.Version != "0.2.0-alpha.61" || !available {
			t.Fatalf("%s: expected alpha.61 to be available on custom alpha.60; release=%+v available=%v error=%v", channel, rel, available, err)
		}
	}
	if actual, err := layout.CurrentVersion(); err != nil || actual != custom {
		t.Fatalf("rollback target must remain custom release directory: %q %v", actual, err)
	}
	// A new release must not appear just because the active build has a
	// custom suffix when it is already based on that same release.
	data, _ = json.Marshal(Manifest{Schema: 1, Channels: map[Channel]*Release{
		ChannelAlpha: {Version: "0.2.0-alpha.60", ArtifactURL: "file:///tmp/x",
			SHA256: strings.Repeat("a", 64), Architecture: "arm64"},
	}})
	if err := os.WriteFile(manifestPath, data, 0644); err != nil {
		t.Fatal(err)
	}
	if _, available, err := engine.Check(context.Background(), "file://"+manifestPath, ChannelAlpha); err != nil || available {
		t.Fatalf("same upstream release must not be offered again; available=%v err=%v", available, err)
	}
}

func TestEngineCheckAutoPrefersMoreMatureChannelOverNewerDevCore(t *testing.T) {
	engine, layout, root := newTestEngine(t, &fakeServices{}, fakeHealth{}, &fakeSystemManager{})

	devDir, err := layout.ReleaseDir("0.2.0-dev.9")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(devDir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := layout.Activate("0.2.0-dev.9"); err != nil {
		t.Fatal(err)
	}

	manifestPath := filepath.Join(root, "manifest-auto.json")
	manifest := Manifest{Schema: 1, Channels: map[Channel]*Release{
		ChannelDevelopment: {Version: "0.2.0-dev.10", ArtifactURL: "file:///tmp/dev", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Architecture: "arm64"},
		ChannelTest:        {Version: "0.1.0-test.1", ArtifactURL: "file:///tmp/test", SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Architecture: "arm64"},
	}}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0644); err != nil {
		t.Fatal(err)
	}

	release, available, err := engine.Check(context.Background(), "file://"+manifestPath, ChannelAuto)
	if err != nil {
		t.Fatal(err)
	}
	// Auto still resolves to the more mature Test channel, but a box already
	// running a newer development build is not offered the older Test build
	// as an "update" (audit E4: no automatic downgrade).
	if available || release == nil || release.Version != "0.1.0-test.1" {
		t.Fatalf("auto check got release=%#v available=%v, want Test 1 resolved but not offered as a downgrade", release, available)
	}
}

func TestEngineCheckNeverOffersDowngradeAcrossChannels(t *testing.T) {
	cases := []struct {
		current, stable, alpha string
		channel                Channel
		wantVersion            string
		wantAvailable          bool
	}{
		// The 1.0.0 cut: every Alpha box on Auto is offered Stable.
		{"0.2.0-alpha.96", "1.0.0", "0.2.0-alpha.96", ChannelAuto, "1.0.0", true},
		// A tester back on Auto with a newer alpha is not moved backwards.
		{"1.1.0-alpha.2", "1.0.0", "1.1.0-alpha.2", ChannelAuto, "1.0.0", false},
		{"1.1.0-alpha.2", "1.0.0", "1.1.0-alpha.2", ChannelStable, "1.0.0", false},
		// Explicit Alpha boxes stay on Alpha until a newer Alpha exists.
		{"0.2.0-alpha.96", "1.0.0", "0.2.0-alpha.96", ChannelAlpha, "0.2.0-alpha.96", false},
		{"1.0.0", "1.0.0", "1.0.1-alpha.1", ChannelAlpha, "1.0.1-alpha.1", true},
		{"1.0.0", "1.0.1", "1.0.1-alpha.1", ChannelAuto, "1.0.1", true},
		// A local release candidate is replaced by the final Stable.
		{"1.0.0-rc.1", "1.0.0", "0.2.0-alpha.96", ChannelAuto, "1.0.0", true},
	}
	for _, tc := range cases {
		engine, layout, root := newTestEngine(t, &fakeServices{}, fakeHealth{}, &fakeSystemManager{})
		dir, err := layout.ReleaseDir(tc.current)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := layout.Activate(tc.current); err != nil {
			t.Fatal(err)
		}
		manifest := Manifest{Schema: 1, Channels: map[Channel]*Release{
			ChannelStable: {Version: tc.stable, ArtifactURL: "file:///tmp/stable", SHA256: strings.Repeat("a", 64), Architecture: "arm64"},
			ChannelAlpha:  {Version: tc.alpha, ArtifactURL: "file:///tmp/alpha", SHA256: strings.Repeat("b", 64), Architecture: "arm64"},
		}}
		data, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		manifestPath := filepath.Join(root, "manifest.json")
		if err := os.WriteFile(manifestPath, data, 0644); err != nil {
			t.Fatal(err)
		}
		release, available, err := engine.Check(context.Background(), "file://"+manifestPath, tc.channel)
		if err != nil {
			t.Fatal(err)
		}
		if release == nil || release.Version != tc.wantVersion || available != tc.wantAvailable {
			t.Errorf("current=%s channel=%s: got %v available=%v, want %s available=%v", tc.current, tc.channel, release, available, tc.wantVersion, tc.wantAvailable)
		}
	}
}

func TestEngineInstallRestartsServicesAfterStopFailure(t *testing.T) {
	services := &fakeServices{failStop: true}
	engine, layout, root := newTestEngine(t, services, fakeHealth{}, &fakeSystemManager{})
	artifact, sum := buildArtifact(t, root, "0.1.0-alpha.1", nil)
	release := &Release{Version: "0.1.0-alpha.1", ArtifactURL: "file://" + artifact, SHA256: sum, Architecture: "arm64"}

	if err := engine.Install(context.Background(), ChannelAlpha, release); err == nil || !strings.Contains(err.Error(), "backing_up") {
		t.Fatalf("expected backing_up stop failure, got %v", err)
	}
	if services.stopCalls != 1 || services.startCalls != 1 {
		t.Fatalf("stop failure must trigger recovery start, got stop=%d start=%d", services.stopCalls, services.startCalls)
	}
	if version, _ := layout.CurrentVersion(); version != "" {
		t.Fatalf("backend stop failure must not activate a release, got %q", version)
	}
	if marker, err := layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("backend stop failure must not create pending marker: %+v %v", marker, err)
	}
}
