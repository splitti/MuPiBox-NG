package store

import (
	"path/filepath"
	"testing"
)

// The Audible sync table is created independently of the numbered
// migrations, so a box whose schema is already current still gets it. (A
// schema NEWER than this build is refused since audit E4, see
// TestOpenRefusesNewerSchemaWithoutChangingTheDatabase.)
func TestAudibleCloudTableExistsWhateverTheSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "box.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`DROP TABLE audible_cloud_positions`); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("schema = %d (%v), want current %d", version, err, SchemaVersion)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SetAudibleCloudPosition("B0RELEASE", 1234); err != nil {
		t.Fatalf("table missing after reopening a current schema: %v", err)
	}
	if ms, found, err := db.AudibleCloudPosition("B0RELEASE"); err != nil || !found || ms != 1234 {
		t.Fatalf("cloud position = %d found=%t err=%v", ms, found, err)
	}
}

func TestPendingAudiblePositions(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	save := func(asin string, ms int64, completed bool) {
		if err := db.SaveProgress(Progress{Provider: "audible", MediaID: asin, ContextID: asin, PositionMS: ms, DurationMS: 36_000_000, Completed: completed}); err != nil {
			t.Fatal(err)
		}
	}
	save("SYNCED", 600_000, false)
	save("PENDING", 700_000, false)
	save("UNKNOWN", 800_000, false) // no cloud knowledge: decided by the next sync
	save("SHORT", 3_000, false)     // too short to resume
	save("DONE", 36_000_000, true)
	if err := db.SetAudibleCloudPositions(map[string]int64{"SYNCED": 600_000, "PENDING": 100_000, "SHORT": 0, "DONE": 1}); err != nil {
		t.Fatal(err)
	}
	pending, err := db.PendingAudiblePositions(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ASIN != "PENDING" || pending[0].LocalMS != 700_000 || pending[0].CloudMS != 100_000 {
		t.Fatalf("pending = %+v", pending)
	}
}
