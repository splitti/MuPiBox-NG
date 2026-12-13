package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/providers/audiobookshelf"
)

type fakeABSImport struct {
	failed     string
	cancel     context.CancelFunc
	coverFails bool
	downloads  int
}

func (f *fakeABSImport) Plan(_ context.Context, lib, id string) (audiobookshelf.Plan, error) {
	return audiobookshelf.Plan{ID: id, LibraryID: lib, Title: "A / " + id, Size: 16, Tracks: []audiobookshelf.Track{{Ino: "1", Ext: ".mp3", Size: 16}}}, nil
}
func (f *fakeABSImport) ImportKey(p audiobookshelf.Plan) (string, error) {
	sum := sha256.Sum256([]byte(p.ID))
	return fmt.Sprintf("%x", sum[:16]), nil
}
func (f *fakeABSImport) Download(ctx context.Context, id string, _ audiobookshelf.Track, w io.Writer) error {
	f.downloads++
	if id == f.failed {
		w.Write([]byte("partial"))
		return errors.New("provider failure")
	}
	if f.cancel != nil {
		f.cancel()
		return ctx.Err()
	}
	_, err := w.Write([]byte("ID3abcdefghijklm"))
	return err
}
func (f *fakeABSImport) DownloadCover(_ context.Context, _ string, w io.Writer) error {
	if f.coverFails {
		w.Write([]byte("partial"))
		return errors.New("cover failure")
	}
	_, err := w.Write([]byte("test cover"))
	return err
}
func TestAudiobookshelfBatchSelection(t *testing.T) {
	for _, in := range []absAdminRequest{{}, {BookID: "../bad"}, {BookID: "a", BookIDs: []string{"b"}}, {BookIDs: []string{"a", "a"}}, {BookIDs: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}}} {
		if _, err := absRequestedBooks(in); err == nil {
			t.Fatalf("invalid selection accepted: %+v", in)
		}
	}
	if ids, err := absRequestedBooks(absAdminRequest{BookID: "a"}); err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	if ids, err := absRequestedBooks(absAdminRequest{BookIDs: []string{"a", "b"}}); err != nil || len(ids) != 2 {
		t.Fatal(ids, err)
	}
}
func TestAudiobookshelfBatchAtomicOfflineImport(t *testing.T) {
	a := &API{MusicDir: t.TempDir()}
	f := &fakeABSImport{}
	result := a.runABSImport(context.Background(), f, "library", []string{"first", "second"})
	if result.State != "done" || result.Imported != 2 || result.Skipped != 0 || f.downloads != 2 {
		t.Fatalf("result %+v", result)
	}
	dir := filepath.Join(a.MusicDir, "Audiobookshelf")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !e.IsDir() {
			t.Fatal("unexpected staging directory", e.Name())
		}
		for _, name := range []string{"001.mp3", "cover.jpg"} {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	result = a.runABSImport(context.Background(), f, "library", []string{"first", "second"})
	if result.State != "done" || result.Skipped != 2 || result.Imported != 0 || f.downloads != 2 {
		t.Fatal("duplicate download", result)
	}
	f.failed = "broken"
	f.coverFails = true
	result = a.runABSImport(context.Background(), f, "library", []string{"third", "broken", "not-started"})
	if result.State != "failed" || result.Imported != 1 || result.ErrorCode != "import" {
		t.Fatal(result)
	}
	if _, err := os.Stat(filepath.Join(a.MusicDir, result.Folder, "001.mp3")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.MusicDir, result.Folder, "cover.jpg")); !os.IsNotExist(err) {
		t.Fatal("bad cover retained", err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatal("failed download left partial files or removed previous import", entries, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.failed = ""
	f.cancel = cancel
	result = a.runABSImport(ctx, f, "library", []string{"cancelled"})
	if result.State != "cancelled" || result.Imported != 0 {
		t.Fatal(result)
	}
	entries, err = os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatal("cancel left partial files", entries, err)
	}
}
func TestAudiobookshelfImportRejectsSymlinkRoot(t *testing.T) {
	a := &API{MusicDir: t.TempDir()}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(a.MusicDir, "Audiobookshelf")); err != nil {
		t.Fatal(err)
	}
	f := &fakeABSImport{}
	result := a.runABSImport(context.Background(), f, "library", []string{"book"})
	if result.State != "failed" || result.Imported != 0 || f.downloads != 0 {
		t.Fatal(result)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
