package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSchemaVersionMatchesMigrations(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var version int
	if err := s.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion {
		t.Fatalf("migrations reach schema %d but SchemaVersion is %d; bump SchemaVersion with every migration", version, SchemaVersion)
	}
}

// Audit E4: an older release must refuse a database written by a newer one
// and leave it byte-for-byte untouched.
func TestOpenRefusesNewerSchemaWithoutChangingTheDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mupibox.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(?, '2027-01-01T00:00:00Z')`, SchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if s, err := Open(path); !errors.Is(err, ErrSchemaTooNew) {
		if s != nil {
			s.Close()
		}
		t.Fatalf("Open on newer schema: err=%v, want ErrSchemaTooNew", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("refused database was modified")
	}
	for _, suffix := range []string{"-journal", "-wal"} {
		if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
			t.Fatalf("refused open left %s behind: %v", suffix, err)
		}
	}
}
