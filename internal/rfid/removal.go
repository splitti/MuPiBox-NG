package rfid

import (
	"sync/atomic"
	"time"
)

// RemovalDelay is how long a chip reader must see nothing before a card
// counts as lifted. A single missed poll is normal (an MFRC522 skips every
// other one for a selected card).
const RemovalDelay = time.Second

// RemovalReporter is implemented by readers that can tell that a card left
// the antenna. Keyboard readers cannot. wanted is asked once per lifted
// card; while it says no, the reader behaves as if it could not tell.
type RemovalReporter interface {
	ReportRemovals(wanted func() bool)
}

// removalWatch is owned by a reader's read loop; only wanted is set from
// outside.
type removalWatch struct {
	wanted atomic.Pointer[func() bool]
	uid    string
	since  time.Time
}

// emitRemoval sends the removal when the card has been gone long enough. It
// reports false when the reader is closing.
func (w *removalWatch) emitRemoval(readerID string, debouncer *Debouncer, events chan<- TagEvent, done <-chan struct{}) bool {
	now := time.Now()
	uid, ok := w.absent(now)
	if !ok {
		return true
	}
	debouncer.Forget(readerID, uid)
	select {
	case events <- TagEvent{ReaderID: readerID, TagUID: uid, At: now, Removed: true}:
		return true
	case <-done:
		return false
	}
}

func (w *removalWatch) report(wanted func() bool) { w.wanted.Store(&wanted) }

// seen: a card answered. Another card simply takes the place; the reader is
// not empty in between.
func (w *removalWatch) seen(uid string) { w.uid, w.since = uid, time.Time{} }

// unclear: a timeout or error says nothing about the card.
func (w *removalWatch) unclear() { w.since = time.Time{} }

// absent records a clean "no card" answer and returns the UID once, when the
// reader has been empty for RemovalDelay and removals are wanted.
func (w *removalWatch) absent(now time.Time) (string, bool) {
	if w.uid == "" {
		return "", false
	}
	if w.since.IsZero() {
		w.since = now
		return "", false
	}
	if now.Sub(w.since) < RemovalDelay {
		return "", false
	}
	uid := w.uid
	w.uid, w.since = "", time.Time{}
	wanted := w.wanted.Load()
	if wanted == nil || *wanted == nil || !(*wanted)() {
		return "", false
	}
	return uid, true
}
