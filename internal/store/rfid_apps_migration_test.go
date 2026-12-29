package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRFIDAppMigrationPreservesRewards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migration.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reward, err := s.CreateRFIDRewardBinding("", "CAFE01", "Bonus", 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RedeemRFIDReward("CAFE01", time.Now(), time.Now().Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateRFIDBinding("", "CAFE02", "player-action", "next"); err != nil {
		t.Fatal(err)
	}
	// Re-run the migration against a database populated with pre-existing cards.
	if _, err = s.db.Exec("DELETE FROM schema_migrations WHERE version=28"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	card, err := s.GetRFIDRewardCard(reward.ID)
	if err != nil || card.Name != "Bonus" || card.RedeemedAt == "" {
		t.Fatalf("reward lost: %+v %v", card, err)
	}
	if _, ok, err := s.GetRFIDBindingByTagUID("CAFE02"); err != nil || !ok {
		t.Fatalf("control lost: %t %v", ok, err)
	}
	if _, err = s.CreateRFIDBinding("", "CAFE03", "community-app", "community.test"); err != nil {
		t.Fatal(err)
	}
}
