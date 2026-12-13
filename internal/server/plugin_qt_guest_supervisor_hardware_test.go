//go:build qtguest_hardware

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func qtGuestSupervisorPiSpec(t *testing.T, entry string) qtGuestLaunchSpec {
	t.Helper()
	root := os.Getenv("MUPIBOX_QT_GUEST_E2E_STAGE")
	socket := os.Getenv("MUPIBOX_QT_GUEST_E2E_WAYLAND_SOCKET")
	runner := os.Getenv("MUPIBOX_QT_GUEST_E2E_TRUSTED_RUNNER")
	if root == "" || socket == "" || runner == "" {
		t.Skip("opt-in Pi 4 hardware test requires staged QML, Wayland socket and trusted runner")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	return qtGuestLaunchSpec{
		AppID:   "community.tictactoe",
		AppRoot: root, Entry: entry, TrustedRunner: runner,
		WaylandSocket: socket, RenderNode: "/dev/dri/renderD128",
		MaxDuration: 15 * time.Second,
	}
}

// Real Qt process + real authorized Go host bridge, not a Python SDK stub.
// This is a development-only test; it must not activate community runtime
// acceptance or change the existing EGLFS production service.
func TestQtGuestSupervisorRealBrokerOnPi(t *testing.T) {
	spec := qtGuestSupervisorPiSpec(t, "QtBrokerE2E.qml")
	a, manager := sdkTestFixture(t, []string{"controller", "storage", "device-status", "audio"})
	t.Cleanup(a.stopPiano)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.runQtGuestSandbox(ctx, manager, spec); err != nil {
		t.Fatalf("real native guest supervisor E2E failed: %v", err)
	}
	data, err := manager.StorageGet(spec.AppID, "guest-e2e")
	if err != nil || !bytes.Contains(data, []byte("only-this-app")) {
		t.Fatalf("real IPC app storage missing after successful session: %s %v", data, err)
	}
	t.Log("QT_GUEST_SUPERVISOR_REAL_SDK_OK")
}

// Host Back/Exit must work even when QML does not call app.exit. The host
// should not need an API token, QML event handler, or live controller input.
func TestQtGuestSupervisorParentCancelsUnresponsivePi(t *testing.T) {
	spec := qtGuestSupervisorPiSpec(t, "QtGuestIdle.qml")
	a, manager := sdkTestFixture(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.runQtGuestSandbox(ctx, manager, spec) }()
	time.Sleep(1250 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("guest exited before the parent Back action: %v", err)
	default:
	}
	cancel() // simulates trusted parent-owned Back, permissions lock or exit
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("host cancel did not revoke the guest process: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("Qt sandbox did not stop after parent-owned cancellation")
	}
	t.Log("QT_GUEST_SUPERVISOR_PARENT_CANCEL_OK")
}

// A newly disabled app must die without making any further IPC calls.
func TestQtGuestSupervisorRevokesIdlePi(t *testing.T) {
	spec := qtGuestSupervisorPiSpec(t, "QtGuestIdle.qml")
	a, manager := sdkTestFixture(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.runQtGuestSandbox(ctx, manager, spec) }()
	time.Sleep(1200 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("guest exited before permission revocation: %v", err)
	default:
	}
	if err := manager.SetEnabled(spec.AppID, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("app revocation did not terminate the native guest")
		}
	case <-time.After(7 * time.Second):
		t.Fatal("disabled idle Qt app remained in its sandbox")
	}
	t.Log("QT_GUEST_SUPERVISOR_IDLE_REVOKE_OK")
}

// Test exactly the native MuPi Notes adapter's licensed music and generated
// effects over the real Go SDK. The current public installer still rejects
// executable Qt QML, so the test-only *web* fixture receives only the WAV
// assets in a disposable temporary installed-app directory. This is NOT a
// production substitute for the future signed Qt package installer.
func TestQtGuestSupervisorOriginalNotesAudioOnPi(t *testing.T) {
	spec := qtGuestSupervisorPiSpec(t, "QtNotesAudioE2E.qml")
	spec.Volume = 5
	a, manager := sdkTestFixture(t, []string{"controller", "storage", "audio"})
	t.Cleanup(a.stopPiano)
	source := filepath.Join(spec.AppRoot, "assets", "audio")
	destination := filepath.Join(manager.Root, "installed", spec.AppID, "assets", "audio")
	if err := os.MkdirAll(destination, 0755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	copied := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".wav") || !entry.Type().IsRegular() {
			t.Fatalf("invalid staged audio asset: %q", entry.Name())
		}
		raw, err := os.ReadFile(filepath.Join(source, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > 6<<20 {
			t.Fatalf("oversized audio asset: %s", entry.Name())
		}
		if err := os.WriteFile(filepath.Join(destination, entry.Name()), raw, 0444); err != nil {
			t.Fatal(err)
		}
		copied++
	}
	if copied < 12 {
		t.Fatalf("missing original source and synthesizer sounds: %d", copied)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	if err := a.runQtGuestSandbox(ctx, manager, spec); err != nil {
		t.Fatalf("original MuPi Notes audio through sandbox failed: %v", err)
	}
	raw, err := manager.StorageGet(spec.AppID, "notes-audio-e2e")
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Music   int  `json:"music"`
		Sample  int  `json:"sample"`
		Note    int  `json:"note"`
		Stopped int  `json:"stopped"`
		OK      bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("missing audio session report: %s: %v", raw, err)
	}
	if !result.OK || result.Music < 3 || result.Sample < 2 || result.Note < 1 || result.Stopped < 1 {
		t.Fatalf("original app audio E2E did not pass: %+v; trace=%s", result, raw)
	}
	t.Logf("NOTES_AUDIO_REAL_GO_PIPEWIRE_OK: %+v", result)
}
