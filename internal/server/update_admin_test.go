package server

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/updater"

	"mupibox/internal/store"
)

func newUpdateTestAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	return &API{Store: db, Version: "0.1.0-dev"}, db
}

func TestUpdateStatusReportsPublicSourceByDefault(t *testing.T) {
	originalStatusPath := updateStatusPath
	updateStatusPath = filepath.Join(t.TempDir(), "status.json")
	t.Cleanup(func() { updateStatusPath = originalStatusPath })

	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/system/update/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["configured"] != true {
		t.Fatalf("expected configured=true on a fresh box, got %v", body)
	}
	if body["channel"] != "auto" {
		t.Fatalf("expected default channel auto, got %v", body["channel"])
	}
	if body["manifest_source"] != "https://releases.mupibox.de/manifest.json" {
		t.Fatalf("unexpected default manifest source: %v", body["manifest_source"])
	}
	if body["current_version"] != "0.1.0-dev" {
		t.Fatalf("expected runtime version to be exposed explicitly, got %v", body["current_version"])
	}
}

func TestUpdateChannelSetsAndValidates(t *testing.T) {
	api, db := newUpdateTestAPI(t)
	handler := api.Handler()
	// An unsigned file:// source needs an Admin password since the
	// 2026-10-08 security check; see TestUnsignedManifestSourceNeedsAdminPassword.
	session := adminSessionForTest(t, handler)

	body := strings.NewReader(`{"channel":"alpha","manifest_source":"file:///tmp/manifest.json","confirm_custom_source":true}`)
	req := httptest.NewRequest(http.MethodPost, "/api/admin/system/update/channel", body)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings: %v ok=%v", err, ok)
	}
	if settings.Update.ManifestSource != "file:///tmp/manifest.json" {
		t.Fatalf("expected manifest source to be saved, got %q", settings.Update.ManifestSource)
	}

	badBody := strings.NewReader(`{"channel":"nightly","manifest_source":""}`)
	badReq := httptest.NewRequest(http.MethodPost, "/api/admin/system/update/channel", badBody)
	badReq.Header.Set("Content-Type", "application/json")
	badReq.AddCookie(session)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, badReq)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("expected an invalid channel to be rejected, got status=%d body=%s", rec2.Code, rec2.Body.String())
	}
}

func TestUpdateChannelBlankManifestRestoresPublicDefault(t *testing.T) {
	api, db := newUpdateTestAPI(t)
	handler := api.Handler()
	body := strings.NewReader(`{"channel":"stable","manifest_source":""}`)
	req := httptest.NewRequest(http.MethodPost, "/api/admin/system/update/channel", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings: %v ok=%v", err, ok)
	}
	if settings.Update.Channel != "stable" || settings.Update.ManifestSource != "https://releases.mupibox.de/manifest.json" {
		t.Fatalf("unexpected normalized update settings: %#v", settings.Update)
	}
}

func TestUpdateCheckAgainstLocalManifest(t *testing.T) {
	api, db := newUpdateTestAPI(t)
	dir := t.TempDir()

	// Build a real artifact so the manifest's sha256 is meaningful, even
	// though /check never downloads it -- keeps the fixture realistic.
	artifactPath := filepath.Join(dir, "artifact.tar.gz")
	f, err := os.Create(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "bin/mupibox", Typeflag: tar.TypeReg, Size: 4, Mode: 0644})
	_, _ = tw.Write([]byte("test"))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	data, _ := os.ReadFile(artifactPath)
	sum := sha256.Sum256(data)

	manifestPath := filepath.Join(dir, "manifest.json")
	manifest := map[string]any{
		"schema": 1,
		"channels": map[string]any{
			"alpha": map[string]any{
				"version": "0.1.0-alpha.9", "artifact_url": "file://" + artifactPath,
				"sha256": hex.EncodeToString(sum[:]), "architecture": "arm64",
			},
		},
	}
	manifestData, _ := json.Marshal(manifest)
	if err := os.WriteFile(manifestPath, manifestData, 0644); err != nil {
		t.Fatal(err)
	}

	settings, _, _ := db.LoadBoxSettings()
	settings.Update.Channel = "alpha"
	settings.Update.ManifestSource = "file://" + manifestPath
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	handler := api.Handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/admin/system/update/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["update_available"] != true {
		t.Fatalf("expected an update to be available, got %v", body)
	}
	release, _ := body["release"].(map[string]any)
	if release["version"] != "0.1.0-alpha.9" {
		t.Fatalf("expected release version 0.1.0-alpha.9, got %v", release)
	}
}

