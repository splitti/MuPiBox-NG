package server

import (
	"context"
	"encoding/json"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"strings"
	"testing"
	"time"
)

func TestSmartHomeTelegramConfirmation(t *testing.T) {
	a := &API{}
	pending := map[int64]telegramPendingCommand{}
	c := telegramSettings{Power: true, Account: true, Parental: true}
	now := time.Now()
	reply := a.telegramConfirmedCommand(context.Background(), c, 1, "/shutdown", true, pending, now)
	if !strings.Contains(reply, "/confirm") || len(pending) != 1 {
		t.Fatal(reply)
	}
	if reply = a.telegramConfirmedCommand(context.Background(), c, 2, "/confirm", false, pending, now); reply != "No pending command." {
		t.Fatal(reply)
	}
	if reply = a.telegramConfirmedCommand(context.Background(), c, 1, "/confirm", false, pending, now.Add(31*time.Second)); reply != "No pending command." {
		t.Fatal(reply)
	}
	if reply = a.telegramConfirmedCommand(context.Background(), c, 1, "/spotify-disconnect", false, pending, now); !strings.Contains(reply, "/confirm") {
		t.Fatal(reply)
	}
	if reply = a.telegramConfirmedCommand(context.Background(), telegramSettings{}, 1, "/confirm", false, pending, now); reply != "Permission denied." {
		t.Fatal(reply)
	}
	if reply = a.telegramConfirmedCommand(context.Background(), c, 1, "/extend 30", false, pending, now); strings.Contains(reply, "/confirm") {
		t.Fatal(reply)
	}
}
func TestSmartHomeSpotifyAccountDisconnect(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	// Use the fake test token persisted by the OAuth unit harness, never a live account.
	token, e := randomAppToken()
	if e != nil {
		t.Fatal(e)
	}
	if e = db.SaveSpotifyRefreshToken(token); e != nil {
		t.Fatal(e)
	}
	a := &API{Store: db, SpotifyAuth: spotify.NewAuthManager(db)}
	if !a.SpotifyAuth.Connected() {
		t.Fatal("setup failed")
	}
	denied, _ := a.executeSmartHomeAction(context.Background(), "spotify_disconnect", []byte(`{"confirm":true}`), telegramSettings{Maintenance: true}.allows)
	if denied != 403 || !a.SpotifyAuth.Connected() {
		t.Fatal(denied)
	}
	status, _ := a.executeSmartHomeAction(context.Background(), "spotify_disconnect", []byte(`{"confirm":false}`), telegramSettings{Account: true}.allows)
	if status != 409 || !a.SpotifyAuth.Connected() {
		t.Fatal(status)
	}
	status, _ = a.executeSmartHomeAction(context.Background(), "spotify_disconnect", []byte(`{"confirm":true}`), telegramSettings{Account: true}.allows)
	if status != 200 || a.SpotifyAuth.Connected() {
		t.Fatal(status)
	}
	if spotify.NewAuthManager(db).Connected() {
		t.Fatal("authorization restored after restart")
	}
}
func TestSmartHomeDetailedListeningOptIn(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a, folder := localTestAPI(t)
	a.Store = db
	if e = a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	a.recordSmartListening(now, 5)
	if len(a.smartListening.days) != 0 {
		t.Fatal("collected without consent")
	}
	c := telegramSettings{DetailedReport: true}
	raw, _ := json.Marshal(c)
	if e = db.SaveSmartHomeTelegram(string(raw)); e != nil {
		t.Fatal(e)
	}
	a.recordSmartListening(now.AddDate(0, 0, -10), 5)
	a.recordSmartListening(now, 5)
	a.recordSmartListening(now, 5)
	a.flushSmartListening(now)
	if report := a.smartListeningSummary(now, true); !strings.Contains(report, "0 min 10 s") {
		t.Fatal(report)
	}
	if len(a.smartListening.days) != 1 {
		t.Fatal("retention")
	}
	restored := &API{Store: db}
	if report := restored.smartListeningSummary(now, true); !strings.Contains(report, "0 min 10 s") {
		t.Fatal(report)
	}
	c.DetailedReport = false
	raw, _ = json.Marshal(c)
	if e = db.SaveSmartHomeTelegram(string(raw)); e != nil {
		t.Fatal(e)
	}
	if e = a.clearSmartListening(); e != nil {
		t.Fatal(e)
	}
	if report := restored.smartListeningSummary(now, true); report != "" {
		t.Fatal("report available after opt-out")
	}
	rawText, _, e := db.LoadSmartListeningReport()
	if e != nil || rawText != "{}" {
		t.Fatal("not purged")
	}
}
