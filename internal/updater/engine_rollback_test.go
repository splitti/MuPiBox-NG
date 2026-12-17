package updater

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// systemdLikeServices mimics what SystemctlServices does to real units:
// "systemctl start" leaves an already running unit alone, "stop" ends it,
// and an expired context makes exec.CommandContext refuse to run at all.
// running records which release's binaries are actually executing.
type systemdLikeServices struct {
	layout        Layout
	database      string
	active        bool
	running       string
	events        []string
	stops, starts int
	failStopAt    int // 1-based call number, 0 = never
	failStartAt   int
	onStart       func(current string)
}

func (s *systemdLikeServices) Stop(ctx context.Context) error {
	s.stops++
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.stops == s.failStopAt {
		return errors.New("simulated stop timeout")
	}
	s.active, s.running = false, ""
	s.events = append(s.events, "stop")
	return nil
}

func (s *systemdLikeServices) Start(ctx context.Context) error {
	s.starts++
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.starts == s.failStartAt {
		return errors.New("simulated start failure")
	}
	if s.active {
		s.events = append(s.events, "start:no-op")
		return nil
	}
	current, _ := s.layout.CurrentVersion()
	db, _ := os.ReadFile(s.database)
	s.active, s.running = true, current
	s.events = append(s.events, "start:"+current+":"+string(db))
	if s.onStart != nil {
		s.onStart(current)
	}
	return nil
}

const (
	rollbackV1 = "0.1.0-alpha.1"
	rollbackV2 = "0.1.0-alpha.2"
)

// newRollbackScenario installs and "boot-confirms" v1, then returns what a
// v2 install needs. The v2 candidate writes to the database once it runs.
func newRollbackScenario(t *testing.T) (*Engine, Layout, *systemdLikeServices, *fakeSystemManager, *Release) {
	t.Helper()
	system := &fakeSystemManager{}
	engine, layout, root := newTestEngine(t, &fakeServices{}, fakeHealth{}, system)
	services := &systemdLikeServices{layout: layout, database: engine.Paths.Database}
	engine.Services = services
	artifactV1, sumV1 := buildArtifact(t, root, rollbackV1, map[string]string{"bin/mupibox": "binary-v1"})
	if err := engine.Install(context.Background(), ChannelAlpha, &Release{Version: rollbackV1, ArtifactURL: "file://" + artifactV1, SHA256: sumV1, Architecture: "arm64"}); err != nil {
		t.Fatalf("v1 setup install: %v", err)
	}
	if err := layout.DeletePendingMarker(); err != nil { // simulate v1's boot confirmation
		t.Fatal(err)
	}
	services.events = nil
	system.rebootCalls = 0
	services.onStart = func(current string) {
		if current == rollbackV2 {
			if err := os.WriteFile(engine.Paths.Database, []byte("candidate-db"), 0644); err != nil {
				t.Error(err)
			}
		}
	}
	artifactV2, sumV2 := buildArtifact(t, root, rollbackV2, map[string]string{"bin/mupibox": "binary-v2"})
	return engine, layout, services, system, &Release{Version: rollbackV2, ArtifactURL: "file://" + artifactV2, SHA256: sumV2, Architecture: "arm64"}
}

func readDB(t *testing.T, engine *Engine) string {
	t.Helper()
	data, err := os.ReadFile(engine.Paths.Database)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A candidate that runs but fails its health check must be stopped before
// the previous release and database come back; otherwise "systemctl start"
// is a no-op and the candidate keeps running on the restored database.
func TestEngineLiveRollbackStopsCandidateBeforeRestoring(t *testing.T) {
	engine, layout, services, system, v2 := newRollbackScenario(t)
	engine.Health = fakeHealth{fail: true}
	if err := engine.Install(context.Background(), ChannelAlpha, v2); err == nil {
		t.Fatal("expected the failing candidate install to return an error")
	}
	want := []string{"stop", "start:" + rollbackV2 + ":original-db", "stop", "start:" + rollbackV1 + ":original-db"}
	if !reflect.DeepEqual(services.events, want) {
		t.Fatalf("service events=%v want %v", services.events, want)
	}
	if services.running != rollbackV1 {
		t.Fatalf("running binaries are from %q, want %q", services.running, rollbackV1)
	}
	if current, _ := layout.CurrentVersion(); current != rollbackV1 {
		t.Fatalf("current=%q want %q", current, rollbackV1)
	}
	if db := readDB(t, engine); db != "original-db" {
		t.Fatalf("database=%q, want the restored backup", db)
	}
	if marker, err := layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("verified live rollback must close the cycle, marker=%+v err=%v", marker, err)
	}
	status, _ := engine.Status.Read()
	if status.State != StateFailed || status.Message != "rolled back to "+rollbackV1 {
		t.Fatalf("status=%+v", status)
	}
	if system.rebootCalls != 0 {
		t.Fatalf("a verified live rollback needs no reboot, got %d", system.rebootCalls)
	}
}

