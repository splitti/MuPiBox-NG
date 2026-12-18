package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// writeManifestFor gives a hand-made backup the manifest Backup would write.
func writeManifestFor(t *testing.T, dir string) {
	t.Helper()
	m := backupManifest{Schema: backupManifestSchema, Files: map[string]backupEntry{}}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || entry.Name() == backupManifestName {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		m.Files[filepath.ToSlash(rel)], err = hashBackupFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.write(dir); err != nil {
		t.Fatal(err)
	}
}

func editManifest(t *testing.T, dir string, change func(*backupManifest)) {
	t.Helper()
	m, err := readBackupManifest(dir)
	if err != nil || m == nil {
		t.Fatalf("manifest %v %v", m, err)
	}
	change(m)
	if err := m.write(dir); err != nil {
		t.Fatal(err)
	}
}

func setDatabaseCheck(t *testing.T, check func(context.Context, string, ...string) error) {
	t.Helper()
	old := checkDatabase
	checkDatabase = check
	t.Cleanup(func() { checkDatabase = old })
}

// failReads lets the next n opens of files with this base name succeed but
// fail on read (-1: always), as a defective SD card does.
func failReads(t *testing.T, name string, n int) {
	t.Helper()
	openForCopy = func(path string) (*os.File, error) {
		if filepath.Base(path) == name && n != 0 {
			n--
			return os.OpenFile(path, os.O_WRONLY, 0) // reading fails with EBADF
		}
		return os.Open(path)
	}
	t.Cleanup(func() { openForCopy = os.Open })
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0640); err != nil {
		t.Fatal(err)
	}
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// fullBackup takes a real backup of a database with sidecar, config and
// Spotify files.
func fullBackup(t *testing.T) (PersistentPaths, string) {
	t.Helper()
	root := t.TempDir()
	paths := PersistentPaths{
		Database: filepath.Join(root, "data", "mupibox.db"), SystemConfig: filepath.Join(root, "etc", "config.json"),
		SpotifyConfig: filepath.Join(root, "data", "spotify"),
	}
	put(t, paths.Database, "original-db")
	put(t, paths.Database+"-journal", "original-journal")
	put(t, paths.SystemConfig, `{"a":1}`)
	put(t, filepath.Join(paths.SpotifyConfig, "state", "credentials.json"), "synthetic")
	dir, err := Backup(paths, filepath.Join(root, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if unverified, err := CheckRestorable(context.Background(), paths, dir); err != nil || unverified != "" {
		t.Fatalf("intact backup refused: %q %v", unverified, err)
	}
	return paths, dir
}

var backupDamage = map[string]func(t *testing.T, dir string){
	"manifest without content": func(t *testing.T, dir string) { put(t, filepath.Join(dir, backupManifestName), "") },
	"empty manifest object":    func(t *testing.T, dir string) { put(t, filepath.Join(dir, backupManifestName), "{}") },
	"manifest without files": func(t *testing.T, dir string) {
		editManifest(t, dir, func(m *backupManifest) { m.Files = map[string]backupEntry{} })
	},
	"manifest with sizes only": func(t *testing.T, dir string) {
		put(t, filepath.Join(dir, backupManifestName), `{"schema":1,"files":{"mupibox.db":11}}`)
	},
	"unknown manifest schema": func(t *testing.T, dir string) {
		editManifest(t, dir, func(m *backupManifest) { m.Schema++ })
	},
	"no database entry": func(t *testing.T, dir string) {
		editManifest(t, dir, func(m *backupManifest) { delete(m.Files, backupDatabaseName) })
	},
	"no database entry and no file": func(t *testing.T, dir string) {
		editManifest(t, dir, func(m *backupManifest) { delete(m.Files, backupDatabaseName) })
		os.Remove(filepath.Join(dir, backupDatabaseName))
	},
	"empty database": func(t *testing.T, dir string) {
		put(t, filepath.Join(dir, backupDatabaseName), "")
		empty, _ := hashBackupFile(filepath.Join(dir, backupDatabaseName))
		editManifest(t, dir, func(m *backupManifest) { m.Files[backupDatabaseName] = empty })
	},
	"database called absent but present": func(t *testing.T, dir string) {
		editManifest(t, dir, func(m *backupManifest) { m.DatabaseAbsent = true })
	},
	"database file missing": func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, backupDatabaseName)) },
	"database truncated":    func(t *testing.T, dir string) { os.Truncate(filepath.Join(dir, backupDatabaseName), 4) },
	"database changed, same size": func(t *testing.T, dir string) {
		put(t, filepath.Join(dir, backupDatabaseName), "0riginal-db")
	},
	"journal missing": func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, backupDatabaseName+"-journal")) },
	"journal changed, same size": func(t *testing.T, dir string) {
		put(t, filepath.Join(dir, backupDatabaseName+"-journal"), "0riginal-journal")
	},
	"foreign WAL":               func(t *testing.T, dir string) { put(t, filepath.Join(dir, backupDatabaseName+"-wal"), "x") },
	"config changed, same size": func(t *testing.T, dir string) { put(t, filepath.Join(dir, backupConfigName), `{"a":2}`) },
	"Spotify file changed, same size": func(t *testing.T, dir string) {
		put(t, filepath.Join(dir, "spotify", "state", "credentials.json"), "Synthetic")
	},
	"database is a directory": func(t *testing.T, dir string) {
		os.Remove(filepath.Join(dir, backupDatabaseName))
		os.Mkdir(filepath.Join(dir, backupDatabaseName), 0755)
	},
	"manifest entry outside the backup": func(t *testing.T, dir string) {
		outside, _ := hashBackupFile(filepath.Join(dir, backupConfigName))
		put(t, filepath.Join(filepath.Dir(dir), "outside"), `{"a":1}`)
		editManifest(t, dir, func(m *backupManifest) { m.Files["../outside"] = outside })
	},
	"backup missing": func(t *testing.T, dir string) { os.RemoveAll(dir) },
}