func TestUpdateHistoryAgainstLocalSource(t *testing.T) {
	api, db := newUpdateTestAPI(t)
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifestPath, []byte(`{"schema":1,"channels":{}}`), 0644); err != nil {
		t.Fatal(err)
	}
	history := `{
	  "schema": 1,
	  "releases": [{
	    "version": "0.1.0-alpha.3",
	    "channel": "alpha",
	    "published_at": "2026-09-25T03:00:00Z",
	    "notes": "- Neue Update-Historie",
	    "artifact_url": "file:///tmp/a.tar.gz",
	    "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	    "architecture": "arm64"
	  }]
	}`
	if err := os.WriteFile(filepath.Join(dir, "history.json"), []byte(history), 0644); err != nil {
		t.Fatal(err)
	}
	settings, _, _ := db.LoadBoxSettings()
	settings.Update.ManifestSource = "file://" + manifestPath
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/system/update/history", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		History struct {
			Releases []struct {
				Version string `json:"version"`
				Notes   string `json:"notes"`
			} `json:"releases"`
		} `json:"history"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.History.Releases) != 1 || body.History.Releases[0].Version != "0.1.0-alpha.3" {
		t.Fatalf("unexpected history response: %#v", body)
	}
}

func TestUpdateHistoryIsEmptyBeforeFirstRelease(t *testing.T) {
	api, db := newUpdateTestAPI(t)
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifestPath, []byte(`{"schema":1,"channels":{"stable":null,"alpha":null,"development":null}}`), 0644); err != nil {
		t.Fatal(err)
	}
	settings, _, _ := db.LoadBoxSettings()
	settings.Update.ManifestSource = "file://" + manifestPath
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/system/update/history", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		History struct {
			Schema   int   `json:"schema"`
			Releases []any `json:"releases"`
		} `json:"history"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.History.Schema != 1 || len(body.History.Releases) != 0 {
		t.Fatalf("expected empty pre-release history, got %#v", body.History)
	}
}

// On an unprotected first-run box any LAN client may use /api/admin/*. It
// must not be able to point the root updater at its own unsigned manifest,
// neither by saving the source nor by installing one stored via restore.
func TestUnsignedManifestSourceNeedsAdminPassword(t *testing.T) {
	api, db := newUpdateTestAPI(t)
	handler := api.Handler()
	const official = "https://releases.mupibox.de/manifest.json"

	for _, source := range []string{"https://attacker.example/manifest.json", "file:///srv/mupibox/manifest.json", "https://releases.mupibox.de.attacker.example/manifest.json"} {
		w := ttsRequest(t, handler, http.MethodPost, "/api/admin/system/update/channel", `{"channel":"test","manifest_source":"`+source+`"}`)
		if w.Code != http.StatusConflict {
			t.Fatalf("unprotected box saved unsigned source %q: status=%d body=%s", source, w.Code, w.Body.String())
		}
	}
	if settings, _, _ := db.LoadBoxSettings(); settings.Update.ManifestSource != official {
		t.Fatalf("refused source was stored anyway: %q", settings.Update.ManifestSource)
	}
	if w := ttsRequest(t, handler, http.MethodPost, "/api/admin/system/update/channel", `{"channel":"test","manifest_source":"`+official+`"}`); w.Code != http.StatusOK {
		t.Fatalf("official source must stay selectable without a password: status=%d body=%s", w.Code, w.Body.String())
	}

	// The install gate runs before the system agent is contacted: 409 here,
	// while an allowed request reaches the missing agent and gets 503.
	install := func(cookies ...*http.Cookie) int {
		return ttsRequest(t, handler, http.MethodPost, "/api/admin/system/update/install", `{"version":"0.1.0-test.8"}`, cookies...).Code
	}
	if code := install(); code != http.StatusServiceUnavailable {
		t.Fatalf("official source install on unprotected box: status=%d, want 503 from missing agent", code)
	}
	settings, _, _ := db.LoadBoxSettings()
	settings.Update.ManifestSource = "file:///srv/mupibox/manifest.json"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if code := install(); code != http.StatusConflict {
		t.Fatalf("unprotected box installed from restored unsigned source: status=%d", code)
	}

	session := adminSessionForTest(t, handler)
	if code := install(session); code != http.StatusServiceUnavailable {
		t.Fatalf("authenticated admin must keep the developer source: status=%d, want 503 from missing agent", code)
	}
}

