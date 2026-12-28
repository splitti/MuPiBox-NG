package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Tests exercise actual SQLite (not a mock) so the unique indices and
// migration survive real database reopen/parallel scans.
func TestRFIDRewardExactlyOnceAndRearm(t *testing.T) {
	db := filepath.Join(t.TempDir(), "rewards.sqlite")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := s.CreateRFIDRewardBinding("", "0a:bc:00:19", "30 Minuten Bonus", 30)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 25, 16, 20, 0, 0, time.FixedZone("Berlin", 3600))
	var wg sync.WaitGroup
	results := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := s.RedeemRFIDReward("0ABC0019", at, at.Format(time.DateOnly)); results <- e }()
	}
	wg.Wait()
	close(results)
	success, used := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrRFIDRewardConsumed) {
			used++
		} else {
			t.Fatalf("unexpected concurrent redeem error: %v", err)
		}
	}
	if success != 1 || used != 15 {
		t.Fatalf("awards=%d consumed=%d, expected 1 and 15", success, used)
	}
	totals, err := s.RFIDRewardDailyTotals()
	if err != nil {
		t.Fatal(err)
	}
	if totals["2026-10-25"] != 30 {
		t.Fatalf("daily totals %#v", totals)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.RedeemRFIDReward("0ABC0019", at.Add(24*time.Hour), at.Add(24*time.Hour).Format(time.DateOnly)); !errors.Is(err, ErrRFIDRewardConsumed) {
		t.Fatalf("reboot let used card through: %v", err)
	}
	card, err := s.RearmRFIDRewardCard(binding.ID)
	if err != nil {
		t.Fatal(err)
	}
	if card.Issuance != 2 || card.RedeemedAt != "" {
		t.Fatalf("rearm failed: %+v", card)
	}
	if _, err := s.RedeemRFIDReward("0ABC0019", at.Add(24*time.Hour), at.Add(24*time.Hour).Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	totals, err = s.RFIDRewardDailyTotals()
	if err != nil {
		t.Fatal(err)
	}
	if totals["2026-10-25"] != 30 || totals["2026-10-26"] != 30 {
		t.Fatalf("rearm totals: %+v", totals)
	}
}

func TestRFIDRewardConversionAndDeletionRetainsHistory(t *testing.T) {
	s := openRFIDTestStore(t)
	binding, err := s.CreateRFIDRewardBinding("", "DEADBEEF", "Bonus", 30)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := s.RedeemRFIDReward(binding.TagUID, now, now.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	binding, err = s.ChangeRFIDCardAction(binding.ID, "player-action", "next", "", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if binding.TargetType != "player-action" {
		t.Fatalf("wrong type: %+v", binding)
	}
	binding, err = s.ChangeRFIDCardAction(binding.ID, "reward-daily-time", "daily-time", "New Bonus", 45, true)
	if err != nil {
		t.Fatal(err)
	}
	reward, err := s.GetRFIDRewardCard(binding.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reward.Issuance != 2 || reward.Minutes != 45 || reward.RedeemedAt != "" {
		t.Fatalf("conversion did not create fresh issuance: %+v", reward)
	}
	if _, err := s.RedeemRFIDReward(binding.TagUID, now, now.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	totals, err := s.RFIDRewardDailyTotals()
	if err != nil {
		t.Fatal(err)
	}
	if totals[now.Format("2006-01-02")] != 75 {
		t.Fatalf("conversion totals: %+v", totals)
	}
	if err := s.DeleteRFIDBinding(binding.ID); err != nil {
		t.Fatal(err)
	}
	after, err := s.RFIDRewardDailyTotals()
	if err != nil {
		t.Fatal(err)
	}
	if after[now.Format("2006-01-02")] != 75 {
		t.Fatalf("deleting card erased awarded minutes: %+v", after)
	}
	recreated, err := s.CreateRFIDRewardBinding("", "DEADBEEF", "New", 30)
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.GetRFIDRewardCard(recreated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if card.Issuance != 3 {
		t.Fatalf("recreated card must not replay old issuance: %+v", card)
	}
}

func TestRFIDRewardValidationAndNoUnassignedCredit(t *testing.T) {
	s := openRFIDTestStore(t)
	for _, min := range []int{0, -1, 241} {
		if _, err := s.CreateRFIDRewardBinding("", "AABBCC", "Reward", min); err == nil {
			t.Fatalf("accepted invalid %d minutes", min)
		}
	}
	if _, err := s.CreateRFIDRewardBinding("", "AABBCC", "", 30); err == nil {
		t.Fatal("accepted unnamed reward")
	}
	totals, err := s.RFIDRewardDailyTotals()
	if err != nil {
		t.Fatal(err)
	}
	if len(totals) != 0 {
		t.Fatalf("invalid cards granted time: %+v", totals)
	}
	if _, err := s.RedeemRFIDReward("AABBCC", time.Now(), time.Now().Format(time.DateOnly)); !errors.Is(err, ErrRFIDRewardUnavailable) {
		t.Fatalf("unknown card: %v", err)
	}
}

// Restoring a pre-redemption snapshot must not turn a consumed physical card
// into a second award. Configuration is restored; the local ledger is not.
func TestRFIDRewardRestoreNeverReopensConsumedIssuance(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, err := s.CreateRFIDRewardBinding("", "AABBCCDD", "Reward", 30)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(dir, "before.db")
	if err := s.Snapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if _, err := s.RedeemRFIDReward(b.TagUID, at, at.Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	card, err := s.GetRFIDRewardCard(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if card.RedeemedAt == "" {
		t.Fatalf("restore erased consumed status: %+v", card)
	}
	if _, err := s.RedeemRFIDReward(b.TagUID, at, at.Format(time.DateOnly)); !errors.Is(err, ErrRFIDRewardConsumed) {
		t.Fatalf("replaying after restore: %v", err)
	}
	totals, err := s.RFIDRewardDailyTotals()
	if err != nil {
		t.Fatal(err)
	}
	if totals[at.Format("2006-01-02")] != 30 {
		t.Fatalf("restored card lost credit: %+v", totals)
	}
}
