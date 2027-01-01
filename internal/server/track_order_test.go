package server

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
)

func trackOrderFixture(t *testing.T) (*API, *core.Controller) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "Album")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"1.mp3": "a", "2.mp3": "b", "3.mp3": "c", "l.m3u": "3.mp3\n2.mp3\n1.mp3\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	library.SetTrackOrder(library.OrderByTags)
	t.Cleanup(func() { library.SetTrackOrder(library.OrderByTags) })
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.New(lib, &audio.Simulated{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return &API{Library: lib, MusicDir: root, Player: p}, p
}

func firstTrack(a *API) string { return a.librarySnapshot().Folders[0].Tracks[0].Title }

func TestTrackOrderSwitchesWithoutScan(t *testing.T) {
	a, _ := trackOrderFixture(t)
	before := a.librarySnapshot()
	a.applyTrackOrder("tags")
	if a.librarySnapshot() != before {
		t.Fatal("an unrelated save must not rebuild the library")
	}
	a.applyTrackOrder("filename")
	if firstTrack(a) != "1" || before.Folders[0].Tracks[0].Title != "3" {
		t.Fatal("new order missing or old snapshot changed")
	}
	a.applyTrackOrder("tags")
	if firstTrack(a) != "3" {
		t.Fatal("folder playlist lost")
	}
}

// A scan sorted by the old setting must not win by being published last.
func TestScanFinishedAfterTheSwitchUsesTheNewOrder(t *testing.T) {
	a, _ := trackOrderFixture(t)
	old := append([]library.Folder(nil), a.librarySnapshot().Folders...)
	for i := range old {
		old[i].Source = usbSourcePrefix + "x"
	}
	a.applyTrackOrder("filename")
	a.replaceUSBFolders(usbSourcePrefix+"x", filepath.Join(usbMountRoot, "x"), old)
	for _, f := range a.librarySnapshot().Folders {
		if f.Tracks[0].Title != "1" {
			t.Fatalf("source %q kept the old order", f.Source)
		}
	}
	partial := &nasPartialPublisher{api: a, folders: map[string]library.Folder{}}
	a.applyTrackOrder("tags")
	nas := append([]library.Folder(nil), old...)
	nas[0].ID, nas[0].Source = "nas", "nas:x"
	a.applyTrackOrder("filename")
	partial.add([]string{"/n"}, nas)
	if f, ok := a.librarySnapshot().Folder("nas"); !ok || f.Tracks[0].Title != "1" {
		t.Fatal("partial NAS result kept the old order")
	}
}

func TestTrackOrderSwitchDuringScans(t *testing.T) {
	a, _ := trackOrderFixture(t)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			if err := a.rescanLibrary(); err != nil {
				t.Error(err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 61; i++ {
			a.applyTrackOrder([]string{"filename", "tags"}[i%2])
		}
	}()
	wg.Wait()
	if firstTrack(a) != "1" {
		t.Fatalf("first track %q after the last switch to file names", firstTrack(a))
	}
}

// Positions, favourites and the title list on screen name a track, not a place.
func TestSavedTracksSurviveANewOrder(t *testing.T) {
	a, p := trackOrderFixture(t)
	folder := a.librarySnapshot().Folders[0]
	want := folder.Tracks[0] // "3"
	a.applyTrackOrder("filename")
	playing := func(step string) {
		t.Helper()
		s := p.Status()
		if s.Index >= len(s.Queue) || s.Queue[s.Index].ID != want.ID {
			t.Fatalf("%s started the wrong track: %+v", step, s.Queue)
		}
	}
	if _, _, err := a.executeResume(context.Background(), ResumeTarget{Provider: "local", ContextID: folder.ID, MediaID: want.ID}); err != nil {
		t.Fatal(err)
	}
	playing("resume")
	if err := p.Execute(core.Command{Action: "resume", FolderID: folder.ID, TrackID: want.ID}); err != nil {
		t.Fatal(err)
	}
	playing("title list")
	if err := p.Execute(core.Command{Action: "resume", FolderID: folder.ID, TrackID: "gone"}); err == nil {
		t.Fatal("unknown track accepted")
	}
	target := PlaybackTarget{Provider: "local-library", Type: "local-track", ID: folder.ID}
	if err := a.ExecutePlaybackTarget(context.Background(), target); err != nil { // index only
		t.Fatal(err)
	}
	playing("old favourite")
}
