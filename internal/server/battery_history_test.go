package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"mupibox/internal/store"
)

func batteryTestSample(t time.Time, percent int, charging, external bool) store.BatterySample {
	v := percent
	return store.BatterySample{Timestamp: t, Percent: &v, BatteryPresent: true, Charging: charging, ExternalPower: external}
}

func TestBatterySessionsDoNotBridgeMissingTelemetry(t *testing.T) {
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	rows := []store.BatterySample{
		batteryTestSample(now, 80, false, false),
		batteryTestSample(now.Add(time.Minute), 79, false, false),
		batteryTestSample(now.Add(7*time.Minute), 78, false, false),
		batteryTestSample(now.Add(8*time.Minute), 77, false, false),
		batteryTestSample(now.Add(9*time.Minute), 77, true, true),
		batteryTestSample(now.Add(10*time.Minute), 79, true, true),
	}
	sessions := batterySessions(rows)
	if len(sessions) != 3 {
		t.Fatalf("want 3 separate sessions, got %#v", sessions)
	}
	if sessions[0].DurationMinutes != 1 || sessions[1].Start != rows[2].Timestamp || sessions[2].Mode != "charging" {
		t.Fatalf("unexpected session boundaries: %#v", sessions)
	}
}

func TestBatteryRuntimeOnlyWithRecentSustainedDischarge(t *testing.T) {
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	rows := make([]store.BatterySample, 31)
	for i := 0; i <= 30; i++ {
		rows[i] = batteryTestSample(now.Add(time.Duration(i-30)*time.Minute), 80-i/3, false, false)
	}
	estimate := batteryRuntimeEstimate(rows, batterySessions(rows), now)
	if estimate == nil || *estimate < 200 || *estimate > 240 {
		t.Fatalf("unexpected runtime estimate: %v", estimate)
	}
	if v := batteryRuntimeEstimate(rows, batterySessions(rows), now.Add(15*time.Minute)); v != nil {
		t.Fatal("stale sample produced estimate")
	}
	rows[30].ExternalPower = true
	if v := batteryRuntimeEstimate(rows, batterySessions(rows), now); v != nil {
		t.Fatal("powered battery produced estimate")
	}
}

func TestBatteryHistoryEndpoint(t *testing.T) {
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Minute)
	for i := 0; i < 3; i++ {
		if err := s.RecordBatterySample(batteryTestSample(now.Add(time.Duration(i-2)*time.Minute), 60-i, false, false)); err != nil {
			t.Fatal(err)
		}
	}
	a := &API{Store: s}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/history?hours=24", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET history: %d %s", w.Code, w.Body.String())
	}
	var data batteryHistoryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data.Hours != 24 || len(data.Samples) != 3 || len(data.Sessions) != 1 {
		t.Fatalf("wrong response: %+v", data)
	}
	w = ttsRequest(t, a.Handler(), http.MethodGet, "/api/mupihat/history?hours=99999", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unsupported range status=%d", w.Code)
	}
}

func TestBatteryStatusPreservesUnknownDischargeCurrent(t *testing.T) {
	percent := 55
	telemetry := MuPiHATStatus{HardwareAvailable: true, BatteryPresent: true, BatteryPercent: &percent, BatteryVoltageMV: 7500, BatteryCurrentMA: 0, ExternalPower: false, LastUpdate: time.Now()}
	sample := batterySampleFromStatus(telemetry)
	if sample.CurrentMA != nil {
		t.Fatal("unsensed discharge current wrongly stored as zero")
	}
	if sample.Percent == nil || *sample.Percent != 55 {
		t.Fatalf("invalid percent: %#v", sample)
	}
}
