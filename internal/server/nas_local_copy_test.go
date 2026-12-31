package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestNASLocalCopyBecomesNormalLocalLibrary(t *testing.T) {
	source := t.TempDir()
	album := filepath.Join(source, "Otfried Preussler", "Der kleine Wassermann")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(album, "01 Wassermann.mp3")
	if err := os.WriteFile(audio, []byte("fake-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "cover.jpg"), []byte("fake-cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 9, 28, 20, 0, 0, 0, time.UTC)
	_ = os.Chtimes(audio, fixed, fixed)

	oldMounted := nasLocalCopyMounted
	oldSource := nasLocalCopySourcePath
	nasLocalCopyMounted = func(string) (bool, error) { return true, nil }
	nasLocalCopySourcePath = func(string, string) (string, error) { return source, nil }
	defer func() {
		nasLocalCopyMounted = oldMounted
		nasLocalCopySourcePath = oldSource
	}()

	music := t.TempDir()
	api := &API{MusicDir: music}
	mount := store.NASMount{ID: "nas-test", Name: "Familien NAS", Server: "nas.home", Share: "Music", AuthMode: "guest", Enabled: true}
	copySpec := store.NASLocalCopy{
		Path:   "03_Hörbücher/Otfried Preussler",
		Mode:   "once",
		Target: "NAS/Familien NAS/03_Hörbücher/Otfried Preussler",
	}
	manifest, err := api.performNASLocalCopy(context.Background(), mount, copySpec, true)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Files != 2 || manifest.Bytes == 0 {
		t.Fatalf("manifest=%#v", manifest)
	}

	local, err := library.Scan(music)
	if err != nil {
		t.Fatal(err)
	}
	var found *library.Folder
	for i := range local.Folders {
		if local.Folders[i].Name == "Der kleine Wassermann" {
			found = &local.Folders[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("copied folder not present in local library: %#v", local.Folders)
	}
	if found.Source != "" {
		t.Fatalf("copied NAS content must be local, source=%q", found.Source)
	}
	if len(found.Tracks) != 1 || found.Tracks[0].Provider != "local" {
		t.Fatalf("copied track is not normal local media: %#v", found.Tracks)
	}
	wantRoot := filepath.Join(music, "NAS", "Familien NAS")
	if !stringsHasPathPrefix(found.Tracks[0].Path, wantRoot) {
		t.Fatalf("local track=%q, want below %q", found.Tracks[0].Path, wantRoot)
	}
}

func TestNASLocalCopySkipsUnchangedAndDoesNotDeleteLocalExtras(t *testing.T) {
	source := t.TempDir()
	target := t.TempDir()
	file := filepath.Join(source, "song.mp3")
	if err := os.WriteFile(file, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 9, 28, 20, 0, 0, 0, time.UTC)
	if err := os.Chtimes(file, fixed, fixed); err != nil {
		t.Fatal(err)
	}

	tasks, files, _, err := collectNASLocalCopyTasks(context.Background(), source, target)
	if err != nil {
		t.Fatal(err)
	}
	if files != 1 || len(tasks) != 1 {
		t.Fatalf("first scan files=%d tasks=%d", files, len(tasks))
	}
	if err := copyNASLocalFile(context.Background(), tasks[0]); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(target, "local-only.mp3")
	if err := os.WriteFile(extra, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	tasks, files, _, err = collectNASLocalCopyTasks(context.Background(), source, target)
	if err != nil {
		t.Fatal(err)
	}
	if files != 1 || len(tasks) != 0 {
		t.Fatalf("unchanged source should not recopy: files=%d tasks=%d", files, len(tasks))
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatalf("local-only file was removed: %v", err)
	}
}

func TestNASLocalCopyScanHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, _, err := collectNASLocalCopyTasks(ctx, t.TempDir(), t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled scan, got %v", err)
	}
}

func TestNASSelectedMediaPathsReplaceAccidentalRootCopy(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mount := store.NASMount{
		ID: "nas-test", Name: "NAS", Server: "nas.home", Share: "Music", AuthMode: "guest", Enabled: true,
		MediaPaths:  []string{"Books/A", "Books/B", "Books/C"},
		LocalCopies: []store.NASLocalCopy{{Path: "", Mode: "sync", Target: "NAS/NAS"}},
	}
	if err := db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, MusicDir: t.TempDir()}
	oldMounted := nasLocalCopyMounted
	nasLocalCopyMounted = func(string) (bool, error) { return false, nil }
	defer func() { nasLocalCopyMounted = oldMounted }()

	got, err := api.replaceNASLocalCopiesWithMediaPaths("nas-test", "once")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.LocalCopies) != 3 {
		t.Fatalf("expected 3 selected local copies, got %#v", got.LocalCopies)
	}
	for i, want := range []string{"Books/A", "Books/B", "Books/C"} {
		if got.LocalCopies[i].Path != want || got.LocalCopies[i].Mode != "once" || got.LocalCopies[i].Target == "" {
			t.Fatalf("copy %d=%#v want path=%q once", i, got.LocalCopies[i], want)
		}
	}
	if _, ok := nasLocalCopyByPath(got, ""); ok {
		t.Fatalf("whole-share copy must have been removed: %#v", got.LocalCopies)
	}
}

func TestTurningNASLocalCopyOffCancelsRunningJob(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mount := store.NASMount{
		ID: "nas-test", Name: "NAS", Server: "nas.home", Share: "Music", AuthMode: "guest", Enabled: true,
		LocalCopies: []store.NASLocalCopy{{Path: "Books/A", Mode: "sync", Target: "NAS/NAS/Books/A"}},
	}
	if err := db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	api := &API{
		Store: db, MusicDir: t.TempDir(),
		nasLocalCopyJobs:          map[string]NASLocalCopyStatus{},
		nasLocalCopyLastScheduled: map[string]time.Time{},
		nasLocalCopyCancels:       map[string]context.CancelFunc{},
	}
	ctx, cancel := context.WithCancel(context.Background())
	key := nasLocalCopyJobKey("nas-test", "Books/A")
	api.nasLocalCopyJobs[key] = NASLocalCopyStatus{Path: "Books/A", State: "scanning"}
	api.nasLocalCopyCancels[key] = cancel

	got, err := api.updateNASLocalCopy("nas-test", "Books/A", "off", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nasLocalCopyByPath(got, "Books/A"); ok {
		t.Fatalf("copy is still configured: %#v", got.LocalCopies)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("expected running copy context to be canceled")
	}
}

func TestNASLocalCopyOnceAndSyncPersistence(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mount := store.NASMount{ID: "nas-test", Name: "NAS", Server: "nas.home", Share: "Music", AuthMode: "guest", Enabled: true}
	if err := db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, MusicDir: t.TempDir()}

	oldMounted := nasLocalCopyMounted
	nasLocalCopyMounted = func(string) (bool, error) { return false, nil }
	defer func() { nasLocalCopyMounted = oldMounted }()

	got, err := api.updateNASLocalCopy("nas-test", "Music/Album", "once", false)
	if err != nil {
		t.Fatal(err)
	}
	copySpec, ok := nasLocalCopyByPath(got, "Music/Album")
	if !ok || copySpec.Mode != "once" || copySpec.Target == "" {
		t.Fatalf("once copy=%#v mount=%#v", copySpec, got)
	}
	target := copySpec.Target

	got, err = api.updateNASLocalCopy("nas-test", "Music/Album", "sync", false)
	if err != nil {
		t.Fatal(err)
	}
	copySpec, ok = nasLocalCopyByPath(got, "Music/Album")
	if !ok || copySpec.Mode != "sync" || copySpec.Target != target {
		t.Fatalf("sync copy changed target: %#v", copySpec)
	}

	got, err = api.updateNASLocalCopy("nas-test", "Music/Album", "off", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nasLocalCopyByPath(got, "Music/Album"); ok {
		t.Fatalf("copy relation still configured: %#v", got.LocalCopies)
	}
}

func stringsHasPathPrefix(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && rel != "" && rel[0] != '.'
}

func TestNASLocalCopyPreservesLegacyRelativeTargets(t *testing.T) {
	api := &API{MusicDir: t.TempDir()}
	for _, target := range []string{"Old Copy", "Musik/Mein Album", "NAS/Share"} {
		dir, err := api.nasOpenTarget(store.NASLocalCopy{Target: target}, true)
		if err != nil {
			t.Fatal(err)
		}
		dir.Close()
		if _, err := os.Stat(filepath.Join(api.MusicDir, filepath.FromSlash(target))); err != nil {
			t.Fatal(err)
		}
	}
}
func TestNASLocalCopyRejectsExternalSymlinkTargets(t *testing.T) {
	src, dst, outside := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "album"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "album", "song.mp3"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	tasks, _, _, err := collectNASLocalCopyTasks(context.Background(), src, dst)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks=%d err=%v", len(tasks), err)
	}
	if err := os.Symlink(outside, filepath.Join(dst, "album")); err != nil {
		t.Fatal(err)
	}
	if err := copyNASLocalFile(context.Background(), tasks[0]); err == nil {
		t.Fatal("symlink destination accepted")
	}
	if _, _, _, err := collectNASLocalCopyTasks(context.Background(), src, dst); err == nil {
		t.Fatal("symlink directory accepted by scan")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("outside directory modified")
	}
	api := &API{MusicDir: dst}
	for _, target := range []string{"NAS", "", ".", "/outside", "NAS/../OtherAlbum", "NAS/a/../../OtherAlbum"} {
		if _, err := api.nasLocalCopyTargetDir(store.NASLocalCopy{Target: target}); err == nil {
			t.Fatalf("unsafe target accepted: %s", target)
		}
	}
}
