package tts

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

type cancellableBackgroundEngine struct {
	started chan struct{}
}

func (e *cancellableBackgroundEngine) Name() string    { return "fake" }
func (e *cancellableBackgroundEngine) Version() string { return "1.0" }
func (e *cancellableBackgroundEngine) Synthesize(ctx context.Context, _ store.TTSVoice, text, path string, _ int) error {
	if strings.Contains(text, "Background") {
		select {
		case e.started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	return os.WriteFile(path, []byte("wav:"+text), 0600)
}

func TestPausePreRenderingInterruptsBackgroundButPreservesHighSpeech(t *testing.T) {
	s := newTestStore(t)
	mustUpsertVoice(t, s, "de-voice", "de-DE")
	engine := &cancellableBackgroundEngine{started: make(chan struct{}, 1)}
	m := NewManager(s, engine, t.TempDir(), mapSystemTexts{}, nil)
	m.Start()
	defer m.Stop()
	gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureText(context.Background(), "media", "a", "Background eins", PriorityLow); err != nil {
		t.Fatal(err)
	}
	select {
	case <-engine.started:
	case <-time.After(time.Second):
		t.Fatal("background synthesis did not start")
	}
	if err := m.EnsureText(context.Background(), "media", "b", "Background zwei", PriorityNormal); err != nil {
		t.Fatal(err)
	}
	removed, err := m.PauseBackgroundRendering()
	if err != nil || removed != 1 {
		t.Fatalf("pause removed=%d err=%v; expected one queued background job", removed, err)
	}
	if !m.BackgroundPaused() {
		t.Fatal("background worker must be paused")
	}
	waitUntil(t, 2*time.Second, func() bool {
		c, err := s.CountTTSJobs(gen.ID)
		return err == nil && c.LowRunning == 0 && c.NormalPending == 0 && c.LowPending == 0 && c.Error == 0
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := m.EnsureText(ctx, "system", "play", "Sofort abspielen", PriorityHigh); err != nil {
		t.Fatalf("HIGH speech must still be rendered: %v", err)
	}
	count, _, err := m.CacheStats(gen.ID)
	if err != nil || count != 1 {
		t.Fatalf("expected only the HIGH clip cached, count=%d err=%v", count, err)
	}
	m.ResumeBackgroundRendering()
	if m.BackgroundPaused() {
		t.Fatal("manual fill/rebuild must be able to resume worker")
	}
	if err := m.EnsureText(context.Background(), "media", "manual", "Nach Pause", PriorityLow); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		c, err := s.CountTTSJobs(gen.ID)
		return err == nil && c.Done >= 2
	})
}
