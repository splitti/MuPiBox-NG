package server

import (
	"context"
	"mupibox/internal/core"
	"mupibox/internal/store"
	"testing"
)

func TestStartupPlaybackRestoreAndDoNotOverride(t *testing.T) {
	a, folderID := localTestAPI(t)
	folder, _ := a.Library.Folder(folderID)
	saved := store.StartupPlayback{Provider: "local", FolderID: folderID, TrackID: folder.Tracks[0].ID}
	if err := a.restoreStartupPlayback(context.Background(), saved); err != nil {
		t.Fatal(err)
	}
	st := a.Player.Status()
	if st.State != "playing" || st.Queue[st.Index].ID != saved.TrackID {
		t.Fatal("restore failed")
	}
	if got := startupPlaybackSnapshot(st, "local", true); got.TrackID != saved.TrackID {
		t.Fatal(got)
	}
	if got := startupPlaybackSnapshot(st, "music-assistant", true); got.TrackID != "" {
		t.Fatal("stale local media persisted")
	}
	if err := a.Player.Execute(core.Command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	if got := startupPlaybackSnapshot(a.Player.Status(), "local", true); got.TrackID != "" {
		t.Fatal("stopped media persisted")
	}
	if err := a.restoreStartupPlayback(context.Background(), saved); err != nil {
		t.Fatal(err)
	}
	if a.Player.Status().State == "playing" {
		t.Fatal("overrode user stop")
	}
}
func TestStartupPlaybackRadioIdentityOnly(t *testing.T) {
	a, _ := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a.Store = db
	st, err := db.InsertRadioStation("radio", store.RadioStation{DisplayName: "Radio", StreamURL: "https://example.com/radio"})
	if err != nil {
		t.Fatal(err)
	}
	saved := store.StartupPlayback{Provider: "radio", TrackID: st.ID}
	if err := db.SaveStartupPlayback(saved); err != nil {
		t.Fatal(err)
	}
	got, err := db.LoadStartupPlayback()
	if err != nil || got != saved {
		t.Fatalf("saved=%+v %v", got, err)
	}
	if err := a.restoreStartupPlayback(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	if snap := startupPlaybackSnapshot(a.Player.Status(), "local", true); snap != saved {
		t.Fatalf("snapshot: %+v", snap)
	}
}
