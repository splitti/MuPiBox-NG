//go:build linux

package rfid

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// scriptedPN532 answers like a chip; card is what lies on it right now:
// a last UID byte, 0 for nothing, -1 for a broken bus.
type scriptedPN532 struct {
	card    atomic.Int32
	command byte
	acked   bool
}

func (f *scriptedPN532) wakeChip() error { return nil }
func (f *scriptedPN532) close() error    { return nil }
func (f *scriptedPN532) writeFrame(frame []byte) error {
	f.command, f.acked = frame[6], false
	return nil
}
func (f *scriptedPN532) readFrame(time.Duration, <-chan struct{}) ([]byte, bool, error) {
	if !f.acked {
		f.acked = true
		return nil, true, nil
	}
	reply := []byte{pn532PN532ToHost, f.command + 1}
	switch f.command {
	case 0x02:
		return append(reply, 0x32, 1, 6, 7), false, nil
	case 0x4A:
		card := f.card.Load()
		if card < 0 {
			time.Sleep(10 * time.Millisecond)
			return nil, false, errors.New("bus error")
		}
		if card == 0 {
			return append(reply, 0), false, nil
		}
		return append(reply, 1, 1, 0, 4, 8, 4, 0xAA, 0xBB, 0xCC, byte(card)), false, nil
	}
	return reply, false, nil
}

func busTestReader(t *testing.T, debounce time.Duration, removals bool) (*PN532BusReader, *scriptedPN532) {
	t.Helper()
	chip := &scriptedPN532{}
	r, err := startPN532(ReaderTypePN532I2C, chip, "r", "/dev/i2c-1", "test", debounce)
	if err != nil {
		t.Fatal(err)
	}
	r.ReportRemovals(func() bool { return removals })
	t.Cleanup(func() { _ = r.Close() })
	return r, chip
}

// lay puts something on the chip for a while and returns what was reported.
func lay(r *PN532BusReader, chip *scriptedPN532, card int32, for_ time.Duration) (events []string) {
	chip.card.Store(card)
	end := time.After(for_)
	for {
		select {
		case ev := <-r.Events():
			kind := "placed "
			if ev.Removed {
				kind = "removed "
			}
			events = append(events, kind+ev.TagUID)
		case <-end:
			return events
		}
	}
}

func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("events = %q, want %q", got, want)
		}
	}
}

func TestPN532BusRemoval(t *testing.T) {
	r, chip := busTestReader(t, time.Minute, true)
	short, long := 300*time.Millisecond, RemovalDelay+500*time.Millisecond
	expect(t, lay(r, chip, 1, short), "placed AABBCC01")
	expect(t, lay(r, chip, 0, short)) // a short gap is no removal
	expect(t, lay(r, chip, 1, short))
	expect(t, lay(r, chip, -1, long)) // neither is a broken bus
	if r.Info().Status != ReaderStatusConnected {
		t.Fatal("scripted setup still answers, the reader must stay connected")
	}
	expect(t, lay(r, chip, 1, short))
	expect(t, lay(r, chip, 0, long), "removed AABBCC01")
	// Back within the debounce window: the removal cleared it.
	expect(t, lay(r, chip, 1, short), "placed AABBCC01")
}

func TestPN532BusWithoutRemovalActionKeepsDebouncing(t *testing.T) {
	r, chip := busTestReader(t, time.Minute, false)
	expect(t, lay(r, chip, 1, 300*time.Millisecond), "placed AABBCC01")
	expect(t, lay(r, chip, 0, RemovalDelay+500*time.Millisecond))
	expect(t, lay(r, chip, 1, 300*time.Millisecond))
}
