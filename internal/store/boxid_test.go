package store

import (
	"path/filepath"
	"regexp"
	"sync"
	"testing"
)

var uuidV4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestGetOrCreateBoxIDGeneratesAValidUUIDv4(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, err := s.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if !uuidV4Pattern.MatchString(id) {
		t.Fatalf("expected a valid UUID v4, got %q", id)
	}
}

func TestGetOrCreateBoxIDIsStableAcrossCalls(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first, err := s.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("expected the same box id on every call, got %q then %q", first, second)
	}
}

// TestGetOrCreateBoxIDRejectsCorruptStoredValue covers a hand-edited or
// corrupted settings row: a stored value that is not a valid UUID v4 must
// be reported as an error, never silently handed out as a real box id and
// never silently overwritten with a freshly generated one (which would
// erase the only evidence of what went wrong).
func TestGetOrCreateBoxIDRejectsCorruptStoredValue(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('box.id','not-a-uuid','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetOrCreateBoxID(); err == nil {
		t.Fatal("expected an error for a non-UUID stored box id")
	}

	var stored string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key='box.id'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "not-a-uuid" {
		t.Fatalf("expected the corrupt value to be left untouched, got %q", stored)
	}
}

// TestGetOrCreateBoxIDPersistsAcrossReopen covers the actual restart case
// (an in-memory db can't, since ":memory:" databases don't survive
// Close/reopen): a file-backed store must return the same id after being
// closed and reopened, proving the id is durable and not, say, cached
// only in a process-lifetime field.
func TestGetOrCreateBoxIDPersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mupibox.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	second, err := s2.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("expected the box id to survive a close/reopen, got %q then %q", first, second)
	}
}

// TestGetOrCreateBoxIDConcurrentCallsAgreeOnOneID covers the ON CONFLICT
// DO NOTHING race: multiple goroutines racing to create the id for the
// first time must all end up agreeing on exactly one value.
func TestGetOrCreateBoxIDConcurrentCallsAgreeOnOneID(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	const n = 10
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ids[i], errs[i] = s.GetOrCreateBoxID()
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	for i := 1; i < n; i++ {
		if ids[i] != ids[0] {
			t.Fatalf("expected every concurrent call to agree on one id, got %q and %q", ids[0], ids[i])
		}
	}
}
