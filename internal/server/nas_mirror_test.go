package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

type nasMirrorBox struct {
	t      *testing.T
	api    *API
	source string
	music  string
	mount  store.NASMount
	spec   store.NASLocalCopy
	stamp  time.Time
}

func newNASMirrorBox(t *testing.T) *nasMirrorBox {
	t.Helper()
	b := &nasMirrorBox{t: t, source: t.TempDir(), music: t.TempDir(), stamp: time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC),
		mount: store.NASMount{ID: "nas-test", Name: "NAS", Enabled: true},
		spec:  store.NASLocalCopy{Path: "Musik", Mode: "sync", Mirror: true, Target: "NAS/Heim/Musik"}}
	b.api = &API{MusicDir: b.music}
	oldMounted, oldSource := nasLocalCopyMounted, nasLocalCopySourcePath
	nasLocalCopyMounted = func(string) (bool, error) { return true, nil }
	nasLocalCopySourcePath = func(string, string) (string, error) { return b.source, nil }
	t.Cleanup(func() { nasLocalCopyMounted, nasLocalCopySourcePath = oldMounted, oldSource })
	return b
}

// nas writes a file on the NAS; every file gets its own time.
func (b *nasMirrorBox) nas(name string) {
	b.t.Helper()
	b.stamp = b.stamp.Add(time.Minute)
	b.write(filepath.Join(b.source, name), "content of "+filepath.Base(name), b.stamp)
}

func (b *nasMirrorBox) write(file, content string, mod time.Time) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Chtimes(file, mod, mod); err != nil {
		b.t.Fatal(err)
	}
}

func (b *nasMirrorBox) local(name string) string {
	return filepath.Join(b.music, "NAS", "Heim", "Musik", name)
}

func (b *nasMirrorBox) run() error {
	_, err := b.api.performNASLocalCopy(context.Background(), b.mount, b.spec, false)
	return err
}

func (b *nasMirrorBox) mustRun() {
	b.t.Helper()
	if err := b.run(); err != nil {
		b.t.Fatal(err)
	}
}

func (b *nasMirrorBox) want(name string, present bool) {
	b.t.Helper()
	if _, err := os.Lstat(b.local(name)); (err == nil) != present {
		b.t.Errorf("%s on the box: %v, want present=%v", name, err, present)
	}
}

func (b *nasMirrorBox) trash() []NASTrashEntry {
	b.t.Helper()
	entries, err := b.api.nasTrashEntries()
	if err != nil {
		b.t.Fatal(err)
	}
	return entries
}

func TestNASMirrorMovesDeletedFilesToTheTrashAndBack(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Alt/01.mp3")
	b.nas("Alt/cover.jpg")
	b.nas("Neu/01.mp3")
	b.mustRun()
	if err := os.RemoveAll(filepath.Join(b.source, "Alt")); err != nil {
		t.Fatal(err)
	}
	b.mustRun()
	b.want("Alt", false)
	b.want("Neu/01.mp3", true)
	entries := b.trash()
	if len(entries) != 1 || entries[0].Files != 2 || entries[0].Bytes == 0 || fmt.Sprint(entries[0].Folders) != "[Alt]" {
		t.Fatalf("trash: %+v", entries)
	}
	lib, err := library.Scan(b.music)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range lib.Folders {
		if folder.Name != "Neu" {
			t.Errorf("library still shows %q", folder.Relative)
		}
	}

	restored, kept, err := b.api.restoreNASTrash(entries[0].ID)
	if err != nil || restored != 2 || kept != 0 || len(b.trash()) != 0 {
		t.Fatalf("restored=%d kept=%d err=%v trash=%v", restored, kept, err, b.trash())
	}
	// A restored album is the user's decision. The next run leaves it.
	b.mustRun()
	b.want("Alt/01.mp3", true)
	if len(b.trash()) != 0 {
		t.Error("restored files were removed again")
	}
}

func TestNASSyncStillRemovesNothing(t *testing.T) {
	b := newNASMirrorBox(t)
	b.spec.Mirror = false
	b.nas("Alt/01.mp3")
	b.nas("Neu/01.mp3")
	b.mustRun()
	_ = os.RemoveAll(filepath.Join(b.source, "Alt"))
	b.mustRun()
	b.mustRun()
	b.want("Alt/01.mp3", true)
	// Switching to mirror mode later still knows what the box had copied.
	b.spec.Mirror = true
	b.mustRun()
	b.want("Alt/01.mp3", false)
}

func TestNASMirrorKeepsFilesItDidNotCopy(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Album/01.mp3")
	b.nas("Album/02.mp3")
	b.nas("Rest/01.mp3")
	b.mustRun()
	b.write(b.local("Album/eigenes.mp3"), "own", b.stamp)
	b.write(b.local("Album/02.mp3"), "changed on the box", b.stamp.Add(time.Hour))
	_ = os.RemoveAll(filepath.Join(b.source, "Album"))
	b.mustRun()
	b.want("Album/01.mp3", false)
	b.want("Album/02.mp3", true)
	b.want("Album/eigenes.mp3", true)
}