func TestUpdateInstallRequiresSystemAgent(t *testing.T) {
	api, _ := newUpdateTestAPI(t)
	handler := api.Handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/admin/system/update/install", strings.NewReader(`{}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without a system agent, got status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// A status file left by a crash or by an old test release must not keep
// showing "activating release" indefinitely. Real recent updates, including
// long-running ones still within systemd's deadline, remain untouched.
func TestUpdateStatusRejectsStaleRunningRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	progress := 53
	status := updater.Status{
		State: updater.StateRunning, Stage: updater.StageInstalling,
		TargetVersion: "phase49-test", Progress: &progress,
	}
	if err := updater.NewStatusStore(path).Write(status); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-3 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	stale := staleUpdateStatus(status, path, now)
	if stale.State != updater.StateFailed || stale.Stage != updater.StageFailed ||
		stale.Progress != nil || stale.Error == "" {
		t.Fatalf("old running status must become interrupted, got %+v", stale)
	}
	// We do not overwrite the source status on disk: no update is terminated
	// and both the real updater and history may still inspect the JSON.
	original, err := updater.NewStatusStore(path).Read()
	if err != nil || original.State != updater.StateRunning {
		t.Fatalf("status file should remain unchanged: %+v, %v", original, err)
	}
	newTime := now.Add(-20 * time.Minute)
	if err := os.Chtimes(path, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	recent := staleUpdateStatus(status, path, now)
	if recent.State != updater.StateRunning || recent.Progress == nil || *recent.Progress != 53 {
		t.Fatalf("recent live update must remain running, got %+v", recent)
	}
	completed := status
	completed.State = updater.StateDone
	if got := staleUpdateStatus(completed, path, now.Add(24*time.Hour)); got.State != updater.StateDone {
		t.Fatalf("completed release history must be preserved, got %+v", got)
	}
}

// Check the real Admin response, not only the helper. A stale fixture is
// especially dangerous after a deployment because clients poll on every
// entry into the Maintenance overview.
func TestUpdateStatusEndpointNeverReturnsOldRunningFixture(t *testing.T) {
	oldPath := updateStatusPath
	updateStatusPath = filepath.Join(t.TempDir(), "status.json")
	t.Cleanup(func() { updateStatusPath = oldPath })
	status := updater.Status{State: updater.StateRunning, Stage: updater.StageInstalling,
		TargetVersion: "phase49-test"}
	if err := updater.NewStatusStore(updateStatusPath).Write(status); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-5 * time.Hour)
	if err := os.Chtimes(updateStatusPath, old, old); err != nil {
		t.Fatal(err)
	}
	api, _ := newUpdateTestAPI(t)
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/system/update/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected status HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Status updater.Status `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Status.State != updater.StateFailed || response.Status.Error == "" {
		t.Fatalf("stale test release must not be reported as actively installing: %+v", response.Status)
	}
}

// FINDING-012: a custom update source needs authentication (Admin password),
// a visible warning and a deliberate confirmation; an already configured one
// keeps working, and the generic settings save cannot change the source.
func TestCustomUpdateSourceNeedsExplicitConfirmation(t *testing.T) {
	api, db := newUpdateTestAPI(t)
	handler := api.Handler()
	session := adminSessionForTest(t, handler)
	const custom = "https://mirror.example/manifest.json"

	w := ttsRequest(t, handler, http.MethodPost, "/api/admin/system/update/channel", `{"channel":"alpha","manifest_source":"`+custom+`"}`, session)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "custom_source_confirmation_required") {
		t.Fatalf("unconfirmed custom source: status=%d body=%s", w.Code, w.Body.String())
	}
	if settings, _, _ := db.LoadBoxSettings(); settings.Update.ManifestSource == custom {
		t.Fatal("unconfirmed custom source was stored")
	}
	if w = ttsRequest(t, handler, http.MethodPost, "/api/admin/system/update/channel", `{"channel":"alpha","manifest_source":"`+custom+`","confirm_custom_source":true}`, session); w.Code != http.StatusOK {
		t.Fatalf("confirmed custom source: status=%d body=%s", w.Code, w.Body.String())
	}
	status := ttsRequest(t, handler, http.MethodGet, "/api/admin/system/update/status", "", session)
	if !strings.Contains(status.Body.String(), `"official_source":false`) {
		t.Fatalf("status must flag the custom source for the warning: %s", status.Body.String())
	}
	// Changing only the channel keeps the configured source without asking again.
	if w = ttsRequest(t, handler, http.MethodPost, "/api/admin/system/update/channel", `{"channel":"stable","manifest_source":"`+custom+`"}`, session); w.Code != http.StatusOK {
		t.Fatalf("channel change with the configured source: status=%d body=%s", w.Code, w.Body.String())
	}
	// The generic settings save cannot swap the source behind the confirmation.
	get := ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "", session)
	var settings map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	settings["update"] = map[string]any{"channel": "alpha", "manifest_source": "https://attacker.example/manifest.json"}
	raw, _ := json.Marshal(settings)
	if w = ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(raw), session); w.Code != http.StatusOK {
		t.Fatalf("settings save: status=%d body=%s", w.Code, w.Body.String())
	}
	if stored, _, _ := db.LoadBoxSettings(); stored.Update.ManifestSource != custom {
		t.Fatalf("settings save changed the update source to %q", stored.Update.ManifestSource)
	}
}
