// Package rfid abstracts RFID/NFC card readers behind a small, reader-
// agnostic interface so the rest of MuPiBox-NG (the shared command layer,
// the admin portal, the learn-mode workflow) never depends on a specific
// reader model. The first supported reader type is a USB HID "keyboard
// wedge" reader (e.g. the Neuftech USB RFID Reader), which presents itself
// to Linux as an ordinary USB keyboard that types the tag UID followed by
// Enter -- see keyboard_wedge.go for the pure decode logic and
// keyboard_wedge_linux.go for the real /dev/input/eventX transport.
package rfid

import (
	"strings"
	"sync"
	"time"
)

// ReaderType identifies which transport/decoding a Reader uses. Kept as a
// string (not iota) so it round-trips cleanly through JSON/SQLite and new
// types can be added without renumbering.
type ReaderType string

const (
	// ReaderTypeHIDKeyboardWedge is a reader that presents as a USB HID
	// keyboard and "types" the tag UID plus Enter (the expected mode for
	// the Neuftech reader, verified against real hardware, not assumed).
	ReaderTypeHIDKeyboardWedge ReaderType = "hid-keyboard-wedge"
	// ReaderTypePN532UART is a PN532 in HSU/UART mode, typically reached
	// through an onboard USB-to-serial bridge (e.g. CH340/CH340E).
	ReaderTypePN532UART ReaderType = "pn532-uart"
	// ReaderTypeRC522SPI supports optional MFRC522 modules on SPI0 CE0/CE1.
	ReaderTypeRC522SPI ReaderType = "rc522-spi"
	// ReaderTypePN532GPIOUART uses the Pi GPIO14/15 UART, not USB.
	ReaderTypePN532GPIOUART ReaderType = "pn532-gpio-uart"
	// ReaderTypePN532SPI uses SPI0 CE0/CE1 on GPIO8–11 or GPIO7–11.
	ReaderTypePN532SPI ReaderType = "pn532-spi"
	// ReaderTypePN532I2C uses the I2C1 pins (GPIO2/3).
	ReaderTypePN532I2C ReaderType = "pn532-i2c"
	// ReaderTypePN5180SPI reads ISO 14443 A and ISO 15693 on SPI0.
	ReaderTypePN5180SPI ReaderType = "pn5180-spi"
)

// ReaderStatus is the admin-visible connection state of one reader.
type ReaderStatus string

const (
	ReaderStatusConnected    ReaderStatus = "connected"
	ReaderStatusDisconnected ReaderStatus = "disconnected"
)

// ReaderInfo describes one detected or configured reader -- enough for the
// admin portal's RFID section to list candidates and show the currently
// selected one's live status, without ever needing raw /dev/input access
// itself (see docs "Nicht einfach global /dev/input/event* lesen").
type ReaderInfo struct {
	ReaderID   string       `json:"reader_id"`
	Type       ReaderType   `json:"type"`
	DevicePath string       `json:"device_path"`
	Name       string       `json:"name,omitempty"`
	Status     ReaderStatus `json:"status"`
	LastTagUID string       `json:"last_tag_uid,omitempty"`
	LastSeenAt time.Time    `json:"last_seen_at,omitempty"`
	// ReportsRemoval: this reader can tell that a card was lifted.
	ReportsRemoval bool `json:"reports_removal,omitempty"`
}

// TagEvent is one normalized tag read, already debounced (see Debouncer).
type TagEvent struct {
	ReaderID string
	TagUID   string
	At       time.Time
	// Removed: the card left the reader (see RemovalReporter). It shares the
	// channel with reads, so the order stays intact.
	Removed bool
	// Slot tells which of the box's readers this was, counted from 0. The
	// server sets it; a reader does not know its place.
	Slot int
}

// Reader is the minimal contract any concrete reader implementation must
// satisfy. Events must keep delivering for the lifetime of the reader;
// Close must release the underlying device file/handle exactly once and
// must be safe to call more than once.
type Reader interface {
	Info() ReaderInfo
	Events() <-chan TagEvent
	Close() error
}

// NormalizeTagUID turns whatever a reader/keyboard-wedge decoded into the
// canonical string form stored in RFIDBinding.TagUID and compared against
// on every scan: trimmed, uppercased hex-ish digits only. UIDs are always
// treated as strings, never parsed as integers (leading zeros and reader-
// specific formatting must round-trip exactly) -- see docs "UID/Token nicht
// als Integer behandeln".
func NormalizeTagUID(raw string) string {
	raw = strings.ToUpper(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range raw {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'F') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

const (
	// MaxTagUIDLength bounds untrusted input from a reader (or, in learn
	// mode, from whatever the OS decoded from the keyboard-wedge stream)
	// before it is ever persisted -- see docs "Längenlimit". 40 hex chars
	// comfortably covers every common UID length (4/7/10 byte UIDs as hex,
	// including with separators before normalization removes them) with
	// margin, without accepting arbitrarily long junk.
	MaxTagUIDLength = 40
	// DefaultDebounceWindow is the default duplicate-suppression window
	// applied to repeated reads of the same tag from the same reader (many
	// readers keep re-emitting the same UID while a card sits on the
	// antenna) -- see Debouncer.
	DefaultDebounceWindow = 1500 * time.Millisecond
)

// Debouncer suppresses repeated TagEvents for the same (reader, tag) pair
// that arrive within Window of the previous accepted one, so holding a
// card down does not trigger repeated PlayTarget calls. Safe for
// concurrent use.
type Debouncer struct {
	Window time.Duration

	mu   sync.Mutex
	last map[string]time.Time
}

// NewDebouncer returns a Debouncer using window, or DefaultDebounceWindow
// if window <= 0.
func NewDebouncer(window time.Duration) *Debouncer {
	if window <= 0 {
		window = DefaultDebounceWindow
	}
	return &Debouncer{Window: window, last: map[string]time.Time{}}
}

// Forget lets the next read of a card through, used once it was lifted.
func (d *Debouncer) Forget(readerID, tagUID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.last, readerID+"\x00"+tagUID)
}

// Allow reports whether this (readerID, tagUID) read at time at should be
// forwarded (true) or suppressed as a duplicate (false), and records at as
// the new "last accepted" time whenever it allows the read through.
func (d *Debouncer) Allow(readerID, tagUID string, at time.Time) bool {
	key := readerID + "\x00" + tagUID
	d.mu.Lock()
	defer d.mu.Unlock()
	if prev, ok := d.last[key]; ok && at.Sub(prev) < d.Window {
		return false
	}
	d.last[key] = at
	return true
}