func TestNASMirrorMovesRenamedFiles(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Falsch/01.mp3")
	b.nas("Falsch/02.mp3")
	b.mustRun()
	before, err := os.Stat(b.local("Falsch/01.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(b.source, "Falsch"), filepath.Join(b.source, "Richtig")); err != nil {
		t.Fatal(err)
	}
	b.mustRun()
	after, err := os.Stat(b.local("Richtig/01.mp3"))
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("copied again instead of moved: %v", err)
	}
	b.want("Falsch", false)
	if len(b.trash()) != 0 {
		t.Errorf("trash: %+v", b.trash())
	}
}

// Same size and time on several files: no guess, copy and trash instead.
func TestNASMirrorDoesNotGuessRenames(t *testing.T) {
	b := newNASMirrorBox(t)
	for _, name := range []string{"A/1.mp3", "A/2.mp3"} {
		b.write(filepath.Join(b.source, name), "name "+name, b.stamp)
	}
	b.mustRun()
	_ = os.Rename(filepath.Join(b.source, "A"), filepath.Join(b.source, "B"))
	b.mustRun()
	for _, name := range []string{"1.mp3", "2.mp3"} {
		raw, err := os.ReadFile(b.local("B/" + name))
		if err != nil || string(raw) != "name A/"+name {
			t.Errorf("%s: %q %v", name, raw, err)
		}
	}
	b.want("A", false)
	if entries := b.trash(); len(entries) != 1 || entries[0].Files != 2 {
		t.Errorf("trash: %+v", entries)
	}
}

func TestNASMirrorPausesWhenTheFolderIsEmpty(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Album/01.mp3")
	b.mustRun()
	_ = os.RemoveAll(filepath.Join(b.source, "Album"))
	for range 2 {
		if err := b.run(); !errors.Is(err, errNASMirrorEmpty) {
			t.Fatalf("err = %v", err)
		}
	}
	b.want("Album/01.mp3", true)
	// Even a run started by hand must not empty the box.
	if _, err := b.api.performNASLocalCopy(context.Background(), b.mount, b.spec, true); !errors.Is(err, errNASMirrorEmpty) {
		t.Fatalf("err = %v", err)
	}
	b.want("Album/01.mp3", true)
}

func TestNASMirrorAsksBeforeRemovingMostFiles(t *testing.T) {
	b := newNASMirrorBox(t)
	for i := range 30 {
		b.nas(fmt.Sprintf("Platte/%02d.mp3", i))
	}
	b.nas("Rest/01.mp3")
	b.mustRun()
	_ = os.RemoveAll(filepath.Join(b.source, "Platte"))
	b.nas("Rest/neu.mp3")
	if err := b.run(); !errors.Is(err, errNASMirrorMany) {
		t.Fatalf("err = %v", err)
	}
	b.want("Platte/00.mp3", true)
	b.want("Rest/neu.mp3", true)
	if err := b.run(); !errors.Is(err, errNASMirrorMany) {
		t.Fatalf("second run: %v", err)
	}
	if _, err := b.api.performNASLocalCopy(context.Background(), b.mount, b.spec, true); err != nil {
		t.Fatal(err)
	}
	b.want("Platte", false)
	if entries := b.trash(); len(entries) != 1 || entries[0].Files != 30 {
		t.Errorf("trash: %+v", entries)
	}
}

func TestNASMirrorRemovesNothingWithoutTheNAS(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Alt/01.mp3")
	b.nas("Neu/01.mp3")
	b.mustRun()
	_ = os.RemoveAll(filepath.Join(b.source, "Alt"))
	// Connected at the start, gone when it comes to removing.
	calls := 0
	nasLocalCopyMounted = func(string) (bool, error) { calls++; return calls == 1, nil }
	if b.run() == nil {
		t.Fatal("no error")
	}
	b.want("Alt/01.mp3", true)
	if os.Getuid() != 0 {
		nasLocalCopyMounted = func(string) (bool, error) { return true, nil }
		locked := filepath.Join(b.source, "Neu")
		_ = os.Chmod(locked, 0)
		defer os.Chmod(locked, 0o755)
		if b.run() == nil {
			t.Fatal("an unreadable folder must stop the run")
		}
		b.want("Alt/01.mp3", true)
	}
}

func TestNASMirrorWithDamagedListRemovesNothing(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Alt/01.mp3")
	b.nas("Neu/01.mp3")
	b.mustRun()
	_ = os.RemoveAll(filepath.Join(b.source, "Alt"))
	for _, list := range []string{"", "other\n", nasCopiedListHeader + "\n1 2 \"../../x.mp3\"\n", nasCopiedListHeader + "\n10 x\n"} {
		b.write(b.local(nasCopiedListName), list, b.stamp)
		b.mustRun()
		b.want("Alt/01.mp3", true)
	}
	if len(b.trash()) != 0 {
		t.Error("something was removed")
	}
}

