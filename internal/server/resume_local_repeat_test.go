package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/store"
)

// Classic #121 reported that the second resume of a local audiobook showed
// "Title 0/0" because the first resume rewrote the saved entry. NG keeps the
// checkpoint per folder and track in the database; resuming the same local
// item twice in a row must restore the same folder and position each time.
func TestLocalResumeWorksRepeatedly(t *testing.T) {
	api, _ := localBrowseFixture(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api.Store = db
	folder := api.Library.Folders[0]
	if len(folder.Tracks) < 2 {
		folder = api.Library.Folders[1]
	}
	if len(folder.Tracks) < 2 {
		t.Fatal("fixture missing album")
	}
	p, err := core.New(api.Library, &audio.Simulated{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	api.Player = p
	p.SetProgressRepository(db)
	if err := db.PutProgress("local", "", folder.Tracks[1].ID, 16000, 60000, folder.ID, 1, false); err != nil {
		t.Fatal(err)
	}
	for round := 1; round <= 3; round++ {
		var target *ResumeTarget
		for _, item := range api.buildResumeItems(10) {
			if item.ResumeTarget != nil && item.ResumeTarget.Provider == "local" {
				target = item.ResumeTarget
				break
			}
		}
		if target == nil {
			t.Fatalf("round %d: no local resume item", round)
		}
		if target.MediaID != folder.Tracks[1].ID || target.ContextID != folder.ID || target.PositionMS < 16000 {
			t.Fatalf("round %d: resume target changed: %+v", round, *target)
		}
		body, _ := json.Marshal(target)
		rec := ttsRequest(t, api.Handler(), http.MethodPost, "/api/resume", string(body))
		if rec.Code != http.StatusOK {
			t.Fatalf("round %d: resume status=%d body=%s", round, rec.Code, rec.Body.String())
		}
		st := p.Status()
		if st.State != "playing" || len(st.Queue) != len(folder.Tracks) || st.Index != 1 || st.Position*1000 < 15000 {
			t.Fatalf("round %d: unexpected status state=%s queue=%d index=%d pos=%.1f", round, st.State, len(st.Queue), st.Index, st.Position)
		}
		if err := p.Execute(core.Command{Action: "pause"}); err != nil {
			t.Fatalf("round %d: pause: %v", round, err)
		}
	}
}
