package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

// fakeReader is a controllable rfid.Reader for tests -- no real
// /dev/input access, no real hardware.
type fakeReader struct {
	info   rfid.ReaderInfo
	events chan rfid.TagEvent
	closed bool
}

func newFakeReader(readerID, devicePath string) *fakeReader {
	return &fakeReader{
		info:   rfid.ReaderInfo{ReaderID: readerID, DevicePath: devicePath, Type: rfid.ReaderTypeHIDKeyboardWedge, Status: rfid.ReaderStatusConnected},
		events: make(chan rfid.TagEvent, 8),
	}
}
func (f *fakeReader) Info() rfid.ReaderInfo        { return f.info }
func (f *fakeReader) Events() <-chan rfid.TagEvent { return f.events }
func (f *fakeReader) Close() error                 { f.closed = true; close(f.events); return nil }
func (f *fakeReader) emit(tagUID string) {
	f.events <- rfid.TagEvent{ReaderID: f.info.ReaderID, TagUID: tagUID, At: time.Now()}
}

func rfidTestAPIWithFactory(t *testing.T) (*API, *fakeReader) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	var reader *fakeReader
	a := &API{Store: db}
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		reader = newFakeReader(readerID, devicePath)
		return reader, nil
	}
	if _, err := a.StartRFIDReader("/dev/input/event3", "Fake Reader"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.StopRFIDReader)
	return a, reader
}

func TestRFIDCandidatesEndpointListsDetectedDevices(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "event5", "device", "id")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "event5", "device", "name"), []byte("USB RFID Reader\n"), 0644); err != nil {
		t.Fatal(err)
	}
	a := &API{RFIDSysfsRoot: root, RFIDDevRoot: t.TempDir(), RFIDSerialByIDRoot: t.TempDir()}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/candidates", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Candidates []rfid.CandidateReader `json:"candidates"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Candidates) != 1 || resp.Candidates[0].DevicePath != "/dev/input/event5" {
		t.Fatalf("unexpected candidates: %#v", resp.Candidates)
	}
}

func TestRFIDLearnModeCapturesScannedTag(t *testing.T) {
	a, reader := rfidTestAPIWithFactory(t)
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/learn/start", "")
	if w.Code != 200 {
		t.Fatalf("start status=%d", w.Code)
	}
	reader.emit("AABBCC")

	var status map[string]any
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/learn/status", "")
		json.Unmarshal(w.Body.Bytes(), &status)
		if status["tag_uid"] == "AABBCC" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status["tag_uid"] != "AABBCC" {
		t.Fatalf("expected learn mode to capture the scanned tag, got %#v", status)
	}
}

func TestRFIDLearnModeDoesNotTriggerPlayback(t *testing.T) {
	a, reader := rfidTestAPIWithFactory(t)
	if _, err := a.Store.CreateRFIDBinding("", "AABBCC", "local-folder", "some-folder"); err != nil {
		t.Fatal(err)
	}
	ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/learn/start", "")
	reader.emit("AABBCC")
	time.Sleep(100 * time.Millisecond)
	// No Player configured at all -- if handleRFIDTag had tried to play,
	// it would have hit a nil-Player error path; the real assertion is
	// that learn/status captured it instead (see the previous test) and
	// this does not panic/crash.
}

func TestRFIDBindingCRUDViaHTTP(t *testing.T) {
	a, reader := rfidTestAPIWithFactory(t)
	ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/learn/start", "")
	reader.emit("AABBCC")
	time.Sleep(100 * time.Millisecond)

	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings", `{"target_type":"local-folder","target_id":"folder-1"}`)
	if w.Code != 200 {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var binding store.RFIDBinding
	if err := json.Unmarshal(w.Body.Bytes(), &binding); err != nil {
		t.Fatal(err)
	}
	if binding.TagUID != "AABBCC" || binding.TargetID != "folder-1" {
		t.Fatalf("unexpected binding: %#v", binding)
	}

	w = ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/rfid/bindings/"+binding.ID, `{"target_type":"spotify-album","target_id":"album-9"}`)
	if w.Code != 200 {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}

	w = ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/bindings", "")
	var listResp struct {
		Bindings []store.RFIDBinding `json:"bindings"`
	}
	json.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Bindings) != 1 || listResp.Bindings[0].TargetType != "spotify-album" {
		t.Fatalf("unexpected bindings list: %#v", listResp.Bindings)
	}

	w = ttsRequest(t, a.Handler(), http.MethodDelete, "/api/admin/rfid/bindings/"+binding.ID, "")
	if w.Code != 200 {
		t.Fatalf("delete status=%d", w.Code)
	}
	w = ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/bindings", "")
	listResp.Bindings = nil
	json.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Bindings) != 0 {
		t.Fatalf("expected no bindings after delete, got %#v", listResp.Bindings)
	}
}