func TestCheckRestorableRefusesDamagedBackups(t *testing.T) {
	for name, damage := range backupDamage {
		t.Run(name, func(t *testing.T) {
			paths, dir := fullBackup(t)
			damage(t, dir)
			if _, err := CheckRestorable(context.Background(), paths, dir); !errors.Is(err, ErrBackupUnusable) {
				t.Fatalf("want ErrBackupUnusable, got %v", err)
			}
		})
	}
}

// A read error says nothing about the content: it is retried, and it is never
// reported as "missing" or "damaged".
func TestCheckRestorableReadErrors(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{backupManifestName, backupDatabaseName, backupConfigName} {
		openForCopy = os.Open
		paths, dir := fullBackup(t)
		failReads(t, name, 2)
		if _, err := CheckRestorable(ctx, paths, dir); err != nil {
			t.Fatalf("%s: a temporary read error must be retried: %v", name, err)
		}
		failReads(t, name, -1)
		if _, err := CheckRestorable(ctx, paths, dir); err == nil || errors.Is(err, ErrBackupUnusable) {
			t.Fatalf("%s: want a plain read error, got %v", name, err)
		}
		openForCopy = func(path string) (*os.File, error) {
			if filepath.Base(path) == name {
				return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EIO}
			}
			return os.Open(path)
		}
		if _, err := CheckRestorable(ctx, paths, dir); !errors.Is(err, syscall.EIO) || errors.Is(err, ErrBackupUnusable) {
			t.Fatalf("%s: want the open error, got %v", name, err)
		}
	}
	openForCopy = os.Open
	paths, dir := fullBackup(t)
	if _, err := CheckRestorable(ctx, paths, filepath.Join(dir, strings.Repeat("x", 300))); err == nil || errors.Is(err, ErrBackupUnusable) {
		t.Fatalf("a failed stat is not a missing backup: %v", err)
	}
	// Proven damage wins over a read error elsewhere, so it is not retried.
	put(t, filepath.Join(dir, backupDatabaseName), "0riginal-db")
	failReads(t, backupConfigName, -1)
	if _, err := CheckRestorable(ctx, paths, dir); !errors.Is(err, ErrBackupUnusable) {
		t.Fatalf("damage next to a read error: %v", err)
	}
}

