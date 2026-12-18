package server

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/store"
)

func openParentalFlushStore(t *testing.T, name string) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func parentalChangeCount(t *testing.T, db *store.Store) int64 {
	t.Helper()
	n, err := db.ChangeCount()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// The monitor flushes every 30 s around the clock, also with parental
// control disabled and in standby. Unchanged state must not cause a write.
func TestParentalRuntimeFlushSkipsUnchangedState(t *testing.T) {
	db := openParentalFlushStore(t, "mupibox.db")
	a := &API{Store: db}
	_ = a.parentalRuntimeSnapshot() // first monitor tick loads the state
	if a.parentalSettings().Enabled {
		t.Fatal("precondition: parental control disabled")
	}
	before := parentalChangeCount(t, db)
	for i := 0; i < 3; i++ {
		a.flushParentalRuntime()
	}
	if after := parentalChangeCount(t, db); after != before {
		t.Fatalf("unchanged runtime state caused %d SQL row writes", after-before)
	}
}

func TestParentalRuntimeFlushPersistsChangesOnce(t *testing.T) {
	db := openParentalFlushStore(t, "mupibox.db")
	a := &API{Store: db}
	day := parentalDayKey(time.Now())
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day] += 30 })
	before := parentalChangeCount(t, db)
	a.flushParentalRuntime()
	if after := parentalChangeCount(t, db); after != before+1 {
		t.Fatalf("a changed state must be written exactly once, got %d writes", after-before)
	}
	loaded, err := db.LoadParentalRuntime()
	if err != nil || loaded.ListeningSeconds[day] != 30 {
		t.Fatalf("persisted listening seconds=%d err=%v", loaded.ListeningSeconds[day], err)
	}
	before = parentalChangeCount(t, db)
	a.flushParentalRuntime()
	if after := parentalChangeCount(t, db); after != before {
		t.Fatalf("second flush without change wrote %d rows", after-before)
	}
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day] += 2 })
	a.flushParentalRuntime()
	if loaded, _ := db.LoadParentalRuntime(); loaded.ListeningSeconds[day] != 32 {
		t.Fatalf("later change lost: %d", loaded.ListeningSeconds[day])
	}
}

// After a failed write the next flush must try again.
func TestParentalRuntimeFlushRetriesAfterWriteError(t *testing.T) {
	broken, err := store.Open(filepath.Join(t.TempDir(), "broken.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: broken}
	day := parentalDayKey(time.Now())
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day] += 60 })
	broken.Close()
	a.flushParentalRuntime() // fails: database closed

	healthy := openParentalFlushStore(t, "healthy.db")
	a.Store = healthy
	a.flushParentalRuntime()
	loaded, err := healthy.LoadParentalRuntime()
	if err != nil || loaded.ListeningSeconds[day] != 60 {
		t.Fatalf("flush did not retry after a write error: seconds=%d err=%v", loaded.ListeningSeconds[day], err)
	}
}

// A backend restart loads the stored state and does not rewrite it.
func TestParentalRuntimeRestartDoesNotRewriteLoadedState(t *testing.T) {
	db := openParentalFlushStore(t, "mupibox.db")
	day := parentalDayKey(time.Now())
	stored := store.NormalizeParentalRuntime(store.ParentalRuntimeState{})
	stored.ListeningSeconds[day] = 900
	if err := db.SaveParentalRuntime(stored); err != nil {
		t.Fatal(err)
	}
	restarted := &API{Store: db}
	if got := restarted.parentalRuntimeSnapshot().ListeningSeconds[day]; got != 900 {
		t.Fatalf("restart lost state: %d", got)
	}
	before := parentalChangeCount(t, db)
	restarted.flushParentalRuntime()
	if after := parentalChangeCount(t, db); after != before {
		t.Fatalf("restart rewrote unchanged state (%d writes)", after-before)
	}
}

// An explicit persisted mutation counts as saved for the periodic flush.
func TestParentalRuntimePersistedMutationIsNotWrittenAgain(t *testing.T) {
	db := openParentalFlushStore(t, "mupibox.db")
	a := &API{Store: db}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true })
	before := parentalChangeCount(t, db)
	a.flushParentalRuntime()
	if after := parentalChangeCount(t, db); after != before {
		t.Fatalf("flush rewrote a state that was just persisted (%d writes)", after-before)
	}
}

// A write that keeps failing (read-only or full card) is retried on every
// flush but logged once, and the recovery is logged once.
func TestParentalRuntimeFlushLogsPersistentFailureOnce(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	broken, err := store.Open(filepath.Join(t.TempDir(), "broken.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: broken}
	day := parentalDayKey(time.Now())
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day] += 60 })
	broken.Close()
	for i := 0; i < 5; i++ {
		a.flushParentalRuntime()
	}
	if n := strings.Count(logs.String(), "cannot persist runtime state"); n != 1 {
		t.Fatalf("persistent write failure logged %d times, want 1:\n%s", n, logs.String())
	}
	a.Store = openParentalFlushStore(t, "healthy.db")
	a.flushParentalRuntime()
	a.flushParentalRuntime()
	if n := strings.Count(logs.String(), "persisted again"); n != 1 {
		t.Fatalf("recovery logged %d times, want 1:\n%s", n, logs.String())
	}
	if loaded, err := a.Store.LoadParentalRuntime(); err != nil || loaded.ListeningSeconds[day] != 60 {
		t.Fatalf("state after recovery: seconds=%d err=%v", loaded.ListeningSeconds[day], err)
	}
}

