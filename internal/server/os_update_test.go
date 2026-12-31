package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

// osUpdateBox plays the system agent and the two workers.
type osUpdateBox struct {
	mu      sync.Mutex
	calls   []string
	fail    map[string]string // "action mode": error of the worker
	silent  string            // this worker never reports
	plan    osPackagePreview
	version string // DietPi after its installation
}

func (b *osUpdateBox) seen() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

func (b *osUpdateBox) work(t *testing.T, action, mode string) {
	write := func(dir, name string, value any) {
		raw, _ := json.Marshal(value)
		temporary := filepath.Join(dir, name+".tmp")
		if err := os.WriteFile(temporary, raw, 0o600); err != nil {
			t.Error(err)
		}
		if err := os.Rename(temporary, filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
	call := action + " " + mode
	b.mu.Lock()
	b.calls = append(b.calls, call)
	problem, silent := b.fail[call], b.silent == call
	b.mu.Unlock()
	if silent {
		return
	}
	now := time.Now().Unix()
	state := "completed"
	if problem != "" {
		state = "failed"
	}
	if action == "dietpi-update" {
		write(dietPiUpdateStateDirectory, "status.json", dietPiUpdateJob{Mode: mode, State: "running", UpdatedAt: now})
		if mode == "install" && problem == "" {
			part := strings.Split(b.version, ".")
			_ = os.WriteFile(dietPiVersionPath, []byte("G_DIETPI_VERSION_CORE="+part[0]+"\nG_DIETPI_VERSION_SUB="+part[1]+"\nG_DIETPI_VERSION_RC="+part[2]+"\n"), 0o600)
		}
		write(dietPiUpdateStateDirectory, "status.json", dietPiUpdateJob{Mode: mode, State: state, UpdatedAt: now, Error: problem})
		return
	}
	if mode == "check" && problem == "" {
		state = "ready"
		plan := b.plan
		plan.CheckedAt = now
		write(osPackageStateDirectory, "preview.json", plan)
	}
	write(osPackageStateDirectory, "status.json", osPackageJob{Mode: mode, State: state, UpdatedAt: now, Changed: 7, RebootRecommended: true, Error: problem})
}

func newOSUpdateBox(t *testing.T, plan osPackagePreview) (*API, *osUpdateBox) {
	t.Helper()
	dir := dietPiTestPaths(t) // 10.7.2 installed, 10.8.2 available
	oldState, oldStatus, oldPending := osPackageStateDirectory, updateStatusPath, releasePendingPath
	osPackageStateDirectory, updateStatusPath, releasePendingPath = filepath.Join(dir, "apt"), filepath.Join(dir, "release.json"), filepath.Join(dir, "pending.json")
	t.Cleanup(func() {
		osPackageStateDirectory, updateStatusPath, releasePendingPath = oldState, oldStatus, oldPending
	})
	if err := os.MkdirAll(osPackageStateDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	box := &osUpdateBox{plan: plan, version: "10.8.2", fail: map[string]string{}}
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			var input struct{ Action, Target string }
			_ = json.NewDecoder(connection).Decode(&input)
			box.work(t, input.Action, input.Target)
			_, _ = connection.Write([]byte(`{"ok":true}` + "\n"))
			connection.Close()
		}
	}()
	a := &API{Connectivity: &connectivity.Manager{AgentSocket: socket}}
	a.osUpdate.poll, a.osUpdate.startLimit = 2*time.Millisecond, 50*time.Millisecond
	a.osUpdate.workerActive = func(context.Context) bool { return false }
	return a, box
}

func runOSUpdateForTest(t *testing.T, a *API) osUpdateJob {
	t.Helper()
	if !a.osUpdate.start() {
		t.Fatal("already running")
	}
	a.runOSUpdate(t.Context())
	return *a.osUpdate.snapshot()
}

func TestOneButtonUpdatesDietPiAndAllPackages(t *testing.T) {
	a, box := newOSUpdateBox(t, osPackagePreview{Upgrade: osPackagePlan{Count: 5}, FullUpgrade: osPackagePlan{Count: 7}})
	job := runOSUpdateForTest(t, a)
	want := []string{"dietpi-update check", "dietpi-update install", "os-package-update check", "os-package-update full-upgrade"}
	if got := box.seen(); !slices.Equal(got, want) {
		t.Fatalf("steps %v", got)
	}
	if job.State != osUpdateDone || job.DietPi != "10.8.2" || job.Packages != 7 || !job.Reboot || job.HeldBack || job.Error != "" {
		t.Fatalf("%+v", job)
	}
}

func TestSystemUpdateNeverRemovesPackages(t *testing.T) {
	removal := osPackagePlan{Count: 7, RemoveCount: 1}
	for name, c := range map[string]struct {
		upgrade osPackagePlan
		last    string
	}{
		"smaller update": {osPackagePlan{Count: 5}, "os-package-update upgrade"},
		"nothing left":   {osPackagePlan{}, "os-package-update check"},
		"both remove":    {removal, "os-package-update check"},
	} {
		t.Run(name, func(t *testing.T) {
			a, box := newOSUpdateBox(t, osPackagePreview{Upgrade: c.upgrade, FullUpgrade: removal})
			job := runOSUpdateForTest(t, a)
			if calls := box.seen(); calls[len(calls)-1] != c.last || !job.HeldBack || job.State != osUpdateDone {
				t.Fatalf("%v %+v", calls, job)
			}
		})
	}
}

func TestSystemUpdateFailures(t *testing.T) {
	plan := osPackagePreview{Upgrade: osPackagePlan{Count: 1}, FullUpgrade: osPackagePlan{Count: 1}}
	for name, c := range map[string]struct {
		fail, silent string
		state, step  string
		calls        int
		unchecked    bool
	}{
		"DietPi server away":    {fail: "dietpi-update check", state: osUpdateDone, step: "packages-install", calls: 3, unchecked: true},
		"DietPi install fails":  {fail: "dietpi-update install", state: osUpdateFailed, step: "dietpi-install", calls: 2},
		"no package lists":      {fail: "os-package-update check", state: osUpdateFailed, step: "packages-check", calls: 3},
		"worker never reported": {silent: "os-package-update full-upgrade", state: osUpdateFailed, step: "packages-install", calls: 4},
	} {
		t.Run(name, func(t *testing.T) {
			a, box := newOSUpdateBox(t, plan)
			box.silent = c.silent
			if c.fail != "" {
				box.fail[c.fail] = "no network"
			}
			job := runOSUpdateForTest(t, a)
			if job.State != c.state || job.Step != c.step || len(box.seen()) != c.calls || job.DietPiUnchecked != c.unchecked || (job.Error == "") != (c.state == osUpdateDone) {
				t.Fatalf("%v %+v", box.seen(), job)
			}
		})
	}
}

// The result of last week must not count as the answer of this run.
func TestSystemUpdateIgnoresAnOldResult(t *testing.T) {
	a, box := newOSUpdateBox(t, osPackagePreview{})
	box.silent = "os-package-update check"
	raw, _ := json.Marshal(osPackageJob{Mode: "check", State: "ready", UpdatedAt: time.Now().Add(-time.Hour).Unix()})
	if err := os.WriteFile(filepath.Join(osPackageStateDirectory, "status.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if job := runOSUpdateForTest(t, a); job.State != osUpdateFailed || job.Step != "packages-check" {
		t.Fatalf("%+v", job)
	}
}

func TestSystemUpdateExcludesOtherUpdatesAndAutomaticShutdown(t *testing.T) {
	a, box := newOSUpdateBox(t, osPackagePreview{})
	if a.updateInProgress() {
		t.Fatal("nothing is running")
	}
	raw, _ := json.Marshal(osPackageJob{Mode: "upgrade", State: "running", UpdatedAt: time.Now().Unix()})
	path := filepath.Join(osPackageStateDirectory, "status.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	start := func() int {
		recorder := httptest.NewRecorder()
		a.osUpdateStart(recorder, httptest.NewRequest(http.MethodPost, "/api/admin/system/os-update", nil))
		return recorder.Code
	}
	if !a.updateInProgress() {
		t.Fatal("a package update keeps the box on")
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "box.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a.Store = db
	if code := start(); code != http.StatusConflict || len(box.seen()) != 0 {
		t.Fatalf("without an admin password: %d", code)
	}
	if err := db.SaveAdminPasswordHash("hash"); err != nil {
		t.Fatal(err)
	}
	if code := start(); code != http.StatusConflict {
		t.Fatalf("second package update: %d", code)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if code := start(); code != http.StatusAccepted {
		t.Fatalf("start: %d", code)
	}
	a.backgroundWG.Wait()
	if job := a.osUpdate.snapshot(); job.State != osUpdateDone {
		t.Fatalf("%+v", job)
	}
	a.osUpdate.start()
	if code := start(); code != http.StatusConflict || !a.updateInProgress() {
		t.Fatalf("second button press: %d", code)
	}
	if recorder := httptest.NewRecorder(); a.pluginUpdatesIdle(recorder) || recorder.Code != http.StatusConflict {
		t.Fatal("a release must not start between two steps")
	}
}

func TestTheLocalDisplayAsksToWaitDuringUpdates(t *testing.T) {
	a := &API{}
	h := a.Handler()
	shown := func(address string) string {
		request := httptest.NewRequest(http.MethodGet, "/api/ui-state", nil)
		request.RemoteAddr, request.Host = address, "127.0.0.1:8090"
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, request)
		var state uiStateResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		return state.Updating
	}
	const box, phone = "127.0.0.1:4000", "192.0.2.7:4000"
	if got := shown(box); got != "" {
		t.Fatalf("nothing is running: %q", got)
	}
	a.pluginUpdates.start([]pluginUpdateItem{{ID: "official.example", State: updateItemWaiting}})
	if got := shown(box); got != "apps" {
		t.Fatalf("apps: %q", got)
	}
	a.osUpdate.start()
	if got := shown(box); got != "system" || shown(phone) != "" {
		t.Fatalf("system: %q, network: %q", got, shown(phone))
	}
	a.osUpdate.change(func(job *osUpdateJob) { job.State = osUpdateDone })
	a.pluginUpdates.job.State = updateFinished
	if got := shown(box); got != "" {
		t.Fatalf("finished: %q", got)
	}
}
