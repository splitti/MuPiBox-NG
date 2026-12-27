package rfid

import (
	"testing"
	"time"
)

func TestRemovalNeedsContinuousAbsence(t *testing.T) {
	w := &removalWatch{}
	w.report(func() bool { return true })
	at := time.Unix(1000, 0)
	w.seen("AA")
	// Every other poll misses, as with an MFRC522.
	for i := 0; i < 40; i++ {
		at = at.Add(100 * time.Millisecond)
		if i%2 == 0 {
			w.seen("AA")
		} else if uid, ok := w.absent(at); ok {
			t.Fatalf("flicker reported as removal of %s", uid)
		}
	}
	w.seen("AA")
	w.absent(at)
	w.unclear() // a timeout restarts the wait
	if _, ok := w.absent(at.Add(2 * RemovalDelay)); ok {
		t.Fatal("removal reported across an error")
	}
	if _, ok := w.absent(at.Add(3*RemovalDelay - time.Millisecond)); ok {
		t.Fatal("removal reported too early")
	}
	uid, ok := w.absent(at.Add(3 * RemovalDelay))
	if !ok || uid != "AA" {
		t.Fatalf("removal = %q %v", uid, ok)
	}
	if _, ok := w.absent(at.Add(10 * RemovalDelay)); ok {
		t.Fatal("removal reported twice")
	}
}

func TestRemovalOfSwappedCardNamesTheLastOne(t *testing.T) {
	w := &removalWatch{}
	w.report(func() bool { return true })
	at := time.Unix(1000, 0)
	w.seen("AA")
	w.seen("BB")
	w.absent(at)
	if uid, ok := w.absent(at.Add(RemovalDelay)); !ok || uid != "BB" {
		t.Fatalf("removal = %q %v", uid, ok)
	}
}

func TestRemovalSilentUnlessWanted(t *testing.T) {
	for name, w := range map[string]*removalWatch{"unset": {}, "off": {}} {
		if name == "off" {
			w.report(func() bool { return false })
		}
		w.seen("AA")
		at := time.Unix(1000, 0)
		w.absent(at)
		if _, ok := w.absent(at.Add(RemovalDelay)); ok {
			t.Fatalf("%s: removal reported", name)
		}
	}
}
