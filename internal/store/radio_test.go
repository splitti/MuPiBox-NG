package store

import "testing"

func TestInsertRadioStationRequiresRowIDAndStreamURL(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.InsertRadioStation("not a valid id!!", RadioStation{DisplayName: "WDR 2", StreamURL: "http://stream.example/live"}); err == nil {
		t.Fatal("expected an invalid row_id to be rejected")
	}
	if _, err := s.InsertRadioStation("row-1", RadioStation{DisplayName: "WDR 2"}); err == nil {
		t.Fatal("expected a missing stream_url to be rejected")
	}
}

func TestInsertRadioStationFallsBackNameToDisplayName(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.InsertRadioStation("row-1", RadioStation{StreamURL: "http://stream.example/live"}); err == nil {
		t.Fatal("expected an empty name and display_name to be rejected")
	}
	station, err := s.InsertRadioStation("row-1", RadioStation{Name: "WDR 2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	if station.DisplayName != "WDR 2" {
		t.Fatalf("expected display_name to fall back to name, got %q", station.DisplayName)
	}
}

func TestRadioStationCRUDRoundtrip(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	station, err := s.InsertRadioStation("row-1", RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	if station.ID == "" || station.RowID != "row-1" || station.SortOrder != 1 {
		t.Fatalf("unexpected station: %#v", station)
	}

	second, err := s.InsertRadioStation("row-1", RadioStation{Name: "wdr3", DisplayName: "WDR 3", StreamURL: "http://stream.example/live3"})
	if err != nil {
		t.Fatal(err)
	}
	if second.SortOrder != 2 {
		t.Fatalf("expected sort_order to increment across the row, got %d", second.SortOrder)
	}

	list, err := s.ListRadioStations("row-1")
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 stations, got %d, err=%v", len(list), err)
	}

	if err := s.UpdateRadioStation(station.ID, "WDR 2 Renamed", "http://stream.example/live-2"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetRadioStationByID(station.ID)
	if err != nil || !ok {
		t.Fatalf("expected the updated station to be found, ok=%v err=%v", ok, err)
	}
	if got.DisplayName != "WDR 2 Renamed" || got.StreamURL != "http://stream.example/live-2" {
		t.Fatalf("update did not apply: %#v", got)
	}

	if err := s.DeleteRadioStation(station.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.GetRadioStationByID(station.ID); err != nil || ok {
		t.Fatalf("expected the deleted station to be gone, ok=%v err=%v", ok, err)
	}
	remaining, err := s.ListRadioStations("row-1")
	if err != nil || len(remaining) != 1 {
		t.Fatalf("expected 1 remaining station after delete, got %d, err=%v", len(remaining), err)
	}
}

func TestUpdateRadioStationRejectsEmptyFieldsAndUnknownID(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	station, err := s.InsertRadioStation("row-1", RadioStation{Name: "wdr2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRadioStation(station.ID, "", "http://stream.example/live"); err == nil {
		t.Fatal("expected an empty display_name to be rejected")
	}
	if err := s.UpdateRadioStation(station.ID, "WDR 2", ""); err == nil {
		t.Fatal("expected an empty stream_url to be rejected")
	}
	if err := s.UpdateRadioStation("unknown-id", "WDR 2", "http://stream.example/live"); err == nil {
		t.Fatal("expected updating an unknown id to fail")
	}
}

func TestUpdateRadioStationArtworkPersistsCachePath(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	station, err := s.InsertRadioStation("row-1", RadioStation{Name: "wdr2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRadioStationArtwork(station.ID, "https://example.com/logo.png", "/api/artwork/abc.png"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetRadioStationByID(station.ID)
	if err != nil || !ok {
		t.Fatalf("expected station lookup to succeed, ok=%v err=%v", ok, err)
	}
	if got.ArtworkURL != "https://example.com/logo.png" || got.ArtworkCachePath != "/api/artwork/abc.png" {
		t.Fatalf("unexpected artwork fields: %#v", got)
	}
}

// TestCreateRFIDBindingAcceptsRadioStationTargetType is the schema-level
// regression test for migration 8: rfid_bindings' target_type CHECK
// constraint (added by migration 5, before radio stations existed) has to
// actually allow "radio-station", not just the Go-level
// BindableRFIDTargetType/validRFIDTargetType guards in rfid.go.
func TestCreateRFIDBindingAcceptsRadioStationTargetType(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	station, err := s.InsertRadioStation("row-1", RadioStation{Name: "wdr2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRFIDBinding("", "AABBCCDD", "radio-station", station.ID); err != nil {
		t.Fatalf("expected a radio-station rfid binding to be accepted at the schema level, got %v", err)
	}
}

func TestListAllRadioStationsSpansRows(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.InsertRadioStation("row-1", RadioStation{Name: "wdr2", StreamURL: "http://stream.example/live"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertRadioStation("row-2", RadioStation{Name: "bbc1", StreamURL: "http://stream.example/bbc"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListAllRadioStations()
	if err != nil || len(all) != 2 {
		t.Fatalf("expected 2 stations across rows, got %d, err=%v", len(all), err)
	}
}
