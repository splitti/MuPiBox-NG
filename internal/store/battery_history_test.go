package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBatteryHistoryPersistsAcrossReopenAndKeepsUnknowns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 12, 12, 0, 1, 0, time.UTC)
	level := 65
	if err := s.RecordBatterySample(BatterySample{Timestamp: now, Percent: &level, BatteryPresent: true, ExternalPower: false}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordBatterySample(BatterySample{Timestamp: now.Add(15 * time.Second), BatteryPresent: false}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordBatterySample(BatterySample{Timestamp: now.Add(time.Minute), BatteryPresent: false}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.BatterySamplesSince(now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 unique minutes, got %d", len(rows))
	}
	if rows[0].Percent == nil || *rows[0].Percent != 65 || !rows[0].BatteryPresent {
		t.Fatalf("lost first reading: %#v", rows[0])
	}
	if rows[1].Percent != nil || rows[1].VoltageMV != nil || rows[1].BatteryPresent {
		t.Fatalf("unknown battery values became zeros: %#v", rows[1])
	}
}

func TestBatteryHistoryPrunesOldSamples(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	recent := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	for _, when := range []time.Time{recent.Add(-9 * 24 * time.Hour), recent} {
		if err := s.RecordBatterySample(BatterySample{Timestamp: when, BatteryPresent: true}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.BatterySamplesSince(recent.Add(-10 * 24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !rows[0].Timestamp.Equal(recent) {
		t.Fatalf("old samples not removed: %#v", rows)
	}
}

func TestBatteryHistoryRejectsImpossibleValues(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	level := 101
	if err := s.RecordBatterySample(BatterySample{Timestamp: time.Now(), Percent: &level}); err == nil {
		t.Fatal("accepted impossible percent")
	}
}