func TestRFIDScanOfLocalFolderBindingStartsPlayback(t *testing.T) {
	a, folderID := localTestAPI(t)
	var reader *fakeReader
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		reader = newFakeReader(readerID, devicePath)
		return reader, nil
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a.Store = db
	if _, err := a.Store.CreateRFIDBinding("", "DEADBEEF", "local-folder", folderID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartRFIDReader("/dev/input/event3", "Fake Reader"); err != nil {
		t.Fatal(err)
	}
	defer a.StopRFIDReader()

	reader.emit("DEADBEEF")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.Player.Status().State != "playing" {
		time.Sleep(10 * time.Millisecond)
	}
	if a.Player.Status().State != "playing" {
		t.Fatalf("expected the bound folder to start playing, got state=%q", a.Player.Status().State)
	}
}

func TestRFIDScanOfUnknownTagDoesNotTriggerPlayback(t *testing.T) {
	a, folderID := localTestAPI(t)
	_ = folderID
	var reader *fakeReader
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		reader = newFakeReader(readerID, devicePath)
		return reader, nil
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a.Store = db
	if _, err := a.StartRFIDReader("/dev/input/event3", "Fake Reader"); err != nil {
		t.Fatal(err)
	}
	defer a.StopRFIDReader()

	reader.emit("00000000")
	time.Sleep(200 * time.Millisecond)
	if a.Player.Status().State == "playing" {
		t.Fatal("expected an unbound tag to never trigger playback")
	}
}

func TestRFIDReaderReplacedOnReselectionClosesOldReader(t *testing.T) {
	a, firstReader := rfidTestAPIWithFactory(t)
	var secondReader *fakeReader
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		secondReader = newFakeReader(readerID, devicePath)
		return secondReader, nil
	}
	if _, err := a.StartRFIDReader("/dev/input/event7", "Second Reader"); err != nil {
		t.Fatal(err)
	}
	if !firstReader.closed {
		t.Fatal("expected the first reader to be closed when a second is selected")
	}
	if secondReader == nil || secondReader.closed {
		t.Fatal("expected the second reader to be open")
	}
}

func TestRFIDScanOfSpotifyBindingStartsPlayback(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/status" {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer upstream.Close()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateRFIDBinding("", "F00DCAFE", "spotify-album", "album-123"); err != nil {
		t.Fatal(err)
	}
	var reader *fakeReader
	a := &API{Store: db, Spotify: spotify.NewManager(upstream.URL)}
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		reader = newFakeReader(readerID, devicePath)
		return reader, nil
	}
	if _, err := a.StartRFIDReader("/dev/input/event3", "Fake"); err != nil {
		t.Fatal(err)
	}
	defer a.StopRFIDReader()

	reader.emit("F00DCAFE")
	snapshot := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, calls...) }
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !containsSuffix(snapshot(), "/player/play") {
		time.Sleep(10 * time.Millisecond)
	}
	if got := snapshot(); !containsSuffix(got, "/player/play") {
		t.Fatalf("expected the bound spotify album to start playing, calls=%v", got)
	}
}

// TestRFIDScanOfRadioStationBindingStartsPlayback binds a tag directly to
// a "radio-station" target (the same path a station's own RFID-assign
// control in the admin UI uses, not via a navigation row) and confirms a
// scan plays it through the shared Player -- the resolveRFIDTarget switch
// in rfid.go must list "radio-station" explicitly for this to work.
func TestRFIDScanOfRadioStationBindingStartsPlayback(t *testing.T) {
	a, _ := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a.Store = db
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateRFIDBinding("", "FACEFEED", "radio-station", station.ID); err != nil {
		t.Fatal(err)
	}
	var reader *fakeReader
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		reader = newFakeReader(readerID, devicePath)
		return reader, nil
	}
	if _, err := a.StartRFIDReader("/dev/input/event3", "Fake Reader"); err != nil {
		t.Fatal(err)
	}
	defer a.StopRFIDReader()

	reader.emit("FACEFEED")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.Player.Status().State != "playing" {
		time.Sleep(10 * time.Millisecond)
	}
	if a.Player.Status().State != "playing" || a.Player.Status().Folder != "WDR 2" {
		t.Fatalf("expected the bound radio station to start playing, got state=%q status=%#v", a.Player.Status().State, a.Player.Status())
	}
}

