package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanExternalWithProgressCountsAndAudioFilter(t *testing.T) {
	root := t.TempDir()
	album := filepath.Join(root, "Hörbücher")
	if err := os.Mkdir(album, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"story.mp3": "audio", "cover.jpg": "cover", "notes.pdf": "unrelated",
	} {
		if err := os.WriteFile(filepath.Join(album, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hidden := filepath.Join(root, ".hidden")
	if err := os.Mkdir(hidden, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "hidden.mp3"), []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshots := []ScanProgress{}
	result, err := ScanExternalWithProgress(SourceRoot{ID: "nas:test", Root: root, Provider: "nas"}, func(p ScanProgress) {
		snapshots = append(snapshots, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Folders) != 1 || len(result.Folders[0].Tracks) != 1 {
		t.Fatalf("folders=%#v", result.Folders)
	}
	if len(snapshots) == 0 {
		t.Fatal("no progress callback")
	}
	p := snapshots[len(snapshots)-1]
	if p.Directories != 3 || p.Files != 3 || p.AudioFiles != 1 {
		t.Fatalf("progress=%+v", p)
	}
	for i := 1; i < len(snapshots); i++ {
		if snapshots[i].Files < snapshots[i-1].Files || snapshots[i].AudioFiles < snapshots[i-1].AudioFiles {
			t.Fatalf("non-monotonic progress: %+v", snapshots)
		}
	}
}
