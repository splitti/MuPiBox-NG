package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestScanLimits(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{"a/1.mp3", "a/2.mp3", "b/3.mp3", "c/d/e/f/4.mp3"} {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(opts ScanOptions) (tracks int, limited bool) {
		t.Helper()
		opts.Limited = &limited
		lib, err := ScanExternalWithOptions(SourceRoot{ID: "usb:x", Root: root, Provider: "usb"}, opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, folder := range lib.Folders {
			tracks += len(folder.Tracks)
		}
		return tracks, limited
	}
	for name, test := range map[string]struct {
		opts    ScanOptions
		tracks  int
		limited bool
	}{
		"none":    {ScanOptions{}, 4, false},
		"files":   {ScanOptions{MaxAudioFiles: 3}, 3, true},
		"depth":   {ScanOptions{MaxDepth: 3}, 3, true},
		"deep":    {ScanOptions{MaxDepth: 4}, 4, false},
		"entries": {ScanOptions{MaxEntries: 4}, 2, true},
	} {
		if tracks, limited := scan(test.opts); tracks != test.tracks || limited != test.limited {
			t.Errorf("%s: %d tracks, limited %v", name, tracks, limited)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ScanExternalWithOptions(SourceRoot{ID: "usb:x", Root: root}, ScanOptions{Context: ctx}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled scan: %v", err)
	}
}