// A backup of an earlier release has no manifest; its database has to pass the
// integrity check.
func TestCheckRestorableLegacyBackup(t *testing.T) {
	ctx := context.Background()
	paths, dir := fullBackup(t)
	os.Remove(filepath.Join(dir, backupManifestName))
	var asked []string
	setDatabaseCheck(t, func(_ context.Context, path string, releases ...string) error {
		asked = append([]string{path}, releases...)
		return nil
	})
	if unverified, err := CheckRestorable(ctx, paths, dir, "/rel/new", "/rel/old"); err != nil || unverified != "" {
		t.Fatalf("%q %v", unverified, err)
	}
	if want := fmt.Sprint([]string{filepath.Join(dir, backupDatabaseName), "/rel/new", "/rel/old"}); fmt.Sprint(asked) != want {
		t.Fatalf("checked %v, want %v", asked, want)
	}
	checkDatabase = func(context.Context, string, ...string) error { return fmt.Errorf("%w: page 3", ErrDatabaseCorrupt) }
	if _, err := CheckRestorable(ctx, paths, dir); !errors.Is(err, ErrBackupUnusable) {
		t.Fatalf("damaged legacy database accepted: %v", err)
	}
	checkDatabase = func(context.Context, string, ...string) error { return errors.New("cannot run") }
	if unverified, err := CheckRestorable(ctx, paths, dir); err != nil || unverified != "cannot run" {
		t.Fatalf("an undetermined check must be reported: %q %v", unverified, err)
	}
	failReads(t, backupDatabaseName, -1)
	if _, err := CheckRestorable(ctx, paths, dir); err == nil || errors.Is(err, ErrBackupUnusable) {
		t.Fatalf("want a plain read error, got %v", err)
	}
	openForCopy = os.Open
	os.Truncate(filepath.Join(dir, backupDatabaseName), 0)
	if _, err := CheckRestorable(ctx, paths, dir); !errors.Is(err, ErrBackupUnusable) {
		t.Fatalf("empty legacy database accepted: %v", err)
	}
}

// Restore reads the whole database copy before it touches the live one: after
// a failure the live database still has its own journal.
func TestRestoreFailureLeavesTheLiveDatabaseAlone(t *testing.T) {
	for name, fail := range map[string]func(*testing.T, string){
		"read error in the database": func(t *testing.T, _ string) { failReads(t, backupDatabaseName, -1) },
		"read error in the journal":  func(t *testing.T, _ string) { failReads(t, backupDatabaseName+"-journal", -1) },
		"database copy missing":      func(_ *testing.T, dir string) { os.Remove(filepath.Join(dir, backupDatabaseName)) },
		"legacy without database": func(_ *testing.T, dir string) {
			os.Remove(filepath.Join(dir, backupManifestName))
			os.Remove(filepath.Join(dir, backupDatabaseName))
		},
	} {
		t.Run(name, func(t *testing.T) {
			paths, dir := fullBackup(t)
			put(t, paths.Database, "candidate-db")
			put(t, paths.Database+"-journal", "candidate-journal")
			fail(t, dir)
			if err := Restore(paths, dir); err == nil {
				t.Fatal("Restore must fail")
			}
			if db, journal := content(t, paths.Database), content(t, paths.Database+"-journal"); db != "candidate-db" || journal != "candidate-journal" {
				t.Fatalf("live data changed: %q %q", db, journal)
			}
			entries, _ := os.ReadDir(filepath.Dir(paths.Database))
			for _, entry := range entries {
				if strings.Contains(entry.Name(), ".tmp-") {
					t.Errorf("left behind: %s", entry.Name())
				}
			}
		})
	}
}

// A power cut during a restore leaves a copy as large as the database behind.
// On a nearly full card it must not keep the next attempt from running.
func TestLeftoversOfAnInterruptedRestoreDoNotBlockTheNext(t *testing.T) {
	paths, dir := fullBackup(t)
	leftovers := []string{
		filepath.Join(filepath.Dir(paths.Database), ".mupibox.db.tmp-123"),
		filepath.Join(filepath.Dir(paths.Database), ".mupibox.db-journal.tmp-123"),
		filepath.Join(filepath.Dir(paths.SystemConfig), ".config.json.tmp-123"),
	}
	other := filepath.Join(filepath.Dir(paths.Database), ".other.tmp-123")
	for _, path := range append(leftovers, other) {
		put(t, path, "x")
	}
	saved := fsUsage
	t.Cleanup(func() { fsUsage = saved })
	fsUsage = func(path string) (uint64, uint64, error) {
		if _, err := os.Stat(leftovers[0]); err == nil {
			return 0, 1 << 30, nil
		}
		return 1 << 30, 1 << 30, nil
	}
	if _, err := CheckRestorable(context.Background(), paths, dir); err != nil {
		t.Fatal(err)
	}
	for _, path := range leftovers {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s still there", path)
		}
	}
	if content(t, other) != "x" || content(t, paths.Database) != "original-db" {
		t.Fatal("something else was removed")
	}
}

