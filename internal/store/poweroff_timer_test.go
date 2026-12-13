package store

import (
	"testing"
	"time"
)

func TestPoweroffTimerPersistsAndClears(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	empty, err := db.LoadPoweroffTimer()
	if err != nil || empty.EndsAt != "" {
		t.Fatalf("new timer = %+v, %v", empty, err)
	}
	end := time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
	if err := db.SavePoweroffTimer(PoweroffTimerState{EndsAt: end}); err != nil {
		t.Fatal(err)
	}
	got, err := db.LoadPoweroffTimer()
	if err != nil || got.EndsAt != end {
		t.Fatalf("loaded timer = %+v, %v", got, err)
	}
	if err := db.SavePoweroffTimer(PoweroffTimerState{}); err != nil {
		t.Fatal(err)
	}
	got, err = db.LoadPoweroffTimer()
	if err != nil || got.EndsAt != "" {
		t.Fatalf("cleared timer = %+v, %v", got, err)
	}
}