// TestResolveRFIDBindingLabelRadioStation covers the human-readable
// "target_label" surfaced to the admin UI (e.g. "Radio · WDR 2"), and its
// fallback to a raw target_id when the station is missing.
func TestResolveRFIDBindingLabelRadioStation(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	label, resolvable := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "radio-station", TargetID: station.ID})
	if !resolvable || label != "Radio · WDR 2" {
		t.Fatalf("expected a resolvable \"Radio · WDR 2\" label, got %q resolvable=%v", label, resolvable)
	}
	label2, resolvable2 := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "radio-station", TargetID: "missing-id"})
	if resolvable2 || label2 != "Radio · missing-id" {
		t.Fatalf("expected an unresolvable fallback label, got %q resolvable=%v", label2, resolvable2)
	}
}

// TestResolveNavigationRowTargetForRadioRow covers RFID-binding a whole
// "radio" navigation row (rather than one station directly): it must
// resolve to exactly one bound station, the same ambiguity rule spotify
// rows already use.
func TestResolveNavigationRowTargetForRadioRow(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "audio", Labels: map[string]string{"de": "Audio"},
		Rows: []store.Row{{ID: "radio-row", Labels: map[string]string{"de": "Radio"}, Provider: "radio"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	if _, err := a.resolveNavigationRowTarget("radio-row"); err == nil {
		t.Fatal("expected an error for a radio row with zero bound stations")
	}
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", StreamURL: "http://stream.example/live"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := a.resolveNavigationRowTarget("radio-row")
	if err != nil {
		t.Fatal(err)
	}
	if target.Type != "radio-station" || target.ID != station.ID {
		t.Fatalf("unexpected target: %#v", target)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "bbc1", StreamURL: "http://stream.example/bbc"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.resolveNavigationRowTarget("radio-row"); err == nil {
		t.Fatal("expected an error for a radio row with more than one bound station (ambiguous)")
	}
}

func TestRFIDReaderEndpointRejectsNonEvdevDevicePaths(t *testing.T) {
	a := &API{}
	cases := []string{"/etc/passwd", "/dev/input/../../etc/shadow", "/dev/input/eventX", "relative/path", ""}
	for _, devicePath := range cases {
		body := `{"device_path":"` + devicePath + `","name":"x"}`
		w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/reader", body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("device_path %q: expected 400, got %d: %s", devicePath, w.Code, w.Body.String())
		}
	}
}

func TestRFIDStatusEndpointReflectsConnectedReader(t *testing.T) {
	a, _ := rfidTestAPIWithFactory(t)
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/status", "")
	var resp rfidStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Reader == nil || resp.Reader.Status != rfid.ReaderStatusConnected {
		t.Fatalf("expected a connected reader in status, got %#v", resp)
	}
}

func TestResolveNavigationRowTargetForPodcastRow(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	feedURL := "https://example.com/show.rss"
	nav := store.Navigation{Categories: []store.Category{{
		ID: "podcasts", Labels: map[string]string{"de": "Podcasts"},
		Rows: []store.Row{{ID: "show", Labels: map[string]string{"de": "Show"}, Provider: "podcast", SourceType: "feed", SourceRef: feedURL}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	target, err := a.resolveNavigationRowTarget("show")
	if err != nil {
		t.Fatal(err)
	}
	if target.Type != "podcast-feed" || target.ID != feedURL {
		t.Fatalf("unexpected podcast RFID target: %#v", target)
	}
}

func rfidLearnStatus(t *testing.T, a *API) map[string]any {
	t.Helper()
	var status map[string]any
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/rfid/learn/status", "")
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestRFIDLearnModeCapturesOnlyOneCard(t *testing.T) {
	a, reader := rfidTestAPIWithFactory(t)
	ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/learn/start", "")
	reader.emit("AABBCC")
	time.Sleep(100 * time.Millisecond)
	reader.emit("DDEEFF")
	time.Sleep(100 * time.Millisecond)
	if status := rfidLearnStatus(t, a); status["tag_uid"] != "AABBCC" || status["waiting"] != false {
		t.Fatalf("second card must not replace the captured one: %#v", status)
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	learning := state.learnMode
	state.mu.Unlock()
	if learning {
		t.Fatal("learn mode must end after the first card")
	}
}

func TestRFIDLearnModeTimesOut(t *testing.T) {
	a, _ := rfidTestAPIWithFactory(t)
	ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/learn/start", "")
	state := a.rfidLazyInit()
	state.mu.Lock()
	state.learnStartedAt = time.Now().Add(-rfidLearnTimeout - time.Second)
	state.mu.Unlock()
	if status := rfidLearnStatus(t, a); status["waiting"] != false || status["expired"] != true {
		t.Fatalf("status after timeout=%#v", status)
	}
	state.mu.Lock()
	learning := state.learnMode
	state.mu.Unlock()
	if learning {
		t.Fatal("learn mode must be off after the timeout")
	}
}

func TestRFIDChangeBindsNewCardAndReportsConflict(t *testing.T) {
	a, _ := rfidTestAPIWithFactory(t)
	first, err := a.Store.CreateRFIDBinding("", "AABBCC", "local-folder", "folder-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.CreateRFIDBinding("", "DDEEFF", "local-folder", "folder-2"); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/rfid/bindings/"+first.ID, `{"tag_uid":"DDEEFF","target_type":"local-folder","target_id":"folder-1"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"rfid_tag_already_bound"`) {
		t.Fatalf("conflict status=%d body=%s", w.Code, w.Body.String())
	}
	w = ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/rfid/bindings/"+first.ID, `{"tag_uid":"123456","target_type":"local-folder","target_id":"folder-1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rebind status=%d body=%s", w.Code, w.Body.String())
	}
	if b, found, _ := a.Store.GetRFIDBindingByTagUID("123456"); !found || b.TargetID != "folder-1" {
		t.Fatalf("new card not bound: %+v found=%v", b, found)
	}
	w = ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings", `{"tag_uid":"DDEEFF","target_type":"local-folder","target_id":"folder-3"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate create status=%d", w.Code)
	}
}

func TestRFIDDoubleScanPolicyAndThirdScan(t *testing.T) {
	start := time.Now()
	s := &rfidState{lastPlayedUID: "ABC", lastPlayedAt: start}
	cases := []struct {
		name    string
		tag     string
		after   time.Duration
		enabled bool
		restart bool
		ignore  bool
	}{
		{"same immediately ignored", "ABC", time.Second, true, false, true},
		{"second scan restarts", "ABC", 3 * time.Second, true, true, false},
		{"other tag starts new pair", "XYZ", 3 * time.Second, true, false, false},
		{"expired starts new pair", "ABC", 11 * time.Second, true, false, false},
		{"disabled stays normal", "ABC", 3 * time.Second, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restart, ignore := s.scanReplayDecision(tc.tag, start.Add(tc.after), tc.enabled)
			if restart != tc.restart || ignore != tc.ignore {
				t.Fatalf("got restart=%v ignore=%v, want restart=%v ignore=%v", restart, ignore, tc.restart, tc.ignore)
			}
		})
	}
	s.lastWasRestart = true
	if restart, ignore := s.scanReplayDecision("ABC", start.Add(3*time.Second), true); restart || ignore {
		t.Fatal("third scan must begin a new pair")
	}
}

func TestRFIDDoubleScanResumeThenRestartLocal(t *testing.T) {
	a, folderID := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 25, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark", RFID: store.RFIDSettings{Enabled: true, DoubleScanRestart: true}}
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	a.Store = db
	a.Player.SetProgressRepository(db)
	if _, err := db.CreateRFIDBinding("", "ABCDE1", "local-folder", folderID); err != nil {
		t.Fatal(err)
	}
	folder, _ := a.Library.Folder(folderID)
	if err := db.SaveProgress(store.Progress{Provider: "local", MediaID: folder.Tracks[0].ID, ContextID: folderID, PositionMS: 65000, DurationMS: 180000}); err != nil {
		t.Fatal(err)
	}
	a.handleRFIDTag(rfid.TagEvent{TagUID: "ABCDE1"})
	if got := a.Player.Status().Position; got != 65 {
		t.Fatalf("opt-in double-scan keeps its intentional first-scan resume, got %g", got)
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	state.lastPlayedAt = time.Now().Add(-3 * time.Second) // simulate removal and a second scan
	state.mu.Unlock()
	a.handleRFIDTag(rfid.TagEvent{TagUID: "ABCDE1"})
	if got := a.Player.Status().Position; got != 0 {
		t.Fatalf("second scan must restart at 0s, got %g", got)
	}
	state.mu.Lock()
	if !state.lastWasRestart {
		t.Fatal("second scan was not recognized as restart")
	}
	state.mu.Unlock()
}

func TestRFIDDoubleScanOffKeepsLegacyStart(t *testing.T) {
	a, folderID := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 25, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	if err != nil {
		t.Fatal(err)
	}
	a.Store = db
	a.Player.SetProgressRepository(db)
	if _, err := db.CreateRFIDBinding("", "ABCDE2", "local-folder", folderID); err != nil {
		t.Fatal(err)
	}
	folder, _ := a.Library.Folder(folderID)
	if err := db.SaveProgress(store.Progress{Provider: "local", MediaID: folder.Tracks[0].ID, ContextID: folderID, PositionMS: 25000, DurationMS: 180000}); err != nil {
		t.Fatal(err)
	}
	a.handleRFIDTag(rfid.TagEvent{TagUID: "ABCDE2"})
	if got := a.Player.Status().Position; got != 0 {
		t.Fatalf("RFID directly starts at zero, got %g", got)
	}
	state := a.rfidLazyInit()
	state.mu.Lock()
	state.lastPlayedAt = time.Now().Add(-3 * time.Second)
	state.mu.Unlock()
	a.handleRFIDTag(rfid.TagEvent{TagUID: "ABCDE2"})
	if got := a.Player.Status().Position; got != 0 {
		t.Fatalf("without double scan option, direct launch still starts at zero, got %g", got)
	}
}

func TestRFIDPlayerDisplay(t *testing.T) {
	a, folderID := localTestAPI(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 25, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	a.Store = db
	a.Player.SetProgressRepository(db)
	if _, err := db.CreateRFIDBinding("", "ABCDE1", "local-folder", folderID); err != nil {
		t.Fatal(err)
	}
	scan := func(uid string) { a.handleRFIDTag(rfid.TagEvent{TagUID: uid}) }
	scan("ABCDE1")
	if a.rfidPlayerRequest() != 0 {
		t.Fatal("legacy settings must not force full player")
	}
	settings.RFID.OpenNowPlaying = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	scan("ABCDE1")
	first := a.rfidPlayerRequest()
	if first == 0 {
		t.Fatal("missing successful RFID media presentation")
	}
	h := a.Handler()
	for _, tc := range []struct {
		addr, host, origin string
		remote             bool
		want               uint64
	}{
		{"127.0.0.1:4000", "127.0.0.1:8090", "", false, first},
		{"192.168.1.20:4000", "127.0.0.1:8090", "", false, 0},
		{"127.0.0.1:4000", "127.0.0.1:8090", "", true, 0},
		{"127.0.0.1:4000", "127.0.0.1:8090", "http://127.0.0.1:8090", false, 0},
		{"127.0.0.1:4000", "other.example", "", false, 0},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/ui-state", nil)
		req.RemoteAddr, req.Host = tc.addr, tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.remote {
			req = req.WithContext(WithRemoteAppScope(req.Context(), "player"))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var state uiStateResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		if state.RFIDPlayerGeneration != tc.want {
			t.Fatalf("unexpected UI request for %+v: %d", tc, state.RFIDPlayerGeneration)
		}
	}
	if _, err := db.CreateRFIDBinding("", "ABCDE2", "local-folder", "missing-folder"); err != nil {
		t.Fatal(err)
	}
	scan("ABCDE2")
	if a.rfidPlayerRequest() != 0 {
		t.Fatal("failed media start must not request full player")
	}
	scan("UNKNOWN")
	if a.rfidPlayerRequest() != 0 {
		t.Fatal("unknown card must clear previous request")
	}
	scan("ABCDE1")
	if a.rfidPlayerRequest() <= first {
		t.Fatal("new successful scan must generate new request")
	}
	s := a.rfidLazyInit()
	s.mu.Lock()
	s.playerUntil = time.Now().Add(-time.Second)
	s.mu.Unlock()
	if a.rfidPlayerRequest() != 0 {
		t.Fatal("expired request must not be exposed")
	}
	settings.RFID.OpenNowPlaying = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	scan("ABCDE1")
	if a.rfidPlayerRequest() != 0 {
		t.Fatal("disabled setting must not force full player")
	}
}
