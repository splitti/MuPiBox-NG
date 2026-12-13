package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestMusicBrainzKnownDiscIDAndTrackLengths(t *testing.T) {
	// Reference: MusicBrainz official Disc ID Calculation, six-track example.
	d, err := opticalDiscFromFrames("sr0", 1, 6,
		[]int{150, 15363, 32314, 46592, 63414, 80489}, 95462)
	if err != nil {
		t.Fatal(err)
	}
	if d.DiscID != "49HHV7Eb8UKF3aQiNmu1GR8vKTY-" {
		t.Fatalf("wrong disc id: %s", d.DiscID)
	}
	if d.TrackList[0].Duration != float64(15213)/75 || d.TrackList[5].Duration != float64(14973)/75 {
		t.Fatalf("wrong track durations: %#v", d.TrackList)
	}
	other, err := opticalDiscFromFrames("sr0", 1, 6,
		[]int{150, 15363, 32314, 46592, 63414, 80490}, 95462)
	if err != nil || other.DiscID == d.DiscID {
		t.Fatal("same track count must not hide disc replacement")
	}
	for _, tc := range []struct {
		first, last int
		offsets     []int
		leadout     int
	}{
		{1, 2, []int{150, 151}, 151}, {1, 3, []int{150, 150, 333}, 1000},
		{0, 2, []int{150, 250, 350}, 450}, {1, 2, []int{150, 250, 350}, 450},
	} {
		if _, err := opticalDiscFromFrames("sr0", tc.first, tc.last, tc.offsets, tc.leadout); err == nil {
			t.Fatalf("invalid CD TOC accepted: %#v", tc)
		}
	}
}
func TestMusicBrainzMatchRequiresExactDiscAndTrackCount(t *testing.T) {
	disc := "49HHV7Eb8UKF3aQiNmu1GR8vKTY-"
	fixture := `{"releases":[
      {"id":"11111111-1111-1111-1111-111111111111","title":"Wrong","media":[{"discs":[{"id":"other"}],"tracks":[{"title":"A"},{"title":"B"}]}]},
      {"id":"22222222-2222-2222-2222-222222222222","title":" Album ","artist-credit":[{"name":"The","joinphrase":" & "},{"name":"Band"}],
       "media":[{"discs":[{"id":"49HHV7Eb8UKF3aQiNmu1GR8vKTY-"}],"tracks":[{"title":"First"},{"title":"Second"}]}]}]}`
	meta, id, err := opticalParseMusicBrainz([]byte(fixture), disc, 2)
	if err != nil || id != "22222222-2222-2222-2222-222222222222" ||
		meta.Title != "Album" || meta.Artist != "The & Band" ||
		!reflect.DeepEqual(meta.TrackTitles, []string{"First", "Second"}) {
		t.Fatalf("wrong metadata: %v %#v %q", err, meta, id)
	}
	if _, _, err := opticalParseMusicBrainz([]byte(fixture), disc, 1); err == nil {
		t.Fatal("matched a release with wrong track count")
	}
	for _, v := range []string{"http://musicbrainz.org/ws/2/discid/", "https://localhost/", "https://192.168.1.4/", "https://evil.archive.org.evil.test/a", "https://user@archive.org/a"} {
		req, _ := http.NewRequest(http.MethodGet, v, nil)
		if opticalRemoteAllowed(req.URL) {
			t.Fatalf("unexpected remote allowed: %s", v)
		}
	}
}
func TestOpticalDiscChangeGuardOnTransportAndPlay(t *testing.T) {
	api, _ := sdkTestFixture(t, []string{"optical-media"})
	api.Player = testPlayer(t)
	scanBefore, readBefore, stateBefore := scanOpticalDrives, readOpticalDisc, opticalDriveState
	t.Cleanup(func() { scanOpticalDrives = scanBefore; readOpticalDisc = readBefore; opticalDriveState = stateBefore })
	scanOpticalDrives = func() []opticalDrive { return []opticalDrive{{ID: "sr0", Name: "USB", Status: "ready"}} }
	opticalDriveState = func(string) string { return "ready" }
	offsets := []int{150, 15000, 30000}
	readOpticalDisc = func(id string) (opticalDiscInfo, error) { return opticalDiscFromFrames(id, 1, 3, offsets, 45000) }
	first, _ := readOpticalDisc("sr0")
	call := func(method, body string) int {
		t.Helper()
		rec := httptest.NewRecorder()
		api.handlePluginOpticalBridge(rec, httptest.NewRequest(http.MethodPost, "/optical", nil), method, json.RawMessage(body))
		return rec.Code
	}
	if got := call("optical.disc", `{"device":"sr0"}`); got != 200 {
		t.Fatal(got)
	}
	// No unverified disc or arbitrary drive may initiate playback.
	if got := call("optical.play", `{"device":"sr0","track":1,"discId":"wrong"}`); got != 400 {
		t.Fatal(got)
	}
	body := `{"device":"sr0","track":1,"discId":"` + first.DiscID + `"}`
	if got := call("optical.play", body); got != 200 {
		t.Fatal(got)
	}
	if !api.opticalSourceOnDevice("sr0") {
		t.Fatal("CD was not started")
	}
	offsets = []int{150, 15025, 30000}
	if got := call("optical.transport", `{"device":"sr0","discId":"`+first.DiscID+`","action":"next"}`); got != 409 {
		t.Fatal(got)
	}
	if api.opticalSourceOnDevice("sr0") {
		t.Fatal("swapped disc still playing")
	}
	if got := call("optical.drive", `{"device":"sr0","action":"unknown"}`); got != 400 {
		t.Fatal(got)
	}
	if got := call("optical.seek", `{"device":"sr0","discId":"`+first.DiscID+`","position":999999}`); got != 409 {
		// A changed disc is rejected before any seek reaches the backend.
		t.Fatal(got)
	}
	if got := call("optical.transport", `{"device":"sr0","discId":"`+first.DiscID+`","action":"stop"}`); got != 409 {
		// Already stopped is not an active source; no other media is touched.
		t.Fatal(got)
	}
}
func TestOpticalMetadataRequestIsOptionalAndCached(t *testing.T) {
	ctx := context.Background()
	disc, _ := opticalDiscFromFrames("sr0", 1, 1, []int{150}, 10000)
	// No actual network needed: verify signature validation and cache read
	// independently of the configured HTTP client.
	if !opticalMBID.MatchString(disc.DiscID) {
		t.Fatal("invalid generated MusicBrainz ID")
	}
	if _, ok := opticalCachedAlbum(strings.Repeat("x", 28)); ok {
		t.Fatal("unknown CD claimed cached")
	}
	if _, err := opticalLookupMetadata(ctx, opticalDiscInfo{DiscID: "../secrets"}); err == nil {
		t.Fatal("invalid metadata request accepted")
	}
}
