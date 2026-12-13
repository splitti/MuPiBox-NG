package store

import (
	"path/filepath"
	"testing"
)

func TestListeningHistorySurvivesReplaysAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "listening.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p := Progress{Provider: "local", MediaID: "track-1", ContextID: "folder-1", DurationMS: 100000}
	p.PositionMS = 54000
	if err := db.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	p.PositionMS = 100000
	p.Completed = true
	if err := db.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	p.PositionMS = 5000
	p.Completed = false
	if err := db.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	records, err := db.ListListeningHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || !records[0].Completed || records[0].PlayCount != 1 {
		t.Fatalf("replay cleared completed history: %+v", records)
	}
	p.PositionMS = 100000
	p.Completed = true
	if err := db.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	records, err = db.ListListeningHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || !records[0].Completed || records[0].PlayCount != 2 {
		t.Fatalf("history / replay counter lost across restart: %+v", records)
	}
}

func TestListeningStatusManualOverridesArePersistent(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.MarkListeningStatus("local-library|local-folder|f", "completed"); err != nil {
		t.Fatal(err)
	}
	if err := db.RememberCompletedAlbum("local-library|local-folder|f"); err != nil {
		t.Fatal(err)
	}
	overrides, err := db.ListeningOverrides()
	if err != nil {
		t.Fatal(err)
	}
	if overrides["local-library|local-folder|f"] != "completed" {
		t.Fatalf("overrides: %v", overrides)
	}
	if err := db.MarkListeningStatus("local-library|local-folder|f", "unheard"); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkListeningStatus("local-library|local-folder|f", ""); err != nil {
		t.Fatal(err)
	}
	overrides, err = db.ListeningOverrides()
	if err != nil {
		t.Fatal(err)
	}
	if len(overrides) != 0 {
		t.Fatalf("clear override: %v", overrides)
	}
	remembered, err := db.ListeningCompletedAlbums()
	if err != nil {
		t.Fatal(err)
	}
	if !remembered["local-library|local-folder|f"] {
		t.Fatal("automatic completion vanished")
	}
}

