package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A migration that adds a table must decide whether a backup restore brings
// it back (restoreTables) or keeps the running box's rows (restoreSkippedTables).
func TestRestoreClassifiesEveryTable(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	known := map[string]bool{}
	for _, table := range restoreTables {
		known[table.name] = true
	}
	for name := range restoreSkippedTables {
		if known[name] {
			t.Errorf("table %s is both restored and skipped", name)
		}
		known[name] = true
	}
	rows, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	present := map[string]bool{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		present[name] = true
		if !known[name] {
			t.Errorf("table %s is neither in restoreTables nor in restoreSkippedTables", name)
		}
	}
	for name := range known {
		if !present[name] {
			t.Errorf("restore classification lists %s, which the schema no longer has", name)
		}
	}
}

type columnInfo struct {
	name, kind   string
	defaultValue sql.NullString
}

func columnsOf(t *testing.T, db *sql.DB, table string) []columnInfo {
	t.Helper()
	rows, err := db.Query(`PRAGMA table_info(` + quoteIdentifier(table) + `)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []columnInfo
	for rows.Next() {
		var cid, notNull, pk int
		var c columnInfo
		if err = rows.Scan(&cid, &c.name, &c.kind, &notNull, &c.defaultValue, &pk); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func dumpTable(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM ` + quoteIdentifier(table))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, _ := rows.Columns()
	var out []string
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err = rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		var parts []string
		for i, value := range values {
			if b, ok := value.([]byte); ok {
				value = string(b)
			}
			parts = append(parts, fmt.Sprintf("%s=%v", columns[i], value))
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out
}

// Every column a restored table has -- including ones later migrations add
// -- must survive Snapshot + RestoreSnapshot. Each column with a default is
// moved off that default first, so a restore that silently drops a column
// (as it did for display_mode, offline_cache_mode and the progress titles)
// turns the row back to the default and fails the comparison.
func TestRestoreSnapshotKeepsEveryColumn(t *testing.T) {
	dir := t.TempDir()
	live, err := Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	now := "2026-10-09T05:00:00Z"
	for _, statement := range []string{
		`INSERT INTO settings(key,value,updated_at) VALUES('restore.test','{"a":1}','` + now + `')`,
		`INSERT INTO navigation_nodes(id,parent_id,node_type,sort_order) VALUES('cat',NULL,'category',1)`,
		`INSERT INTO navigation_nodes(id,parent_id,node_type,sort_order) VALUES('row','cat','row',2)`,
		`INSERT INTO navigation_labels(node_id,language,label) VALUES('row','de','Reihe')`,
		`INSERT INTO playback_progress(provider,media_id,position_ms,duration_ms,updated_at) VALUES('local','story',1000,2000,'` + now + `')`,
		`INSERT INTO media_favorites(media_key,item_json,added_at) VALUES('spotify|album|spotify:album:a1','{"title":"Mein Album"}','` + now + `')`,
		`INSERT INTO spotify_content_items(id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,created_at) VALUES('sp','row','album','a1','spotify:album:a1','Album','Album','` + now + `')`,
		`INSERT INTO radio_stations(id,row_id,name,display_name,stream_url,created_at) VALUES('radio','row','Sender','Sender','https://example.invalid/s','` + now + `')`,
		`INSERT INTO external_content_items(id,row_id,provider,media_type,provider_id,provider_uri,name,created_at) VALUES('ext','row','jellyfin','album','e1','jellyfin:album:e1','Album','` + now + `')`,
		`INSERT INTO rfid_bindings(id,reader_id,tag_uid,target_type,target_id,created_at,updated_at) VALUES('card','reader','04AABB','navigation-row','row','` + now + `','` + now + `')`,
	} {
		if _, err = live.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	for _, table := range restoreTables {
		for _, column := range columnsOf(t, live.db, table.name) {
			if !column.defaultValue.Valid {
				continue
			}
			candidates := []any{"vertical", "alpha_desc", "added_desc", "1", "restored-" + column.name}
			if strings.EqualFold(column.kind, "INTEGER") {
				candidates = []any{1, 0, 7}
			}
			changed := false
			for _, candidate := range candidates {
				if fmt.Sprint(candidate) == strings.Trim(column.defaultValue.String, "'") {
					continue
				}
				if _, err = live.db.Exec(`UPDATE `+quoteIdentifier(table.name)+` SET `+quoteIdentifier(column.name)+` = ?`, candidate); err == nil {
					changed = true
					break
				}
			}
			if !changed {
				t.Fatalf("could not move %s.%s off its default", table.name, column.name)
			}
		}
	}

	snapshot := filepath.Join(dir, "snapshot.db")
	if err = live.Snapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	target, err := Open(filepath.Join(dir, "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err = target.RestoreSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	for _, table := range restoreTables {
		want, got := dumpTable(t, live.db, table.name), dumpTable(t, target.db, table.name)
		if strings.Join(want, "\n") != strings.Join(got, "\n") {
			t.Errorf("%s not restored exactly:\nwant %q\ngot  %q", table.name, want, got)
		}
	}
}

// A backup may contain the source device's Home Assistant identity. Restoring
// its data must never make the target box impersonate that source box.
func TestRestoreSnapshotDoesNotCopyBoxID(t *testing.T) {
	dir := t.TempDir()
	source, err := Open(filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	sourceID, err := source.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('restore.sample','imported','2026-11-07T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(dir, "snapshot.db")
	if err := source.Snapshot(snapshot); err != nil {
		t.Fatal(err)
	}

	// A running target retains its own identity, but imports normal settings.
	target, err := Open(filepath.Join(dir, "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	targetID, err := target.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if targetID == sourceID {
		t.Fatal("source and target unexpectedly share an initially generated ID")
	}
	if err := target.RestoreSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	gotID, err := target.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if gotID != targetID {
		t.Fatalf("restore replaced target box ID: want %s, got %s", targetID, gotID)
	}
	var value string
	if err := target.db.QueryRow(`SELECT value FROM settings WHERE key='restore.sample'`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "imported" {
		t.Fatalf("normal setting not restored: %q", value)
	}

	// A target that has never generated an ID must not inherit the backup's
	// ID either. Its first identity request generates a new, stable UUID.
	fresh, err := Open(filepath.Join(dir, "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if err := fresh.RestoreSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	freshID, err := fresh.GetOrCreateBoxID()
	if err != nil {
		t.Fatal(err)
	}
	if freshID == sourceID {
		t.Fatal("fresh target inherited source box ID after restore")
	}
	again, err := fresh.GetOrCreateBoxID()
	if err != nil || again != freshID {
		t.Fatalf("fresh target ID not stable: %s then %s, err=%v", freshID, again, err)
	}
}
