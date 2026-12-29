package blereader

import (
	"context"
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"mupibox/internal/rfid"
)

var testKey = []byte("0123456789abcdef-test")

// The vectors come from make_mac of Classic's bridge (mupi-ble-nfc-bridge.py).
const (
	putOneShot  = "010102577104a1b2c3d4e5f687478d88" // seq 513, ISO 14443
	putPresence = "010202567904a1b2c3d4e5f6abf60887" // seq 514
	gone        = "010302567d04a1b2c3d4e5f6d5479c5c" // seq 515
	putICODE    = "01ffff648ae00401501234567884a80150"
)

func payload(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseClassicPayloads(t *testing.T) {
	for in, want := range map[string]Announcement{
		putOneShot: {513, 87, 1, "04A1B2C3D4E5F6"},
		gone:       {515, 86, 13, "04A1B2C3D4E5F6"},
		putICODE:   {65535, 100, 10, "E004015012345678"},
	} {
		if a, ok := Parse(payload(t, in), testKey); !ok || a != want {
			t.Fatal(in, a, ok)
		}
	}
	good := payload(t, putOneShot)
	for name, bad := range map[string][]byte{
		"cut": good[:len(good)-2], "long": append(payload(t, putOneShot), 0),
		"mac": append(good[:len(good)-1:len(good)-1], good[len(good)-1]^1), "version": append([]byte{2}, good[1:]...), "empty": nil,
	} {
		if _, ok := Parse(bad, testKey); ok {
			t.Fatal(name, "accepted")
		}
	}
	if _, ok := Parse(good, []byte("another key of sixteen")); ok {
		t.Fatal("wrong key accepted")
	}
}

func TestTracker(t *testing.T) {
	tr := &tracker{}
	now := time.Unix(1000, 0)
	a := func(seq uint16, flags byte, uid string) []event {
		return tr.feed(Announcement{Seq: seq, Flags: flags, UID: uid}, now)
	}
	is := func(got []event, want ...event) {
		t.Helper()
		if !reflect.DeepEqual(got, want) && (len(got) != 0 || len(want) != 0) {
			t.Fatal(got, want)
		}
	}
	put, away := event{uid: "AA"}, event{"AA", true}
	is(a(1, 9, "AA"), put)
	is(a(1, 9, "AA")) // heard again
	now = now.Add(10 * time.Second)
	is(a(2, 9, "AA")) // sign of life
	is(tr.tick(now.Add(20 * time.Second)))
	is(tr.tick(now.Add(26*time.Second)), away)
	is(a(3, 9, "AA"), put)
	is(a(4, 13, "AA"), away)
	is(a(5, 13, "AA"))
	// Nothing could be heard: the wait starts again.
	is(a(6, 9, "AA"), put)
	tr.resume(now.Add(time.Hour))
	is(tr.tick(now.Add(time.Hour + time.Second)))
	// One-shot: every put is a card, and it is never taken away.
	is(a(7, 1, "AA"), put)
	is(a(8, 1, "AA"), put)
	is(tr.tick(now.Add(5 * time.Hour)))
	// Only the last 16 counters are remembered; a restarted reader may
	// start anywhere.
	for i := range 16 {
		a(uint16(100+i), 1, "BB")
	}
	is(a(1, 1, "AA"), put)
}

func TestCheckKey(t *testing.T) {
	if CheckKey("0123456789abcdef") != nil {
		t.Fatal("good key refused")
	}
	for _, bad := range []string{"", "short", SampleKey, "0123456789abcde\n", `0123456789abcde"`} {
		if CheckKey(bad) == nil {
			t.Fatal("accepted:", bad)
		}
	}
}

func TestWantedRemovalsAreDelivered(t *testing.T) {
	r := &Reader{events: make(chan rfid.TagEvent, 4)}
	for _, wanted := range []bool{false, true} {
		r.ReportRemovals(func() bool { return wanted })
		r.deliver(context.Background(), []event{{"AA", true}})
		if len(r.events) != map[bool]int{false: 0, true: 1}[wanted] {
			t.Fatal(wanted, len(r.events))
		}
	}
	if e := <-r.events; !e.Removed || e.TagUID != "AA" {
		t.Fatal(e)
	}
}
