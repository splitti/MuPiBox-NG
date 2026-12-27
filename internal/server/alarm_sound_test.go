package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/timers"
)

type played struct {
	mu      sync.Mutex
	devices []string
	running int
}

func ringingBox(t *testing.T, fail string) (*sleepBox, *played) {
	t.Helper()
	old := systemSoundDir
	systemSoundDir = "../../assets/system-sounds"
	t.Cleanup(func() { systemSoundDir = old })
	box, _ := alarmBox(t)
	p := &played{}
	box.alarmSound.play = func(ctx context.Context, file, device string, volume int, fade time.Duration) error {
		p.mu.Lock()
		p.devices = append(p.devices, device)
		p.running++
		p.mu.Unlock()
		defer func() { p.mu.Lock(); p.running--; p.mu.Unlock() }()
		if device == fail {
			return errors.New("no such device")
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := box.replaceAlarms([]timers.Alarm{{ID: "a", Time: "07:00", Enabled: true}}, sevenOClock.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { box.soundAlarm("", "", "") })
	return box, p
}

func (p *played) wait(t *testing.T, running int, devices int) {
	t.Helper()
	waitUntil(t, "the alarm sound", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.running == running && len(p.devices) >= devices
	})
}

func TestAlarmSoundsUntilStopped(t *testing.T) {
	box, sound := ringingBox(t, "none")
	box.stepAlarms(sevenOClock)
	box.stepAlarms(sevenOClock.Add(2 * time.Second))
	sound.wait(t, 1, 1)
	if !box.stopRingingAlarm() {
		t.Fatal("nothing to stop")
	}
	sound.wait(t, 0, 1)
	if box.stopRingingAlarm() {
		t.Fatal("stopped twice: a second button press must act as usual")
	}
	if got := box.stepAlarms(sevenOClock.Add(4 * time.Second)); got != "" {
		t.Fatalf("still ringing %q", got)
	}
}

func TestSnoozedAlarmSoundsAgain(t *testing.T) {
	box, sound := ringingBox(t, "none")
	box.stepAlarms(sevenOClock)
	sound.wait(t, 1, 1)
	if done, err := box.endAlarm(true, sevenOClock); !done || err != nil {
		t.Fatal(done, err)
	}
	sound.wait(t, 0, 1)
	box.stepAlarms(sevenOClock.Add(timers.AlarmSnooze))
	sound.wait(t, 1, 2)
}

func TestAlarmFallsBackToTheDefaultOutput(t *testing.T) {
	box, sound := ringingBox(t, "")
	box.stepAlarms(sevenOClock)
	sound.wait(t, 1, 2)
	sound.mu.Lock()
	defer sound.mu.Unlock()
	if sound.devices[1] != "auto" {
		t.Fatalf("devices %v", sound.devices)
	}
}

func TestAlarmWakesAStandbyBox(t *testing.T) {
	box, sound := ringingBox(t, "none")
	if err := box.EnterStandby("test setup"); err != nil {
		t.Fatal(err)
	}
	box.stepAlarms(sevenOClock)
	sound.wait(t, 1, 1)
	if box.StandbyActive() {
		t.Fatal("still in standby")
	}
}

func TestAlarmVolume(t *testing.T) {
	cases := []struct {
		current, maximum int
		after            time.Duration
		want             int
	}{
		{0, 100, 0, 18}, {0, 100, alarmRamp, 60}, {80, 100, alarmRamp, 80}, {100, 40, alarmRamp, 40}, {0, 0, alarmRamp, 0},
	}
	for _, c := range cases {
		if got := alarmVolume(c.current, c.maximum, c.after); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

func TestAlarmControlIsNotForTheNetwork(t *testing.T) {
	box, _ := ringingBox(t, "none")
	mux := http.NewServeMux()
	box.registerAlarmControlRoutes(mux)
	call := func(remote string) int {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8090/api/alarms/stop", nil)
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if got := call("192.0.2.7:4000"); got != http.StatusForbidden {
		t.Fatalf("network: %d", got)
	}
	if got := call("127.0.0.1:4000"); got != http.StatusOK {
		t.Fatalf("display: %d", got)
	}
}

func TestAlarmPlaysLocalTitlesAndFallsBackToTheTone(t *testing.T) {
	old := systemSoundDir
	systemSoundDir = "../../assets/system-sounds"
	t.Cleanup(func() { systemSoundDir = old })
	box, _ := alarmBox(t)
	dir := t.TempDir()
	song := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(song, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	box.Library = &library.Library{Folders: []library.Folder{{ID: "morning", Tracks: []library.Track{
		{Path: "https://example.invalid/stream", Provider: "radio"},
		{Path: filepath.Join(dir, "gone.mp3")},
		{Path: song, Provider: "local"},
	}}}}
	if got := box.alarmFiles("morning"); len(got) != 1 || got[0] != song {
		t.Fatalf("files: %v", got)
	}
	if got := box.alarmFiles("unknown"); got != nil {
		t.Fatalf("unknown folder: %v", got)
	}
	played := make(chan string, 16)
	box.alarmSound.play = func(ctx context.Context, file, device string, volume int, fade time.Duration) error {
		select {
		case played <- fmt.Sprintf("%s fade=%v device=%q", file, fade, device):
		default:
		}
		if file == song {
			return errors.New("cannot decode")
		}
		return nil
	}
	box.soundAlarm("a", "", "morning")
	t.Cleanup(func() { box.soundAlarm("", "", "") })
	for i := range 3 {
		select {
		case got := <-played:
			if i == 0 && got != song+` fade=1m0s device=""` {
				t.Fatalf("first: %s", got)
			}
			if i == 2 && strings.HasPrefix(got, song) {
				t.Fatalf("no fallback to the tone: %s", got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("nothing played")
		}
	}
}

func TestAlarmFadeIsAnAudioFilterBeforeTheFile(t *testing.T) {
	args := alarmCommand(context.Background(), "/m/a.mp3", 40, "auto", time.Minute).Args
	tail := strings.Join(args[len(args)-3:], " ")
	if tail != "--af=lavfi=[afade=t=in:d=60] -- /m/a.mp3" {
		t.Fatal(tail)
	}
}
