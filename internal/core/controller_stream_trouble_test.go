package core

import (
	"sync/atomic"
	"testing"

	"mupibox/internal/audio"
)

func TestStreamTroubleReportsStalledAndFailedNetworkStreams(t *testing.T) {
	c, b, folderID := setup(t)
	var reports atomic.Int32
	c.SetStreamTroubleHandler(func() { reports.Add(1) })

	// A local file waiting for data (slow SD card) is no network problem.
	if err := c.Execute(Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Position: 1, Duration: 10, Buffering: true}
	c.Tick()
	if reports.Load() != 0 {
		t.Fatalf("local playback reported %d stream problems", reports.Load())
	}

	if err := c.Execute(Command{Action: "radio", StreamURL: "http://stream.example/live.mp3", Title: "WDR 2", TrackID: "radio-1"}); err != nil {
		t.Fatal(err)
	}
	b.snapshot = audio.Snapshot{Buffering: false}
	c.Tick()
	if reports.Load() != 0 {
		t.Fatal("a radio stream that plays reported a problem")
	}
	b.snapshot = audio.Snapshot{Buffering: true}
	c.Tick()
	if reports.Load() != 1 {
		t.Fatalf("stalled radio stream: %d reports, want 1", reports.Load())
	}
	// Paused by the user while the cache refills is no problem either.
	b.snapshot = audio.Snapshot{Buffering: true, Paused: true}
	c.Tick()
	if reports.Load() != 1 {
		t.Fatal("a paused stream reported a problem")
	}

	b.loadError = true
	if err := c.Execute(Command{Action: "radio", StreamURL: "http://stream.example/other.mp3", Title: "1LIVE", TrackID: "radio-2"}); err == nil {
		t.Fatal("load error was swallowed")
	}
	if reports.Load() != 2 {
		t.Fatalf("failed stream load: %d reports, want 2", reports.Load())
	}
}