func TestResetListeningContextPreservesResumeAndOtherBooks(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	examples := []Progress{
		{Provider: "spotify", MediaID: "spotify:track:one", ContextID: "spotify:album:book%_1", PositionMS: 100000, DurationMS: 100000, Completed: true, Title: "Episode One", ContextTitle: "Book A"},
		{Provider: "spotify", MediaID: "spotify:track:two", ContextID: "spotify:album:book%_1", PositionMS: 20000, DurationMS: 100000, Title: "Episode Two", ContextTitle: "Book A"},
		{Provider: "spotify", MediaID: "spotify:track:three", ContextID: "spotify:album:bookZZ1", PositionMS: 45000, DurationMS: 100000, Title: "Other Episode", ContextTitle: "Book B"},
	}
	for _, p := range examples {
		if err = db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.MarkListeningStatus("spotify|spotify-album|spotify:album:book%_1", "completed"); err != nil {
		t.Fatal(err)
	}
	if err = db.RememberCompletedAlbum("spotify|spotify-album|spotify:album:book%_1"); err != nil {
		t.Fatal(err)
	}
	if err = db.MarkListeningStatus("spotify|spotify-track|spotify:track:three", "unheard"); err != nil {
		t.Fatal(err)
	}
	entries, err := db.ListListeningContexts(10)
	if err != nil || len(entries) != 3 {
		t.Fatalf("contexts: %+v %v", entries, err)
	}
	if entries[0].Title == "" || entries[1].Title == "" {
		t.Fatalf("context titles missing: %+v", entries)
	}
	removed, err := db.ResetListeningHistory("spotify", "spotify:album:book%_1")
	if err != nil || removed != 2 {
		t.Fatalf("reset removed %d: %v", removed, err)
	}
	rows, err := db.ListListeningHistory()
	if err != nil || len(rows) != 1 || rows[0].MediaID != "spotify:track:three" {
		t.Fatalf("unrelated listening history damaged: %+v %v", rows, err)
	}
	overrides, err := db.ListeningOverrides()
	if err != nil || len(overrides) != 1 || overrides["spotify|spotify-track|spotify:track:three"] != "unheard" {
		t.Fatalf("unrelated listening overrides damaged: %+v %v", overrides, err)
	}
	completed, err := db.ListeningCompletedAlbums()
	if err != nil || len(completed) != 0 {
		t.Fatalf("album completion not removed: %+v %v", completed, err)
	}
	for _, p := range examples {
		resume, exists, err := db.LoadProgress(p.Provider, p.AccountID, p.MediaID)
		if err != nil || !exists || resume.PositionMS != p.PositionMS {
			t.Fatalf("reset erased resume position for %s: %+v %v %v", p.MediaID, resume, exists, err)
		}
	}
	if _, err = db.ResetListeningHistory("spotify", "spotify:album:book%_1"); err == nil {
		t.Fatal("reset of unknown context should fail")
	}
	removed, err = db.ResetListeningHistory("", "")
	if err != nil || removed != 1 {
		t.Fatalf("full reset removed %d: %v", removed, err)
	}
	rows, err = db.ListListeningHistory()
	if err != nil || len(rows) != 0 {
		t.Fatalf("history remains: %+v %v", rows, err)
	}
	overrides, err = db.ListeningOverrides()
	if err != nil || len(overrides) != 0 {
		t.Fatalf("overrides remain: %+v %v", overrides, err)
	}
	// Reset does not reset the player's resume, only history and marks.
	for _, p := range examples {
		_, exists, err := db.LoadProgress(p.Provider, p.AccountID, p.MediaID)
		if err != nil || !exists {
			t.Fatalf("full reset deleted resume for %s: %v", p.MediaID, err)
		}
	}
}

func TestZeroDurationOrPositionDoesNotInventStartedListeningState(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveProgress(Progress{Provider: "local", MediaID: "chapter0", ContextID: "folder0", DurationMS: 100000}); err != nil {
		t.Fatal(err)
	}
	records, err := db.ListListeningHistory()
	if err != nil || len(records) != 0 {
		t.Fatalf("zero position counted as listening: %+v %v", records, err)
	}
	if err = db.SaveProgress(Progress{Provider: "local", MediaID: "chapter0", ContextID: "folder0", PositionMS: 1000, DurationMS: 100000}); err != nil {
		t.Fatal(err)
	}
	records, err = db.ListListeningHistory()
	if err != nil || len(records) != 1 || records[0].PositionMS != 1000 {
		t.Fatalf("real listening not recorded: %+v %v", records, err)
	}
}

func TestLocalFolderResetClearsTrackAndAlbumOverrides(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveProgress(Progress{Provider: "local", MediaID: "chapter", ContextID: "folder-1", PositionMS: 50000, DurationMS: 100000}); err != nil {
		t.Fatal(err)
	}
	if err = db.MarkListeningStatus("local-library|local-track|folder-1#chapter", "completed"); err != nil {
		t.Fatal(err)
	}
	if err = db.MarkListeningStatus("local-library|local-folder|folder-1", "unheard"); err != nil {
		t.Fatal(err)
	}
	if err = db.RememberCompletedAlbum("local-library|local-folder|folder-1"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ResetListeningHistory("local", "folder-1"); err != nil {
		t.Fatal(err)
	}
	overrides, err := db.ListeningOverrides()
	if err != nil || len(overrides) != 0 {
		t.Fatalf("local marks not cleared: %+v %v", overrides, err)
	}
	completed, err := db.ListeningCompletedAlbums()
	if err != nil || len(completed) != 0 {
		t.Fatalf("local completions not cleared: %+v %v", completed, err)
	}
}

func TestListeningHistoryManualOnlyCanBeResetIndividually(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key := "spotify|spotify-album|spotify:album:manually-marked"
	if err = db.MarkListeningStatus(key, "completed"); err != nil {
		t.Fatal(err)
	}
	contexts, err := db.ListListeningContexts(10)
	if err != nil || len(contexts) != 1 || contexts[0].ContextID != "spotify:album:manually-marked" {
		t.Fatalf("manual-only media missing: %+v %v", contexts, err)
	}
	affected, err := db.ResetListeningHistory("spotify", "spotify:album:manually-marked")
	if err != nil || affected != 0 {
		t.Fatalf("manual-only reset: %d %v", affected, err)
	}
	states, err := db.ListeningOverrides()
	if err != nil || len(states) != 0 {
		t.Fatalf("manual-only override not removed: %+v %v", states, err)
	}
}

func TestListeningContextDeduplicatesSameChapterAcrossAccounts(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, account := range []string{"first", "second"} {
		if err := db.SaveProgress(Progress{Provider: "spotify", AccountID: account, MediaID: "spotify:track:one", ContextID: "spotify:album:book", PositionMS: 100000, DurationMS: 100000, Completed: true}); err != nil {
			t.Fatal(err)
		}
	}
	contexts, err := db.ListListeningContexts(10)
	if err != nil || len(contexts) != 1 || contexts[0].Tracks != 1 || contexts[0].Completed != 1 {
		t.Fatalf("same chapter across accounts double counted: %+v %v", contexts, err)
	}
}

// ARD Sounds uses the same show ContextID for all episodes. The Admin
// listening history must expose and reset each distinct episode, not the show.
func TestARDSoundsListeningHistoryTracksEpisodesIndependently(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	examples := []Progress{
		{Provider: "ard-sounds", MediaID: "episode-1", ContextID: "show-1", Title: "Folge 1", ContextTitle: "Die Sendung", PositionMS: 100000, DurationMS: 100000, Completed: true},
		{Provider: "ard-sounds", MediaID: "episode-2", ContextID: "show-1", Title: "Folge 2", ContextTitle: "Die Sendung", PositionMS: 50000, DurationMS: 100000},
	}
	for _, p := range examples {
		if err := db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	contexts, err := db.ListListeningContexts(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(contexts) != 2 {
		t.Fatalf("want two independent episodes; got %+v", contexts)
	}
	byID := make(map[string]ListeningContext)
	for _, v := range contexts {
		byID[v.ContextID] = v
	}
	if a := byID["episode-1"]; a.Title != "Folge 1" || a.Tracks != 1 || a.Completed != 1 {
		t.Fatalf("first ARD episode: %+v", a)
	}
	if b := byID["episode-2"]; b.Title != "Folge 2" || b.Tracks != 1 || b.Completed != 0 {
		t.Fatalf("second ARD episode: %+v", b)
	}
	if err := db.MarkListeningStatus("ard-sounds|ard-sounds-episode|episode-2", "unheard"); err != nil {
		t.Fatal(err)
	}
	affected, err := db.ResetListeningHistory("ard-sounds", "episode-1")
	if err != nil || affected != 1 {
		t.Fatalf("reset first: count=%d error=%v", affected, err)
	}
	history, err := db.ListListeningHistory()
	if err != nil || len(history) != 1 || history[0].MediaID != "episode-2" {
		t.Fatalf("first reset cleared unrelated episode: %+v %v", history, err)
	}
	overrides, err := db.ListeningOverrides()
	if err != nil || overrides["ard-sounds|ard-sounds-episode|episode-2"] != "unheard" {
		t.Fatalf("sibling override was lost: %+v %v", overrides, err)
	}
	position, ok, err := db.LoadProgress("ard-sounds", "", "episode-1")
	if err != nil || !ok || position.PositionMS != 100000 {
		t.Fatalf("resume must survive reset: %+v %v %v", position, ok, err)
	}
}
