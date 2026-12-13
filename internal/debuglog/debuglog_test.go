package debuglog

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDebugLogSwitchesOffAtDeadline(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr); SetUntil(time.Time{}) })

	Printf("hidden")
	SetUntil(time.Now().Add(time.Hour))
	if !Enabled() || Until().IsZero() {
		t.Fatal("debug log not enabled")
	}
	Printf("player: load %s token=%s", "x", "abcdef123")
	SetUntil(time.Now().Add(-time.Second))
	Printf("hidden again")
	if Enabled() {
		t.Fatal("a past deadline must switch off")
	}
	got := out.String()
	if strings.Contains(got, "hidden") || !strings.Contains(got, "debug: player: load x") || strings.Contains(got, "abcdef123") {
		t.Fatalf("log = %q", got)
	}
}

func TestURLDropsQueryAndUserInfo(t *testing.T) {
	got := URL("https://user:pw@jelly.local:8096/Audio/1/stream?api_key=secret")
	if got != "https://jelly.local:8096/Audio/1/stream?…" {
		t.Fatalf("URL = %q", got)
	}
	if URL("/srv/mupibox/music/a.mp3") != "/srv/mupibox/music/a.mp3" {
		t.Fatal("paths stay as they are")
	}
}

func TestWriterRedactsProgramOutput(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out)
	_, _ = w.Write([]byte("[cplayer] Opening https://jelly.local/Audio/1?api_key=s3cret&x=1\n[ffmpeg] part"))
	_, _ = w.Write([]byte("ial line\n"))
	got := out.String()
	if strings.Contains(got, "s3cret") || !strings.Contains(got, "https://jelly.local/Audio/1?…") || !strings.Contains(got, "[ffmpeg] partial line\n") {
		t.Fatalf("output = %q", got)
	}
}
