package server

import (
	"path/filepath"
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
