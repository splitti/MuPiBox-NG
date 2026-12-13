package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupAndRestoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "mupibox.db")
	cfg := filepath.Join(dir, "config.json")
	spotifyDir := filepath.Join(dir, "spotify")
	if err := os.WriteFile(db, []byte("db-v1"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"v":1}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(spotifyDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spotifyDir, "config.yml"), []byte("spotify-v1"), 0644); err != nil {
		t.Fatal(err)
	}

	paths := PersistentPaths{Database: db, SystemConfig: cfg, SpotifyConfig: spotifyDir}
	backupRoot := filepath.Join(dir, "backups")
	backupDir, err := Backup(paths, backupRoot)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an update that corrupts/changes the live state.
	if err := os.WriteFile(db, []byte("db-v2-corrupted"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"v":2}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spotifyDir, "config.yml"), []byte("spotify-v2"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := Restore(paths, backupDir); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(db)
	if string(data) != "db-v1" {
		t.Fatalf("expected database to be restored to db-v1, got %q", data)
	}
	data, _ = os.ReadFile(cfg)
	if string(data) != `{"v":1}` {
		t.Fatalf("expected config to be restored, got %q", data)
	}
	data, _ = os.ReadFile(filepath.Join(spotifyDir, "config.yml"))
	if string(data) != "spotify-v1" {
		t.Fatalf("expected spotify config to be restored, got %q", data)
	}
}

func TestBackupIsSafeWhenNothingExistsYet(t *testing.T) {
	dir := t.TempDir()
	paths := PersistentPaths{
		Database:      filepath.Join(dir, "does-not-exist.db"),
		SystemConfig:  filepath.Join(dir, "does-not-exist.json"),
		SpotifyConfig: filepath.Join(dir, "does-not-exist-dir"),
	}
	backupDir, err := Backup(paths, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("expected a backup of nothing to succeed, got: %v", err)
	}
	if _, err := os.Stat(backupDir); err != nil {
		t.Fatal("expected the backup directory itself to still be created")
	}
}

// The Soloist audio cache (~100 MB) refills while playing; copying it into
// every pre-update backup filled the test box with 24 x 108 MB.
func TestBackupSkipsSoloistAudioCache(t *testing.T) {
	dir := t.TempDir()
	spotifyDir := filepath.Join(dir, "spotify")
	for name, content := range map[string]string{"state.json": "credentials state", "soloist-data/session": "keep", "soloist-cache/cache/blob": "regenerable"} {
		path := filepath.Join(spotifyDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	backupDir, err := Backup(PersistentPaths{SpotifyConfig: spotifyDir}, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"state.json", "soloist-data/session"} {
		if _, err := os.Stat(filepath.Join(backupDir, "spotify", filepath.FromSlash(kept))); err != nil {
			t.Errorf("%s missing from backup: %v", kept, err)
		}
	}
	if _, err := os.Stat(filepath.Join(backupDir, "spotify", "soloist-cache")); !os.IsNotExist(err) {
		t.Errorf("soloist-cache was backed up: %v", err)
	}
	if err := Restore(PersistentPaths{SpotifyConfig: spotifyDir}, backupDir); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(spotifyDir, "soloist-cache", "cache", "blob")); err != nil || string(data) != "regenerable" {
		t.Errorf("restore removed the live cache: %q %v", data, err)
	}
}

// Audit E1: a hot rollback journal left by the failed version must not be
// replayed into the restored database, and the restored file keeps the
// live file's mode (the database belongs to the unprivileged user).
func TestRestoreDropsStaleJournalAndKeepsLiveMode(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "mupibox.db")
	if err := os.WriteFile(db, []byte("db-v1"), 0644); err != nil {
		t.Fatal(err)
	}
	paths := PersistentPaths{Database: db}
	backupDir, err := Backup(paths, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, []byte("db-v2-half-written"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(db, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+"-journal", []byte("hot journal of the failed version"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+"-wal", []byte("stale wal"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(paths, backupDir); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(db); string(data) != "db-v1" {
		t.Fatalf("database = %q, want db-v1", data)
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, err := os.Stat(db + suffix); !os.IsNotExist(err) {
			t.Fatalf("stale %s survived restore: %v", suffix, err)
		}
	}
	info, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("restored mode = %v, want live mode 0600", info.Mode().Perm())
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".mupibox.db.tmp-*"))
	if len(leftovers) != 0 {
		t.Fatalf("temporary restore files left behind: %v", leftovers)
	}
}

// Audit E1: an existing sidecar is part of the database state. It is backed
// up and restored with the database (also when empty), and a sidecar that
// cannot be copied fails the backup instead of being silently skipped.
func TestBackupCapturesSidecarsAndFailsLoudly(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "mupibox.db")
	if err := os.WriteFile(db, []byte("db"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+"-wal", []byte("committed-but-not-checkpointed"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+"-shm", nil, 0644); err != nil {
		t.Fatal(err)
	}
	paths := PersistentPaths{Database: db}
	backupDir, err := Backup(paths, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(backupDir, "mupibox.db-wal")); string(data) != "committed-but-not-checkpointed" {
		t.Fatalf("wal backup = %q", data)
	}
	if err := os.Remove(db + "-wal"); err != nil {
		t.Fatal(err)
	}
	if err := Restore(paths, backupDir); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(db + "-wal"); string(data) != "committed-but-not-checkpointed" {
		t.Fatalf("wal not restored: %q", data)
	}
	if info, err := os.Stat(db + "-shm"); err != nil || info.Size() != 0 {
		t.Fatalf("empty shm not restored: %v", err)
	}

	broken := filepath.Join(t.TempDir(), "mupibox.db")
	if err := os.WriteFile(broken, []byte("db"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(broken+"-journal", 0755); err != nil { // not copyable
		t.Fatal(err)
	}
	if _, err := Backup(PersistentPaths{Database: broken}, filepath.Join(t.TempDir(), "b")); err == nil {
		t.Fatal("Backup ignored an uncopyable database sidecar")
	}
}