// A health request that never answers used to exhaust the single install
// context; the rollback's systemctl calls then failed immediately and the
// box stayed on the candidate. The rollback now has its own budget.
func TestEngineLiveRollbackGetsFreshBudgetAfterHungHealthCheck(t *testing.T) {
	engine, layout, services, _, v2 := newRollbackScenario(t)
	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer hung.Close()
	defer close(release) // runs first: lets Close return even if a request is stuck
	engine.Health = HTTPHealthChecker{URL: hung.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if err := engine.Install(ctx, ChannelAlpha, v2); err == nil {
		t.Fatal("expected the hung health check to fail the install")
	}
	if ctx.Err() == nil {
		t.Fatal("precondition: the install context should be exhausted")
	}
	if services.running != rollbackV1 {
		t.Fatalf("running binaries are from %q, want %q (events %v)", services.running, rollbackV1, services.events)
	}
	if current, _ := layout.CurrentVersion(); current != rollbackV1 {
		t.Fatalf("current=%q want %q", current, rollbackV1)
	}
	if db := readDB(t, engine); db != "original-db" {
		t.Fatalf("database=%q, want the restored backup", db)
	}
}

func expectRollbackHandedOver(t *testing.T, engine *Engine, layout Layout, system *fakeSystemManager, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("expected an incomplete-rollback error, got %v", err)
	}
	marker, readErr := layout.ReadPendingMarker()
	if readErr != nil || marker == nil {
		t.Fatalf("recovery state must survive a failed live rollback, marker=%+v err=%v", marker, readErr)
	}
	if marker.Phase != PhaseRollbackInProgress || marker.BootAttempts != 0 {
		t.Fatalf("marker must hand the rollback to boot confirmation with a fresh budget, got %+v", marker)
	}
	if system.rebootCalls != 1 {
		t.Fatalf("expected one recovery reboot request, got %d", system.rebootCalls)
	}
	status, _ := engine.Status.Read()
	if status.State != StateFailed || strings.HasPrefix(status.Message, "rolled back") {
		t.Fatalf("status must not claim a completed rollback: %+v", status)
	}
}

// finishRollbackOnBoot runs the next boot's boot confirmation against the
// state the engine left behind.
func finishRollbackOnBoot(t *testing.T, engine *Engine, layout Layout) {
	t.Helper()
	bc := &BootConfirm{
		Layout: layout, Paths: engine.Paths, Services: &fakeServices{}, Health: fakeHealth{fail: true},
		System: &fakeSystemManager{}, Status: engine.Status, RebootRetryDelay: time.Millisecond,
	}
	if err := bc.Run(context.Background()); err != nil {
		t.Fatalf("boot confirmation could not finish the rollback: %v", err)
	}
	if current, _ := layout.CurrentVersion(); current != rollbackV1 {
		t.Fatalf("after boot rollback current=%q want %q", current, rollbackV1)
	}
	if db := readDB(t, engine); db != "original-db" {
		t.Fatalf("after boot rollback database=%q", db)
	}
	if marker, err := layout.ReadPendingMarker(); err != nil || marker != nil {
		t.Fatalf("boot rollback must close the cycle, marker=%+v err=%v", marker, err)
	}
}

func TestEngineLiveRollbackStopFailureHandsOverToBootConfirm(t *testing.T) {
	engine, layout, services, system, v2 := newRollbackScenario(t)
	engine.Health = fakeHealth{fail: true}
	services.failStopAt = services.stops + 2 // candidate install stop succeeds, rollback stop fails
	err := engine.Install(context.Background(), ChannelAlpha, v2)
	expectRollbackHandedOver(t, engine, layout, system, err)
	if current, _ := layout.CurrentVersion(); current != rollbackV2 {
		t.Fatalf("nothing may be swapped under a candidate that could not be stopped, current=%q", current)
	}
	if db := readDB(t, engine); db != "candidate-db" {
		t.Fatalf("database must not be restored under a running candidate, got %q", db)
	}
	finishRollbackOnBoot(t, engine, layout)
}

func TestEngineLiveRollbackStartFailureKeepsRecoveryState(t *testing.T) {
	engine, layout, services, system, v2 := newRollbackScenario(t)
	engine.Health = fakeHealth{fail: true}
	services.failStartAt = services.starts + 2 // candidate starts, previous release does not
	err := engine.Install(context.Background(), ChannelAlpha, v2)
	expectRollbackHandedOver(t, engine, layout, system, err)
	finishRollbackOnBoot(t, engine, layout)
}

func TestEngineLiveRollbackRestoreFailureKeepsRecoveryState(t *testing.T) {
	engine, layout, services, system, v2 := newRollbackScenario(t)
	engine.Health = fakeHealth{fail: true}
	candidateWrites := services.onStart
	services.onStart = func(current string) {
		candidateWrites(current)
		if current != rollbackV2 {
			return
		}
		marker, err := layout.ReadPendingMarker()
		if err != nil || marker == nil {
			t.Errorf("marker missing while the candidate runs: %+v %v", marker, err)
			return
		}
		// Make the database backup unreadable as a file.
		backupDB := filepath.Join(marker.BackupDir, "mupibox.db")
		if err := os.Remove(backupDB); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(backupDB, 0700); err != nil {
			t.Error(err)
		}
	}
	err := engine.Install(context.Background(), ChannelAlpha, v2)
	expectRollbackHandedOver(t, engine, layout, system, err)
}
