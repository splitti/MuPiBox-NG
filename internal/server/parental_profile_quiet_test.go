package server

import (
	"context"
	"mupibox/internal/store"
	"testing"
	"time"
)

func TestProfileQuietWindowsAcrossMidnight(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	for _, id := range []string{"one", "two"} {
		if _, e := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: id, Name: id}); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := a.changeParentProfile(parentProfileInput{Action: "select", ID: "one"}); e != nil {
		t.Fatal(e)
	}
	c := telegramSettings{Parental: true}
	now := time.Date(2026, 12, 14, 20, 30, 0, 0, time.Local)
	pending := map[int64]telegramPendingCommand{}
	a.telegramConfirmedCommand(context.Background(), c, 1, "/userquiet set mon 20:00 07:00", true, pending, now)
	if _, e := a.changeParentProfile(parentProfileInput{Action: "select", ID: "two"}); e != nil {
		t.Fatal(e)
	}
	a.telegramConfirmedCommand(context.Background(), c, 1, "/confirm", true, pending, now.Add(time.Second))
	r := a.parentalRuntimeSnapshot()
	if r.ActiveProfile != "two" || len(r.Profiles["one"].QuietWindows) != 1 || len(r.Profiles["two"].QuietWindows) != 0 {
		t.Fatal(r)
	}
	settings := a.parentalSettings()
	if reason, _ := parentalBaseLockReason(settings, r, now); reason != "" {
		t.Fatal(reason)
	}
	r.ActiveProfile = "one"
	for _, at := range []time.Time{now, now.Add(8 * time.Hour)} {
		if reason, _ := parentalBaseLockReason(settings, r, at); reason != "quiet_window" {
			t.Fatal(reason)
		}
		if reason := parentalGameReason(settings, r, "official.game", at); reason != "quiet_window" {
			t.Fatal(reason)
		}
		if s := photoPolicy(settings, r, at); s.Allowed || s.Reason != "quiet_window" {
			t.Fatal(s)
		}
	}
	if reason, _ := parentalBaseLockReason(settings, r, now.Add(11*time.Hour)); reason != "" {
		t.Fatal(reason)
	}
	fresh := &API{Store: db}
	if len(fresh.parentalRuntimeSnapshot().Profiles["one"].QuietWindows) != 1 {
		t.Fatal("not persisted")
	}
	if _, e := a.changeParentProfile(parentProfileInput{Action: "quiet_day", ID: "one", Weekday: "mon", Start: "21:00", End: "21:00"}); e == nil {
		t.Fatal("invalid quiet window accepted")
	}
	if _, e := a.changeParentProfile(parentProfileInput{Action: "quiet_day", ID: "one", Weekday: "mon"}); e != nil {
		t.Fatal(e)
	}
	if len(a.parentalRuntimeSnapshot().Profiles["one"].QuietWindows) != 0 {
		t.Fatal("quiet window not cleared")
	}
}
