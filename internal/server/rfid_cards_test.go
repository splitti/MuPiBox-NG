package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func rewardTestAPI(t *testing.T) *API {
	t.Helper()
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, DailyLimitsEnabled: true, DailyLimitsMinutes: map[string]int{
		"sun": 90, "mon": 90, "tue": 90, "wed": 90, "thu": 90, "fri": 90, "sat": 90,
	}})
	return &API{Store: db}
}

func TestRFIDRewardScanCreditsStatusOnlyOnce(t *testing.T) {
	a := rewardTestAPI(t)
	b, err := a.Store.CreateRFIDRewardBinding("", "AA110099", "30 Minuten", 30)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a.handleRFIDTag(rfid.TagEvent{TagUID: b.TagUID, At: now})
	status := a.parentalStatusAt(now)
	if status.DailyExtensionMinutes != 30 || status.DailyLimitMinutes != 90 || status.RemainingSecondsToday != 7200 {
		t.Fatalf("status after first scan: %+v", status)
	}
	a.handleRFIDTag(rfid.TagEvent{TagUID: b.TagUID, At: now.Add(4 * time.Second)})
	status = a.parentalStatusAt(now)
	if status.DailyExtensionMinutes != 30 {
		t.Fatalf("second scan awarded again: %+v", status)
	}
	saved, err := a.Store.LoadParentalRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if saved.DailyExtensionMinutes[now.Format("2006-01-02")] != 0 {
		t.Fatalf("journal was duplicated into manual runtime: %+v", saved)
	}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/bindings", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list code %d body %s", w.Code, w.Body.String())
	}
	var resp struct {
		Bindings []struct {
			Reward *store.RFIDRewardCard `json:"reward"`
		} `json:"bindings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Bindings) != 1 || resp.Bindings[0].Reward == nil || resp.Bindings[0].Reward.RedeemedAt == "" {
		t.Fatalf("consumed status not exposed: %s", w.Body.String())
	}
}

func TestRFIDRewardDeniedWhileNoDailyLimit(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, DailyLimitsEnabled: false})}
	b, err := a.Store.CreateRFIDRewardBinding("", "00112233", "30 Minuten", 30)
	if err != nil {
		t.Fatal(err)
	}
	a.handleRFIDTag(rfid.TagEvent{TagUID: b.TagUID, At: time.Now()})
	reward, err := a.Store.GetRFIDRewardCard(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reward.RedeemedAt != "" {
		t.Fatalf("disabled limit consumed reward: %+v", reward)
	}
}

func TestRFIDControlCardsUseExistingTransportVocabulary(t *testing.T) {
	for _, action := range []string{"poweroff", "next", "previous", "play_pause", "volume_up", "volume_down"} {
		if !validRFIDPlayerAction(action) {
			t.Fatalf("missing action: %s", action)
		}
	}
	for _, action := range []string{"exec", "sh", "poweron", ""} {
		if validRFIDPlayerAction(action) {
			t.Fatalf("unsupported action accepted: %s", action)
		}
	}
}
