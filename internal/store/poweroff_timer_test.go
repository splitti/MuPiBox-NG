package store

import (
	"testing"
	"time"
)

func TestPoweroffTimerPersistsAndClears(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	empty, err := db.LoadPoweroffTimer()
	if err != nil || empty.EndsAt != "" {
		t.Fatalf("new timer = %+v, %v", empty, err)
	}
	end := time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
	if err := db.SavePoweroffTimer(PoweroffTimerState{EndsAt: end}); err != nil {
		t.Fatal(err)
	}
	got, err := db.LoadPoweroffTimer()
	if err != nil || got.EndsAt != end {
		t.Fatalf("loaded timer = %+v, %v", got, err)
	}
	if err := db.SavePoweroffTimer(PoweroffTimerState{}); err != nil {
		t.Fatal(err)
	}
	got, err = db.LoadPoweroffTimer()
	if err != nil || got.EndsAt != "" {
		t.Fatalf("cleared timer = %+v, %v", got, err)
	}
}

// Earlier versions stored the timer without a boot ID. Such an entry must
// still load, with an empty BootID, and a bound timer must round-trip.
func TestPoweroffTimerLoadsEntriesWithoutBootID(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := `{"ends_at":"2026-12-16T18:30:00Z","revision":"0123456789abcdef0123456789abcdef"}`
	if _, err := db.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)`, poweroffTimerSettingKey, legacy, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	got, err := db.LoadPoweroffTimer()
	if err != nil || got != (PoweroffTimerState{EndsAt: "2026-12-16T18:30:00Z", Revision: "0123456789abcdef0123456789abcdef"}) {
		t.Fatalf("entry without boot ID = %+v, %v", got, err)
	}
	// Saving without a boot ID writes exactly the format of earlier versions.
	if err := db.SavePoweroffTimer(got); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := db.db.QueryRow(`SELECT value FROM settings WHERE key=?`, poweroffTimerSettingKey).Scan(&raw); err != nil || raw != legacy {
		t.Fatalf("stored %q, %v; want %q", raw, err, legacy)
	}
	bound := PoweroffTimerState{EndsAt: "2026-12-17T20:00:00Z", Revision: "r", BootID: "1b4c6f0e-3d1a-4a52-9c1e-7f2d0b9e5a11", BootClockEndNs: int64(3*time.Hour + 30*time.Minute)}
	if err := db.SavePoweroffTimer(bound); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LoadPoweroffTimer(); err != nil || got != bound {
		t.Fatalf("bound timer = %+v, %v; want %+v", got, err, bound)
	}
	// The stored JSON keeps the fields earlier versions read and only adds
	// boot_id, boot_clock_end_ns and boot_revision, which they ignore.
	want := `{"ends_at":"2026-12-17T20:00:00Z","revision":"r","boot_id":"1b4c6f0e-3d1a-4a52-9c1e-7f2d0b9e5a11","boot_clock_end_ns":12600000000000,"boot_revision":"r"}`
	if err := db.db.QueryRow(`SELECT value FROM settings WHERE key=?`, poweroffTimerSettingKey).Scan(&raw); err != nil || raw != want {
		t.Fatalf("stored %q, %v; want %q", raw, err, want)
	}
}

// After a downgrade, an earlier version that sets or clears a timer keeps
// the boot fields it does not know. The binding then belongs to another
// revision and must not count the new timer down to the old deadline.
func TestPoweroffTimerDropsBindingOfAnotherRevision(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SavePoweroffTimer(PoweroffTimerState{EndsAt: "2026-12-18T21:00:00Z", Revision: "r2", BootID: "boot-x", BootClockEndNs: int64(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	// What an earlier version leaves behind: its own timer next to the kept
	// fields, as its preserveUnknownJSON writes them.
	for _, raw := range []string{
		`{"boot_clock_end_ns":3600000000000,"boot_id":"boot-x","boot_revision":"r2","ends_at":"2026-12-18T22:00:00Z","revision":"r3"}`,
		`{"boot_clock_end_ns":3600000000000,"boot_id":"boot-x","boot_revision":"r2"}`,
		// Written by a build of this change before boot_revision existed.
		`{"ends_at":"2026-12-18T22:00:00Z","revision":"r3","boot_id":"boot-x","boot_clock_end_ns":3600000000000}`,
	} {
		if _, err := db.db.Exec(`UPDATE settings SET value=? WHERE key=?`, raw, poweroffTimerSettingKey); err != nil {
			t.Fatal(err)
		}
		got, err := db.LoadPoweroffTimer()
		if err != nil || got.BootID != "" || got.BootClockEndNs != 0 {
			t.Fatalf("%s: loaded %+v, %v; the binding of another revision must be dropped", raw, got, err)
		}
	}
	// Clearing writes no binding at all.
	if err := db.SavePoweroffTimer(PoweroffTimerState{}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := db.db.QueryRow(`SELECT value FROM settings WHERE key=?`, poweroffTimerSettingKey).Scan(&raw); err != nil || raw != `{}` {
		t.Fatalf("cleared timer stored %q, %v", raw, err)
	}
}
