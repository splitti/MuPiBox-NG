package core

import (
    "testing"

    "mupibox/internal/audio"
)

func TestPlaybackSessionOnlyChangesOnExplicitSelection(t *testing.T) {
    c, backend, id := setup(t)
    if got := c.Status().PlaybackSession; got != 0 {
        t.Fatalf("new controller has playback session %d; want 0", got)
    }
    if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
        t.Fatal(err)
    }
    initial := c.Status().PlaybackSession
    if initial != 1 {
        t.Fatalf("first media selection has playback session %d; want 1", initial)
    }
    for _, command := range []Command{
        {Action: "volume", Value: 10},
        {Action: "pause"},
        {Action: "play"},
        {Action: "next"},
    } {
        if err := c.Execute(command); err != nil {
            t.Fatalf("%s: %v", command.Action, err)
        }
        if got := c.Status().PlaybackSession; got != initial {
            t.Fatalf("%s changed session to %d", command.Action, got)
        }
    }
    backend.snapshot = audio.Snapshot{Ended: true}
    c.Tick() // automatic queue advance or final stop never counts as a new session
    if got := c.Status().PlaybackSession; got != initial {
        t.Fatalf("automatic end changed session to %d", got)
    }
    if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
        t.Fatal(err)
    }
    if got := c.Status().PlaybackSession; got != initial+1 {
        t.Fatalf("selecting the same folder again: got %d; want %d", got, initial+1)
    }
    if err := c.Execute(Command{Action: "radio", StreamURL: "http://example.com/stream", TrackID: "radio-1", Title: "Test Radio"}); err != nil {
        t.Fatal(err)
    }
    if got := c.Status().PlaybackSession; got != initial+2 {
        t.Fatalf("new radio playback: got %d; want %d", got, initial+2)
    }
    if err := c.Execute(Command{Action: "folder", FolderID: "missing-folder"}); err == nil {
        t.Fatal("invalid selection must fail")
    }
    if got := c.Status().PlaybackSession; got != initial+2 {
        t.Fatalf("failed selection changed session to %d", got)
    }
}
