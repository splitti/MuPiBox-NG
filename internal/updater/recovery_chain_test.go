package updater

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// reloadUntilRunEnds models a boot-confirm run that systemd ends in the
// middle of the rollback: daemon-reload only returns when the run's
// context expires.
type reloadUntilRunEnds struct{ *fakeSystemManager }

func (r reloadUntilRunEnds) DaemonReload(ctx context.Context) error {
	r.daemonReloadCalls++
	<-ctx.Done()
	return ctx.Err()
}

// The update recovery fixes in one chain: a candidate whose health endpoint
// accepts connections but never answers, a live rollback whose stop fails,
// a first boot whose rollback is cut off by the run deadline, and a second
// boot that completes the rollback. No step may lose the recovery state or
// report a finished rollback early.
func TestUpdateRecoveryChainFinishesOnLaterBoot(t *testing.T) {
	engine, layout, services, system, v2 := newRollbackScenario(t)
	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer hung.Close()
	defer close(release) // runs first: lets Close return even if a request is stuck
	engine.Health = HTTPHealthChecker{URL: hung.URL, Timeout: 50 * time.Millisecond}
	services.failStopFrom = services.stops + 2 // the candidate install stop succeeds, every rollback stop fails

	start := time.Now()
	err := engine.Install(context.Background(), ChannelAlpha, v2)
	expectRollbackHandedOver(t, engine, layout, system, err)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("hung health requests were not bounded: install took %s", elapsed)
	}
	if current, _ := layout.CurrentVersion(); current != rollbackV2 {
		t.Fatalf("live rollback stopped before switching, current=%q", current)
	}

	// First boot: the rollback switches back but the run reaches its
	// deadline during the runtime sync, before the database is restored.
	firstBoot := &fakeSystemManager{}
	bc := &BootConfirm{
		Layout: layout, Paths: engine.Paths, Services: &fakeServices{}, Health: fakeHealth{fail: true},
		System: reloadUntilRunEnds{firstBoot}, Status: engine.Status, RebootRetryDelay: time.Millisecond,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	err = bc.Run(ctx)
	cancel()
	if err == nil {
		t.Fatal("a rollback cut off by the run deadline must not report success")
	}
	marker, readErr := layout.ReadPendingMarker()
	if readErr != nil || marker == nil || marker.Phase != PhaseRollbackInProgress || marker.BootAttempts != 1 {
		t.Fatalf("interrupted boot rollback must keep its state and count the attempt, marker=%+v err=%v", marker, readErr)
	}
	if db := readDB(t, engine); db != "candidate-db" {
		t.Fatalf("precondition: the database is not restored yet, got %q", db)
	}
	// The services are stopped by now. Waiting for someone to power-cycle
	// the box would leave it without its backend; the next boot repeats the
	// rollback from the top (bounded by maxRollbackBootAttempts).
	if firstBoot.rebootCalls != 1 {
		t.Fatalf("an interrupted rollback must request the reboot for its next attempt, got %d", firstBoot.rebootCalls)
	}
	if result := readLastBootConfirm(t, layout); result.Result != "rollback_retry_scheduled" || result.RebootStatus != "ok" {
		t.Fatalf("last boot-confirm result=%+v", result)
	}

	// Second boot: the rollback runs again from the top and completes.
	finishRollbackOnBoot(t, engine, layout)
}
