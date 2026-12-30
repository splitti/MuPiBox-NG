package core

import (
	"context"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/library"
)

// loadRecorder remembers what the backend was asked to load.
type loadRecorder struct {
	audio.Simulated
	paths []string
	seeks []float64
}

func (l *loadRecorder) Load(ctx context.Context, path string, volume int) error {
	l.paths = append(l.paths, path)
	return l.Simulated.Load(ctx, path, volume)
}

func (l *loadRecorder) Seek(at float64) error {
	l.seeks = append(l.seeks, at)
	return l.Simulated.Seek(at)
}

func TestStreamMadeWhilePlayingStartsAtThePosition(t *testing.T) {
	backend := &loadRecorder{}
	c, err := New(&library.Library{}, backend, 60)
	if err != nil {
		t.Fatal(err)
	}
	queue := []library.Track{
		{ID: "jellyfin:1", Provider: "jellyfin", ResumePolicy: "position", Path: "http://127.0.0.1/1", Seconds: 600},
		{ID: "jellyfin:2", Provider: "jellyfin", ResumePolicy: "position", Path: "http://127.0.0.1/2", Seconds: 600},
	}
	if err := c.Execute(Command{Action: "jellyfin", Queue: queue, ItemIndex: 1, StartMS: 400_000}); err != nil {
		t.Fatal(err)
	}
	expect := func(step, path string, position float64) {
		t.Helper()
		st := c.Status()
		if got := backend.paths[len(backend.paths)-1]; got != path {
			t.Fatalf("%s: loaded %s, want %s", step, got, path)
		}
		if st.Position < position || st.Position > position+2 || st.Duration != 600 {
			t.Fatalf("%s: position %.1f of %.1f, want %.1f of 600", step, st.Position, st.Duration, position)
		}
	}
	expect("start", "http://127.0.0.1/2?start=400000", 400)
	if err := c.Execute(Command{Action: "seek", Value: 100}); err != nil {
		t.Fatal(err)
	}
	expect("seek back", "http://127.0.0.1/2?start=100000", 100)
	if err := c.Execute(Command{Action: "seek", Value: 0}); err != nil {
		t.Fatal(err)
	}
	expect("seek to the start", "http://127.0.0.1/2", 0)
	if err := c.Execute(Command{Action: "seek", Value: 300}); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(Command{Action: "previous"}); err != nil {
		t.Fatal(err)
	}
	expect("the title before", "http://127.0.0.1/1", 0)
	for _, at := range backend.seeks {
		if at > 1 {
			t.Fatalf("such a stream cannot be searched, but was asked for %.1f", at)
		}
	}
}

func TestJellyfinStartsAtTheGivenPosition(t *testing.T) {
	backend := &loadRecorder{}
	c, err := New(&library.Library{}, backend, 60)
	if err != nil {
		t.Fatal(err)
	}
	c.SetProgressRepository(&memoryProgress{})
	queue := []library.Track{{ID: "jellyfin:1", Provider: "jellyfin", ResumePolicy: "position", Path: "http://127.0.0.1/1"}}
	if err := c.Execute(Command{Action: "jellyfin", Queue: queue, StartMS: 70_000}); err != nil {
		t.Fatal(err)
	}
	if len(backend.seeks) != 1 || backend.seeks[0] != 70 || backend.paths[0] != "http://127.0.0.1/1" {
		t.Fatalf("loaded %v, searched %v", backend.paths, backend.seeks)
	}
}

type memoryProgress struct{}

func (*memoryProgress) PutProgress(string, string, string, int64, int64, string, int, bool) error {
	return nil
}
func (*memoryProgress) GetProgress(string, string, string) (int64, int64, bool, bool, error) {
	return 0, 0, false, false, nil
}