func TestVerifyRestoredNeedsTheDatabaseCopy(t *testing.T) {
	paths, dir := fullBackup(t)
	if err := VerifyRestored(paths, dir); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, backupDatabaseName))
	if err := VerifyRestored(paths, dir); err == nil {
		t.Fatal("verified without a database copy")
	}
	os.Remove(paths.Database)
	if err := VerifyRestored(paths, dir); err == nil {
		t.Fatal("both missing must not count as restored")
	}
}

// Deleting one of two backups taken within a second leaves the other alone.
func TestBackupsWithinASecondAreSeparate(t *testing.T) {
	root := t.TempDir()
	paths := PersistentPaths{Database: filepath.Join(root, "mupibox.db")}
	put(t, paths.Database, "original-db")
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		dir, err := Backup(paths, filepath.Join(root, "backups"))
		if err != nil || seen[dir] || !updateBackupName.MatchString(filepath.Base(dir)) {
			t.Fatalf("backup %d: %q %v", i, dir, err)
		}
		seen[dir] = true
	}
}

func TestBackupFailsOnAReadErrorInTheSource(t *testing.T) {
	root := t.TempDir()
	paths := PersistentPaths{Database: filepath.Join(root, "mupibox.db")}
	put(t, paths.Database, "original-db")
	failReads(t, "mupibox.db", -1)
	if _, err := Backup(paths, filepath.Join(root, "backups")); err == nil {
		t.Fatal("a backup with an unreadable source must fail")
	}
}

// A backup the rollback could not use stops the update before anything is
// activated; the database stays as it is.
func TestEngineRefusesToUpdateWithoutAUsableBackup(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*testing.T, *Engine)
		db      string
		want    string
	}{
		"damaged database": {func(t *testing.T, _ *Engine) {
			setDatabaseCheck(t, func(context.Context, string, ...string) error { return ErrDatabaseCorrupt })
		}, "original-db", "damaged"},
		"integrity not determined": {func(t *testing.T, _ *Engine) {
			setDatabaseCheck(t, func(context.Context, string, ...string) error { return errors.New("not determined") })
		}, "original-db", "not determined"},
		"database missing":    {func(_ *testing.T, e *Engine) { os.Remove(e.Paths.Database) }, "", "no database"},
		"database unreadable": {func(t *testing.T, _ *Engine) { failReads(t, backupDatabaseName, -1) }, "original-db", "backup database"},
	} {
		t.Run(name, func(t *testing.T) {
			engine, layout, services, system, v2 := newRollbackScenario(t)
			before, _ := os.ReadDir(engine.BackupRoot)
			tc.prepare(t, engine)
			err := engine.Install(context.Background(), ChannelAlpha, v2)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error with %q, got %v", tc.want, err)
			}
			if current, _ := layout.CurrentVersion(); current != rollbackV1 {
				t.Fatalf("active release %q", current)
			}
			if marker, err := layout.ReadPendingMarker(); err != nil || marker != nil {
				t.Fatalf("no update cycle may be open: %+v %v", marker, err)
			}
			if services.running != rollbackV1 || system.rebootCalls != 0 {
				t.Fatalf("running=%q reboots=%d", services.running, system.rebootCalls)
			}
			if tc.db != "" && readDB(t, engine) != tc.db {
				t.Fatalf("database changed: %q", readDB(t, engine))
			}
			if name != "database unreadable" {
				if after, _ := os.ReadDir(engine.BackupRoot); len(after) != len(before) {
					t.Fatalf("unusable backup kept: %v", after)
				}
			}
		})
	}
}

