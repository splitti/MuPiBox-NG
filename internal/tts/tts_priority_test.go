package tts

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/store"
)

type priorityRender struct {
	text string
	cpu  int
}

type preemptionTestEngine struct {
	events  chan priorityRender
	unblock chan struct{}
	first   bool
}

func (e *preemptionTestEngine) Name() string    { return "fake" }
func (e *preemptionTestEngine) Version() string { return "1.0" }
func (e *preemptionTestEngine) Synthesize(ctx context.Context, _ store.TTSVoice, text, path string, cpu int) error {
	e.events <- priorityRender{text, cpu}
	if !e.first {
		e.first = true
		// Simulate a long background render, including an incomplete WAV.
		if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.unblock:
		}
	}
	return os.WriteFile(path, []byte("wav:"+text), 0600)
}

func TestForegroundPreemptsAndResumesBackground(t *testing.T) {
	for _, tc := range []struct {
		name          string
		priority      Priority
		same, preview bool
	}{
		{"low", PriorityLow, false, false},
		{"normal", PriorityNormal, false, false},
		{"promote-running", PriorityLow, true, false},
		{"admin-preview", PriorityLow, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			mustUpsertVoice(t, s, "de-voice", "de-DE")
			e := &preemptionTestEngine{events: make(chan priorityRender, 8), unblock: make(chan struct{})}
			m := NewManager(s, e, t.TempDir(), nil, nil)
			gen, err := m.SwitchLanguage(context.Background(), Config{Enabled: true, Language: "de-DE", VoiceID: "de-voice", BackgroundCPUPercent: 30})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.EnsureText(context.Background(), "media", "background", "Background", tc.priority); err != nil {
				t.Fatal(err)
			}
			m.Start()
			defer m.Stop()
			defer close(e.unblock)
			next := func(want string, cpu int) {
				t.Helper()
				select {
				case got := <-e.events:
					if got != (priorityRender{want, cpu}) {
						t.Fatalf("render=%+v, want %q at %d%%", got, want, cpu)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("render did not start")
				}
			}
			next("Background", 30)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			foreground := "Foreground"
			if tc.same {
				foreground = "Background"
			}
			var path string
			if tc.preview {
				voice, _, err := s.GetTTSVoice(gen.VoiceID)
				if err != nil {
					t.Fatal(err)
				}
				var cleanup func()
				path, cleanup, err = m.RenderTestClip(ctx, voice, foreground)
				if err != nil {
					t.Fatal(err)
				}
				defer cleanup()
			} else {
				path, err = m.ResolveSpeech(ctx, "app", "foreground", foreground)
				if err != nil {
					t.Fatal(err)
				}
			}
			next(foreground, 100)
			if data, err := os.ReadFile(path); err != nil || string(data) != "wav:"+foreground {
				t.Fatalf("clip %q, %v", data, err)
			}
			if !tc.same {
				next("Background", 30)
			}
			wantDone := 2
			if tc.same || tc.preview {
				wantDone = 1
			}
			waitUntil(t, 2*time.Second, func() bool {
				c, err := s.CountTTSJobs(gen.ID)
				return err == nil && c.Done == wantDone && c.Error == 0
			})
			if files, err := filepath.Glob(filepath.Join(m.generationDir(gen.ID), "*.tmp")); err != nil || len(files) != 0 {
				t.Fatalf("leftover partial files: %v, %v", files, err)
			}
		})
	}
}

func TestWarmPiperUpdatesCPUQuotaWithoutReload(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "starts.log")
	limiter := &recordingLimiter{}
	e, err := NewWarmPiperEngine(writeFakeWarmPython(t, counter, 0), limiter, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	voice := fakeVoice(t, "voice")
	pid := 0
	for _, cpu := range []int{30, 100, 30, 45} {
		if err := e.Synthesize(context.Background(), voice, "Hallo", filepath.Join(t.TempDir(), "out.wav"), cpu); err != nil {
			t.Fatal(err)
		}
		if limiter.percent != cpu {
			t.Fatalf("quota=%d, want %d", limiter.percent, cpu)
		}
		if pid != 0 && limiter.pid != pid {
			t.Fatal("warm worker unnecessarily restarted")
		}
		pid = limiter.pid
	}
}
