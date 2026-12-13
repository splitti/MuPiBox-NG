package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpticalQueueSourceIsolationAndTransport(t *testing.T) {
	c, b, _ := setup(t)
	invalid := []Command{
		{Action: "optical", OpticalDevice: "../sda", OpticalFirst: 1, OpticalLast: 8, OpticalTrack: 1},
		{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 0, OpticalLast: 8, OpticalTrack: 1},
		{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 1, OpticalLast: 100, OpticalTrack: 1},
		{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 1, OpticalLast: 8, OpticalTrack: 9},
	}
	for _, cmd := range invalid {
		if err := c.Execute(cmd); err == nil {
			t.Fatalf("invalid optical command accepted: %+v", cmd)
		}
	}
	if err := c.Execute(Command{Action: "optical_next"}); err == nil {
		t.Fatal("optical transport before CD start")
	}
	if err := c.Execute(Command{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 1, OpticalLast: 3, OpticalTrack: 2}); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.Index != 1 || len(st.Queue) != 3 || b.loaded != 1 || st.Queue[1].Path != "cdda:///dev/sr0/track/2" {
		t.Fatalf("invalid optical queue: %+v", st)
	}
	if err := c.Execute(Command{Action: "optical_next"}); err != nil {
		t.Fatal(err)
	}
	if c.Status().Index != 2 {
		t.Fatal("optical next did not advance")
	}
	if err := c.Execute(Command{Action: "optical_stop"}); err != nil {
		t.Fatal(err)
	}
	if c.Status().State != "stopped" {
		t.Fatal("CD did not stop")
	}
	if err := c.Execute(Command{Action: "optical_next"}); err == nil {
		t.Fatal("stopped disc accepted transport")
	}
}

func TestOpticalHardwareFieldsCannotBeSetByHTTPJSON(t *testing.T) {
	var c Command
	data := "{\"action\":\"optical\",\"optical_device\":\"sr0\",\"optical_first\":1,\"optical_last\":4,\"optical_track\":1}"
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		t.Fatal(err)
	}
	if c.OpticalDevice != "" || c.OpticalLast != 0 {
		t.Fatal("untrusted JSON supplied hardware fields")
	}
	ctrl, _, _ := setup(t)
	if err := ctrl.Execute(c); err == nil || !strings.Contains(err.Error(), "invalid optical") {
		t.Fatalf("untrusted optical command accepted: %v", err)
	}
}

func TestOpticalMetadataIsTrustedHostOnlyAndReachesNowPlaying(t *testing.T) {
	c, _, _ := setup(t)
	cmd := Command{Action: "optical", OpticalDevice: "sr0", OpticalFirst: 1, OpticalLast: 2, OpticalTrack: 1,
		OpticalAlbum: "My CD", OpticalArtist: "Group", OpticalTrackTitles: []string{"First song", "Second song"}}
	if err := c.Execute(cmd); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.Folder != "My CD" || st.Queue[0].Title != "First song" ||
		st.Queue[1].Title != "Second song" || st.Queue[1].Metadata.Artist != "Group" {
		t.Fatalf("host metadata lost: %#v", st)
	}
	var parsed Command
	if err := json.Unmarshal([]byte(`{"action":"optical","optical_album":"untrusted","optical_device":"sr0"}`), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.OpticalAlbum != "" || parsed.OpticalDevice != "" {
		t.Fatal("HTTP JSON bypassed trusted CD metadata")
	}
}