// The check gets the copy, not the live database, and both releases.
func TestEngineChecksTheNewBackup(t *testing.T) {
	engine, layout, _, _, v2 := newRollbackScenario(t)
	var path string
	var releases []string
	setDatabaseCheck(t, func(_ context.Context, p string, dirs ...string) error {
		path, releases = p, dirs
		return nil
	})
	if err := engine.Install(context.Background(), ChannelAlpha, v2); err != nil {
		t.Fatal(err)
	}
	marker, _ := layout.ReadPendingMarker()
	candidate, _ := layout.ReleaseDir(rollbackV2)
	previous, _ := layout.ReleaseDir(rollbackV1)
	if marker == nil || path != filepath.Join(marker.BackupDir, backupDatabaseName) || fmt.Sprint(releases) != fmt.Sprint([]string{candidate, previous}) {
		t.Fatalf("checked %q with %v, marker %+v", path, releases, marker)
	}
}

// legacyRollback is a boot with an open rollback to 0.1.0 whose backup was
// taken by a release without manifests.
func legacyRollback(t *testing.T) *bootconfirmFixture {
	t.Helper()
	f := newBootconfirmFixture(t)
	f.makeRelease("0.1.0", nil, true)
	f.makeRelease("0.2.0", nil, true)
	f.activate("0.2.0")
	if err := f.layout.CreatePendingMarker("0.2.0", "0.1.0", f.makeBackup("original-db")); err != nil {
		t.Fatal(err)
	}
	marker, _ := f.layout.ReadPendingMarker()
	if _, err := f.layout.TransitionPhase(*marker, PhaseRollbackInProgress); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBootRollbackOfADamagedLegacyBackupChangesNothing(t *testing.T) {
	f := legacyRollback(t)
	setDatabaseCheck(t, func(context.Context, string, ...string) error { return ErrDatabaseCorrupt })
	services, system := &fakeServices{}, &fakeSystemManager{}
	if err := f.bootConfirm(services, fakeHealth{}, system).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := readLastBootConfirm(t, f.layout); r.Result != "recovery_failed" {
		t.Fatalf("result %+v", r)
	}
	if content(t, f.paths.Database) != "live-db-content" || services.stopCalls != 0 || system.rebootCalls != 0 {
		t.Fatalf("db=%q stops=%d reboots=%d", content(t, f.paths.Database), services.stopCalls, system.rebootCalls)
	}
}

// Nobody could check the restored database: the box gets its previous release
// back, but no step calls that a clean rollback, also not after the reboot.
func TestBootRollbackWithUndeterminedIntegrityIsNotReportedAsSuccess(t *testing.T) {
	for _, tc := range []struct {
		name               string
		rebootFails, crash bool
		want               string
	}{
		{"after the reboot", false, false, "rolled_back_unverified"},
		{"without reboot", true, false, "rolled_back_unverified"},
		{"previous release unhealthy", false, true, "rolled_back_unhealthy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := legacyRollback(t)
			candidate, _ := f.layout.ReleaseDir("0.2.0")
			previous, _ := f.layout.ReleaseDir("0.1.0")
			setDatabaseCheck(t, func(_ context.Context, _ string, releases ...string) error {
				if fmt.Sprint(releases) != fmt.Sprint([]string{candidate, previous}) {
					t.Errorf("asked %v", releases)
				}
				return errors.New("integrity not determined")
			})
			if err := f.bootConfirm(&fakeServices{}, fakeHealth{}, &fakeSystemManager{failReboot: tc.rebootFails}).Run(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !tc.rebootFails {
				if err := f.bootConfirm(&fakeServices{}, fakeHealth{fail: tc.crash}, &fakeSystemManager{}).Run(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if marker, err := f.layout.ReadPendingMarker(); err != nil || marker != nil {
				t.Fatalf("cycle still open: %+v %v", marker, err)
			}
			if r := readLastBootConfirm(t, f.layout); r.Result != tc.want || !strings.Contains(r.Reason, "integrity not determined") {
				t.Fatalf("result %+v, want %s", r, tc.want)
			}
			if content(t, f.paths.Database) != "original-db" {
				t.Fatal("backup not restored")
			}
			var status Status
			raw, _ := os.ReadFile(filepath.Join(f.root, "updates", "status.json"))
			if err := json.Unmarshal(raw, &status); err != nil || status.State != StateFailed || strings.HasSuffix(status.Message, "was rolled back") {
				t.Fatalf("status shown as a clean rollback: %+v %v", status, err)
			}
		})
	}
}

// A backup that cannot be read is neither restored nor given up at once: the
// attempts are bounded, and the data stays untouched throughout.
func TestBootRollbackWithUnreadableBackupIsBounded(t *testing.T) {
	f := legacyRollback(t)
	marker, _ := f.layout.ReadPendingMarker()
	writeManifestFor(t, marker.BackupDir)
	failReads(t, backupDatabaseName, -1)
	for boot := 1; boot <= maxRollbackBootAttempts+1; boot++ {
		services, system := &fakeServices{}, &fakeSystemManager{}
		_ = f.bootConfirm(services, fakeHealth{}, system).Run(context.Background())
		want := "rollback_waiting"
		if boot > maxRollbackBootAttempts {
			want = "recovery_failed"
		}
		if r := readLastBootConfirm(t, f.layout); r.Result != want {
			t.Fatalf("boot %d: %+v, want %s", boot, r, want)
		}
		if content(t, f.paths.Database) != "live-db-content" || services.stopCalls != 0 || system.rebootCalls != 0 {
			t.Fatalf("boot %d changed something", boot)
		}
	}
	// The card reads again before the budget is used up: the rollback works.
	openForCopy = os.Open
	f = legacyRollback(t)
	marker, _ = f.layout.ReadPendingMarker()
	writeManifestFor(t, marker.BackupDir)
	failReads(t, backupDatabaseName, backupReadAttempts)
	_ = f.bootConfirm(&fakeServices{}, fakeHealth{}, &fakeSystemManager{}).Run(context.Background())
	if err := f.bootConfirm(&fakeServices{}, fakeHealth{}, &fakeSystemManager{}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.expectRestoredAndClose(t)
}

// The answers of a release's own check, from real processes.
func TestCheckDatabaseCopyAsksTheReleases(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, "copy.db")
	header := make([]byte, 4096)
	copy(header, "SQLite format 3\x00")
	header[16], header[31] = 0x10, 1 // one page of 4096 bytes
	put(t, db, string(header))
	release := func(name, script string) string {
		dir := filepath.Join(root, name)
		put(t, filepath.Join(dir, "bin", "mupibox"), "#!/bin/sh\n"+script+"\n")
		os.Chmod(filepath.Join(dir, "bin", "mupibox"), 0755)
		return dir
	}
	ok := release("ok", `[ "$1" = -check-database ] && [ "$2" = "`+db+`" ] && echo "`+DatabaseCheckOK+`"`)
	corrupt := release("corrupt", "echo a log line >&2; echo page 2 >&2; exit 3")
	old := release("old", "echo flag provided but not defined >&2; exit 2")
	silent := release("silent", "exit 0")
	hang := release("hang", "exec sleep 30")
	for _, tc := range []struct {
		name     string
		releases []string
		want     string
	}{
		{"intact", []string{ok}, "ok"},
		{"damaged", []string{corrupt, ok}, "corrupt"},
		{"older release first", []string{old, "", ok}, "ok"},
		{"older release, then damaged", []string{old, corrupt}, "corrupt"},
		{"no release knows it", []string{old, silent, filepath.Join(root, "gone")}, "unknown"},
		{"none", nil, "unknown"},
	} {
		err := CheckDatabaseCopy(context.Background(), db, tc.releases...)
		got := "unknown"
		if err == nil {
			got = "ok"
		} else if errors.Is(err, ErrDatabaseCorrupt) {
			got = "corrupt"
		}
		if got != tc.want {
			t.Errorf("%s: %s (%v), want %s", tc.name, got, err, tc.want)
		}
	}
	if err := CheckDatabaseCopy(context.Background(), db, corrupt); !strings.HasSuffix(err.Error(), ": page 2") {
		t.Errorf("the error must name the damage, not a log line: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := CheckDatabaseCopy(ctx, db, hang); err == nil || errors.Is(err, ErrDatabaseCorrupt) {
		t.Errorf("timeout: %v", err)
	}
	for name, data := range map[string]string{"empty": "", "short": "SQLite", "foreign": strings.Repeat("x", 4096), "zeroed": strings.Repeat("\x00", 4096), "truncated": string(header[:2048])} {
		put(t, db, data)
		if err := CheckDatabaseCopy(context.Background(), db, ok); !errors.Is(err, ErrDatabaseCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
