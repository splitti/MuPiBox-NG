package core

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/library"
)

type modeAudio struct {
	fakeAudio
	speeds []float64
}

func (m *modeAudio) Speed(v float64) error { m.speeds = append(m.speeds, v); return nil }

func modeSetup(t *testing.T, tracks int) (*Controller, *modeAudio) {
	t.Helper()
	dir := t.TempDir()
	for i := range tracks {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d.wav", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := library.Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	backend := &modeAudio{}
	c, err := New(lib, backend, 45)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	must(t, c, Command{Action: "folder", FolderID: lib.Folders[0].ID})
	return c, backend
}

func must(t *testing.T, c *Controller, cmd Command) {
	t.Helper()
	if err := c.Execute(cmd); err != nil {
		t.Fatalf("%s: %v", cmd.Action, err)
	}
}

// end plays the current track to its natural end.
func end(c *Controller, b *modeAudio) {
	b.snapshot = audio.Snapshot{Position: 30, Duration: 30, Ended: true}
	c.Tick()
	b.snapshot = audio.Snapshot{Position: 1, Duration: 30}
}

func TestShufflePlaysEveryTitleOnceAndKeepsTheList(t *testing.T) {
	c, b := modeSetup(t, 12)
	must(t, c, Command{Action: "next"})
	before := c.Status().Queue
	must(t, c, Command{Action: "shuffle", Value: 1})
	if st := c.Status(); !st.Shuffle || !st.PlayModes || st.Index != 1 {
		t.Fatalf("shuffle must not interrupt the title: %+v", st)
	}
	seen, order := map[int]bool{1: true}, []int{1}
	for range 11 {
		end(c, b)
		index := c.Status().Index
		if seen[index] {
			t.Fatalf("title %d twice in %v", index, order)
		}
		seen[index] = true
		order = append(order, index)
	}
	must(t, c, Command{Action: "previous"})
	if got := c.Status().Index; got != order[10] {
		t.Fatalf("previous went to %d, played before was %d", got, order[10])
	}
	must(t, c, Command{Action: "next"})
	end(c, b)
	if st := c.Status(); st.State != "stopped" {
		t.Fatalf("after the last title: %s", st.State)
	}
	if session, _, completed := c.QueueEndState(); session == 0 || !completed {
		t.Fatal("a shuffled queue that ended naturally counts as complete")
	}
	for i, track := range c.Status().Queue {
		if track.ID != before[i].ID {
			t.Fatal("the title list changed its order")
		}
	}
}

func TestShuffleOffContinuesInOrder(t *testing.T) {
	c, _ := modeSetup(t, 5)
	must(t, c, Command{Action: "shuffle", Value: 1})
	must(t, c, Command{Action: "next"})
	at := c.Status().Index
	must(t, c, Command{Action: "shuffle"})
	must(t, c, Command{Action: "next"})
	st := c.Status()
	if at == 4 {
		if st.State != "stopped" {
			t.Fatal("past the last title")
		}
	} else if st.Index != at+1 {
		t.Fatalf("after %d came %d", at, st.Index)
	}
}

func TestRepeatAllAndOne(t *testing.T) {
	c, b := modeSetup(t, 2)
	must(t, c, Command{Action: "repeat", Mode: "all"})
	end(c, b)
	end(c, b)
	if st := c.Status(); st.Index != 0 || st.State != "playing" {
		t.Fatalf("repeat all: %d %s", st.Index, st.State)
	}
	must(t, c, Command{Action: "repeat", Mode: "one"})
	end(c, b)
	if st := c.Status(); st.Index != 0 || st.State != "playing" || st.Repeat != "one" {
		t.Fatalf("repeat one: %+v", st)
	}
	must(t, c, Command{Action: "next"})
	if c.Status().Index != 1 {
		t.Fatal("next must leave a repeated title")
	}
	must(t, c, Command{Action: "repeat", Mode: "off"})
	end(c, b)
	if st := c.Status(); st.State != "stopped" || st.Repeat != "" {
		t.Fatalf("repeat off: %+v", st)
	}
	if c.Execute(Command{Action: "repeat", Mode: "twice"}) == nil {
		t.Fatal("unknown mode accepted")
	}
}

func TestRepeatShuffledNeverPlaysATitleTwiceInARow(t *testing.T) {
	c, b := modeSetup(t, 3)
	must(t, c, Command{Action: "shuffle", Value: 1})
	must(t, c, Command{Action: "repeat", Mode: "all"})
	last := c.Status().Index
	for range 60 {
		end(c, b)
		if now := c.Status().Index; now == last {
			t.Fatalf("title %d twice in a row", now)
		} else {
			last = now
		}
	}
}

func TestRepeatStopsWhenNothingPlays(t *testing.T) {
	c, b := modeSetup(t, 3)
	must(t, c, Command{Action: "repeat", Mode: "all"})
	b.snapshot = audio.Snapshot{Ended: true}
	for range 20 {
		c.Tick()
	}
	if c.Status().State != "stopped" || b.loaded > 4 {
		t.Fatalf("broken titles keep loading: state=%s loads=%d", c.Status().State, b.loaded)
	}
}

func TestModesBelongToOneSessionAndToMusic(t *testing.T) {
	c, _ := modeSetup(t, 3)
	folder := c.Status().FolderID
	must(t, c, Command{Action: "shuffle", Value: 1})
	must(t, c, Command{Action: "repeat", Mode: "all"})
	must(t, c, Command{Action: "folder", FolderID: folder})
	if st := c.Status(); st.Shuffle || st.Repeat != "" {
		t.Fatal("a new selection starts in order")
	}
	must(t, c, Command{Action: "podcast", StreamURL: "https://a.example/1.mp3", TrackID: "p1", Title: "P"})
	if c.Status().PlayModes || c.Execute(Command{Action: "shuffle", Value: 1}) == nil || c.Execute(Command{Action: "repeat", Mode: "one"}) == nil {
		t.Fatal("spoken word must not offer shuffle or repeat")
	}
}

func TestEndAfterTrackKeepsThePlace(t *testing.T) {
	c, b := modeSetup(t, 3)
	progress := &fakeProgress{}
	c.SetProgressRepository(progress)
	must(t, c, Command{Action: "repeat", Mode: "one"})
	st := c.Status()
	if err := c.EndAfter(st.PlaybackSession+1, EndAfterTrack); err == nil {
		t.Fatal("another session accepted")
	}
	if err := c.EndAfter(st.PlaybackSession, EndAfterTrack); err != nil {
		t.Fatal(err)
	}
	end(c, b)
	got := c.Status()
	if got.State != "stopped" || got.Index != 1 || got.Position != 0 {
		t.Fatalf("after the title: %+v", got)
	}
	if progress.media != got.Queue[1].ID || progress.completed || progress.position != minResumePositionMS {
		t.Fatalf("no place kept: %+v", progress)
	}
	if _, _, completed := c.QueueEndState(); completed {
		t.Fatal("the album did not end")
	}
}

func TestEndAfterQueueIgnoresRepeat(t *testing.T) {
	c, b := modeSetup(t, 2)
	must(t, c, Command{Action: "repeat", Mode: "all"})
	session := c.Status().PlaybackSession
	if err := c.EndAfter(session, EndAfterQueue); err != nil {
		t.Fatal(err)
	}
	end(c, b)
	if c.Status().Index != 1 || c.Status().State != "playing" {
		t.Fatal("the album goes on")
	}
	end(c, b)
	if c.Status().State != "stopped" {
		t.Fatal("the album is over")
	}
}

func TestFastPlaybackEndsByItself(t *testing.T) {
	c, b := modeSetup(t, 2)
	if c.Execute(Command{Action: "fast", Value: 1}) == nil {
		t.Fatal("no duration known yet")
	}
	b.snapshot = audio.Snapshot{Position: 5, Duration: 30}
	c.Tick()
	must(t, c, Command{Action: "fast", Value: 1})
	must(t, c, Command{Action: "fast", Value: 1})
	if len(b.speeds) != 1 || b.speeds[0] != 2 || !c.Status().Fast {
		t.Fatalf("speeds %v", b.speeds)
	}
	c.mu.Lock()
	c.mode.speedUntil = time.Now().Add(-time.Second)
	c.mu.Unlock()
	c.Tick()
	if len(b.speeds) != 2 || b.speeds[1] != 1 || c.Status().Fast {
		t.Fatalf("still fast after the button is gone: %v", b.speeds)
	}
	must(t, c, Command{Action: "fast", Value: 1})
	must(t, c, Command{Action: "next"})
	if c.Status().Fast {
		t.Fatal("the next title starts at normal speed")
	}
}
