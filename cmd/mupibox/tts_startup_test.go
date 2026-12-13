package main

import (
	"testing"

	"mupibox/internal/store"
)

func TestCleanupDisabledStartupTTSPreRendering(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	gen, err := db.SwitchTTSGeneration("de-DE", "voice", "fake", "1", "{}", 30, []store.TTSJobSeed{
		{Priority: store.JobPriorityHigh, SourceType: "system", NormalizedText: "high", TextHash: "h"},
		{Priority: store.JobPriorityNormal, SourceType: "category", NormalizedText: "normal", TextHash: "n"},
		{Priority: store.JobPriorityLow, SourceType: "library", NormalizedText: "low", TextHash: "l"},
	})
	if err != nil {
		t.Fatal(err)
	}
	settings := store.BoxSettings{}
	settings.TTS.Enabled = true
	settings.TTS.PreRenderingEnabled = false
	removed, err := cleanupDisabledStartupTTSPreRendering(db, settings)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed=%d want 2", removed)
	}
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if counts.HighPending != 1 || counts.NormalPending != 0 || counts.LowPending != 0 {
		t.Fatalf("unexpected counts after disabled cleanup: %#v", counts)
	}
}

func TestCleanupEnabledStartupTTSPreRenderingKeepsBacklog(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	gen, err := db.SwitchTTSGeneration("de-DE", "voice", "fake", "1", "{}", 30, []store.TTSJobSeed{
		{Priority: store.JobPriorityLow, SourceType: "library", NormalizedText: "low", TextHash: "l"},
	})
	if err != nil {
		t.Fatal(err)
	}
	settings := store.BoxSettings{}
	settings.TTS.Enabled = true
	settings.TTS.PreRenderingEnabled = true
	removed, err := cleanupDisabledStartupTTSPreRendering(db, settings)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Fatalf("removed=%d want 0", removed)
	}
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if counts.LowPending != 1 {
		t.Fatalf("expected backlog preserved: %#v", counts)
	}
}