// A persisted command that succeeds after failed flushes ends the failure
// period too, so a later failure is logged again.
func TestParentalRuntimeFailureLoggedAgainAfterCommandRecovered(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dir := t.TempDir()
	broken, err := store.Open(filepath.Join(dir, "broken.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: broken}
	day := parentalDayKey(time.Now())
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day]++ })
	broken.Close()
	a.flushParentalRuntime() // failure 1, logged
	a.Store = openParentalFlushStore(t, "healthy.db")
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true }) // recovers
	second, err := store.Open(filepath.Join(dir, "second.db"))
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
	a.Store = second
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day]++ })
	a.flushParentalRuntime() // failure 2, must be logged again
	if n := strings.Count(logs.String(), "cannot persist runtime state"); n != 2 {
		t.Fatalf("failures logged %d times, want 2:\n%s", n, logs.String())
	}
	if n := strings.Count(logs.String(), "persisted again"); n != 1 {
		t.Fatalf("recovery logged %d times, want 1:\n%s", n, logs.String())
	}
}

// Usage ticks, persisted commands and the periodic flush run concurrently
// under the runtime mutex; no increment may be lost (run with -race).
func TestParentalRuntimeFlushConcurrentChangesAreNotLost(t *testing.T) {
	db := openParentalFlushStore(t, "mupibox.db")
	a := &API{Store: db}
	day := parentalDayKey(time.Now())
	const workers, perWorker = 8, 50
	var wg sync.WaitGroup
	stop := make(chan struct{})
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		for {
			select {
			case <-stop:
				return
			default:
				a.flushParentalRuntime()
			}
		}
	}()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				persist := w%2 == 0 && i%10 == 0 // a few explicit commands among the ticks
				a.mutateParentalRuntime(persist, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day]++ })
			}
		}(w)
	}
	wg.Wait()
	close(stop)
	<-flushed
	a.flushParentalRuntime()
	loaded, err := db.LoadParentalRuntime()
	if err != nil || loaded.ListeningSeconds[day] != workers*perWorker {
		t.Fatalf("persisted seconds=%d err=%v, want %d", loaded.ListeningSeconds[day], err, workers*perWorker)
	}
	before := parentalChangeCount(t, db)
	a.flushParentalRuntime()
	if after := parentalChangeCount(t, db); after != before {
		t.Fatalf("flush after the final save wrote %d rows", after-before)
	}
}

// A profile switch saves the runtime state itself. Usage counted before the
// switch but not yet flushed is kept, and the flush afterwards writes at
// most once (the switch does not update the flush's comparison key).
func TestParentalRuntimeProfileSwitchKeepsUnflushedUsage(t *testing.T) {
	db := openParentalFlushStore(t, "mupibox.db")
	a := &API{Store: db}
	for _, in := range []parentProfileInput{{Action: "upsert", ID: "one", Name: "Child one"}, {Action: "upsert", ID: "two", Name: "Child two"}} {
		if _, err := a.changeParentProfile(in); err != nil {
			t.Fatal(err)
		}
	}
	day := parentalDayKey(time.Now())
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day] += 120 })
	if _, err := a.changeParentProfile(parentProfileInput{Action: "select", ID: "two"}); err != nil {
		t.Fatal(err)
	}
	before := parentalChangeCount(t, db)
	a.flushParentalRuntime()
	a.flushParentalRuntime()
	if writes := parentalChangeCount(t, db) - before; writes > 1 {
		t.Fatalf("flushes after a profile switch wrote %d rows, want at most 1", writes)
	}
	loaded, err := db.LoadParentalRuntime()
	if err != nil || loaded.ActiveProfile != "two" || loaded.ListeningSeconds[day] != 120 {
		t.Fatalf("after switch: active=%q seconds=%d err=%v", loaded.ActiveProfile, loaded.ListeningSeconds[day], err)
	}
}

// Order of magnitude for the unchanged-state check every 30 s with a full
// state (6 profiles, 40 tiles, a week of day keys). amd64 only, not a Pi.
func BenchmarkParentalRuntimeFlushUnchanged(b *testing.B) {
	db, err := store.Open(filepath.Join(b.TempDir(), "mupibox.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	now := time.Now()
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		for d := 0; d < 7; d++ {
			day := parentalDayKey(now.AddDate(0, 0, -d))
			r.ListeningSeconds[day] = int64(1000 + d)
			r.GameSeconds[day] = int64(200 + d)
			r.DailyExtensionMinutes[day] = d
		}
		for i := 0; i < 40; i++ {
			r.Tiles[fmt.Sprintf("tile-%02d", i)] = store.TileBudget{}
		}
		for i := 0; i < 6; i++ {
			r.Profiles[fmt.Sprintf("profile-%d", i)] = store.ParentalProfile{}
		}
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.flushParentalRuntime()
	}
}
