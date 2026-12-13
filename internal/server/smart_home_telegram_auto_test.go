package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestTelegramAutomaticScreenshotEligibility(t *testing.T) {
	c := telegramSettings{Enabled: true, Screenshot: true, PlaybackAlerts: true, AutoScreenshot: true}
	last := &telegramAlertState{}
	now := time.Now()
	np := nowPlayingResponse{Source: "local", State: "playing", Title: "first"}
	if telegramAutomaticScreenshotDue(c, last, np, now) {
		t.Fatal("startup capture")
	}
	last.initialized = true
	np.Title = "second"
	if !telegramAutomaticScreenshotDue(c, last, np, now.Add(time.Second)) {
		t.Fatal("missing title capture")
	}
	np.State = "paused"
	if telegramAutomaticScreenshotDue(c, last, np, now.Add(2*time.Minute)) {
		t.Fatal("pause capture")
	}
	np.State = "playing"
	if telegramAutomaticScreenshotDue(c, last, np, now.Add(2*time.Minute)) {
		t.Fatal("resume capture")
	}
	np.Title = "third"
	if telegramAutomaticScreenshotDue(c, last, np, now.Add(2*time.Second)) {
		t.Fatal("rate limit ignored")
	}
	np.Title = "fourth"
	np.Live = true
	if telegramAutomaticScreenshotDue(c, last, np, now.Add(2*time.Minute)) {
		t.Fatal("radio capture")
	}
	np.Live = false
	c.AutoScreenshot = false
	if telegramAutomaticScreenshotDue(c, last, np, now.Add(2*time.Minute)) {
		t.Fatal("capture without opt-in")
	}
	c.AutoScreenshot = true
	c.Screenshot = false
	if c.validate() == nil {
		t.Fatal("invalid consent accepted")
	}
}

func TestAutomaticScreenshotRequiresTrustedPlayerProof(t *testing.T) {
	a := &API{UIScreenshotPath: filepath.Join(t.TempDir(), "screen.png")}
	if e := os.WriteFile(a.UIScreenshotPath, pngSignature, 0600); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	a.registerUIScreenshotRoutes(mux)
	for i, tc := range []struct {
		safe   bool
		origin string
		want   bool
	}{{false, "", false}, {true, "https://other.invalid", false}, {true, "", true}} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		result := make(chan error, 1)
		go func() { _, e := a.captureTouchscreenScreenshotMode(ctx, true); result <- e }()
		deadline := time.Now().Add(500 * time.Millisecond)
		for a.uiScreenshotRequested.Load() != uint64(i+1) && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		raw, _ := json.Marshal(map[string]any{"generation": i + 1, "safe_player": tc.safe})
		req := httptest.NewRequest("POST", "http://127.0.0.1:8090/api/ui/screenshot-ready", strings.NewReader(string(raw)))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		e := <-result
		cancel()
		if (e == nil) != tc.want {
			t.Fatal(i, e)
		}
	}
}
func TestTelegramWeeklyIncludesInactiveProfiles(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	for _, id := range []string{"first", "second"} {
		if _, e := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: id, Name: id}); e != nil {
			t.Fatal(e)
		}
	}
	reports := strings.Join(a.telegramWeeklyReports(time.Now(), true), "\n")
	if !strings.Contains(reports, "Profil: first") || !strings.Contains(reports, "Profil: second") {
		t.Fatal(reports)
	}
}