func TestNASTrashKeepsTakenNamesAndExpires(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Alt/01.mp3")
	b.nas("Alt/02.mp3")
	b.nas("Neu/01.mp3")
	b.mustRun()
	_ = os.RemoveAll(filepath.Join(b.source, "Alt"))
	b.mustRun()
	b.write(b.local("Alt/01.mp3"), "newer", b.stamp)
	id := b.trash()[0].ID
	if restored, kept, err := b.api.restoreNASTrash(id); err != nil || restored != 1 || kept != 1 {
		t.Fatalf("restored=%d kept=%d err=%v", restored, kept, err)
	}
	if raw, _ := os.ReadFile(b.local("Alt/01.mp3")); string(raw) != "newer" {
		t.Errorf("replaced a file: %q", raw)
	}
	entry := b.trash()[0]
	if entry.Files != 1 {
		t.Fatalf("entry: %+v", entry)
	}
	trash, err := b.api.openNASTrash(false)
	if err != nil {
		t.Fatal(err)
	}
	defer trash.Close()
	entry.DeletedAt = "" // the box did not know the time
	if err := writeNASTrashInfo(trash, entry); err != nil {
		t.Fatal(err)
	}
	// 30 days count from the first check that knows the time.
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	b.api.purgeNASTrash(now.Add(100*24*time.Hour), false)
	b.api.purgeNASTrash(now, true)
	b.api.purgeNASTrash(now.Add(29*24*time.Hour), true)
	if len(b.trash()) != 1 {
		t.Fatal("deleted too early")
	}
	b.api.purgeNASTrash(now.Add(31*24*time.Hour), true)
	if len(b.trash()) != 0 {
		t.Fatal("not deleted after 30 days")
	}
}

func TestNASTrashRefusesForeignNames(t *testing.T) {
	b := newNASMirrorBox(t)
	b.write(filepath.Join(b.music, "Eigene", "01.mp3"), "own", b.stamp)
	if err := os.MkdirAll(filepath.Join(b.music, nasTrashDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"..", "../Eigene", "../../../etc", "", strings.Repeat("a", 80), "20261231-000000-missing"} {
		if _, _, err := b.api.restoreNASTrash(id); err == nil {
			t.Errorf("restored %q", id)
		}
		if id != "" && b.api.emptyNASTrash(id) == nil && len(b.trash()) > 0 {
			t.Errorf("deleted %q", id)
		}
	}
	if _, err := os.Stat(filepath.Join(b.music, "Eigene", "01.mp3")); err != nil {
		t.Fatal(err)
	}
}

// A symlink in place of the trash or of a copied folder is never followed.
func TestNASMirrorDoesNotFollowLinks(t *testing.T) {
	b := newNASMirrorBox(t)
	outside := t.TempDir()
	b.nas("Alt/01.mp3")
	b.nas("Neu/01.mp3")
	b.mustRun()
	_ = os.RemoveAll(filepath.Join(b.source, "Alt"))
	if err := os.Symlink(outside, filepath.Join(b.music, nasTrashDirName)); err != nil {
		t.Fatal(err)
	}
	if b.run() == nil {
		t.Fatal("used a linked trash")
	}
	b.want("Alt/01.mp3", true)
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatalf("wrote outside: %v", left)
	}
}

func TestNASMirrorModeSurvivesOlderReleases(t *testing.T) {
	var c store.NASLocalCopy
	if err := c.SetMode("mirror"); err != nil || c.Mode != "sync" || !c.Mirror || c.ModeName() != "mirror" {
		t.Fatalf("%+v %v", c, err)
	}
	if err := c.SetMode("sync"); err != nil || c.Mirror || c.ModeName() != "sync" {
		t.Fatalf("%+v %v", c, err)
	}
	if c.SetMode("delete") == nil {
		t.Fatal("unknown mode accepted")
	}
}

func TestNASTrashLeavesNoEmptyEntries(t *testing.T) {
	b := newNASMirrorBox(t)
	b.nas("Alt/01.mp3")
	b.mustRun()
	dir, err := b.api.nasOpenTarget(b.spec, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	one := nasCopiedFile{Size: 5}
	if b.api.trashNASFiles(dir, b.mount, b.spec, nasCopiedFiles{"Alt/missing.mp3": one}) == nil {
		t.Fatal("no error for a missing file")
	}
	if len(b.trash()) != 0 {
		t.Fatalf("empty entry: %+v", b.trash())
	}
	if b.api.trashNASFiles(dir, b.mount, b.spec, nasCopiedFiles{"Alt/01.mp3": one, "Alt/missing.mp3": one}) == nil {
		t.Fatal("no error for a missing file")
	}
	if entries := b.trash(); len(entries) != 1 || entries[0].Files != 1 || entries[0].Bytes != 5 {
		t.Fatalf("entry: %+v", entries)
	}
}
