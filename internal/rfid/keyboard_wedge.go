package rfid

// Linux evdev key codes (linux/input-event-codes.h) needed to decode a HID
// keyboard-wedge RFID reader's "typed" tag UID: digits (top row and
// numpad), A-F for hex UIDs, and Enter as the terminator. Deliberately not
// a full HID keymap -- anything else resets the in-progress buffer (see
// WedgeDecoder.Feed).
const (
	key1       = 2
	key2       = 3
	key3       = 4
	key4       = 5
	key5       = 6
	key6       = 7
	key7       = 8
	key8       = 9
	key9       = 10
	key0       = 11
	keyEnter   = 28
	keyA       = 30
	keyB       = 48
	keyC       = 46
	keyD       = 32
	keyE       = 18
	keyF       = 33
	keyKP7     = 71
	keyKP8     = 72
	keyKP9     = 73
	keyKP4     = 75
	keyKP5     = 76
	keyKP6     = 77
	keyKP1     = 79
	keyKP2     = 80
	keyKP3     = 81
	keyKP0     = 82
	keyKPEnter = 96
)

var keycodeRune = map[uint16]rune{
	key1: '1', key2: '2', key3: '3', key4: '4', key5: '5',
	key6: '6', key7: '7', key8: '8', key9: '9', key0: '0',
	keyKP1: '1', keyKP2: '2', keyKP3: '3', keyKP4: '4', keyKP5: '5',
	keyKP6: '6', keyKP7: '7', keyKP8: '8', keyKP9: '9', keyKP0: '0',
	keyA: 'A', keyB: 'B', keyC: 'C', keyD: 'D', keyE: 'E', keyF: 'F',
}

// WedgeDecoder accumulates HID keyboard-wedge key-down events into one tag
// UID, terminated by Enter. Pure and hardware-independent, so it is fully
// unit-testable without a real reader -- see keyboard_wedge_linux.go for
// the real /dev/input/eventX transport that feeds it raw evdev key codes.
type WedgeDecoder struct {
	buf []rune
}

// Feed processes one key event (its evdev keycode, and whether this is a
// key-DOWN transition -- key-up/repeat must be filtered by the caller, see
// isKeyDown). It returns the accumulated (not yet normalized -- see
// NormalizeTagUID) UID and complete=true exactly once, when Enter is
// pressed; the internal buffer is cleared immediately after, whether or
// not Enter was seen.
func (d *WedgeDecoder) Feed(keycode uint16, isKeyDown bool) (uid string, complete bool) {
	if !isKeyDown {
		return "", false
	}
	if keycode == keyEnter || keycode == keyKPEnter {
		uid = string(d.buf)
		d.buf = nil
		return uid, true
	}
	if r, ok := keycodeRune[keycode]; ok {
		if len(d.buf) < MaxTagUIDLength {
			d.buf = append(d.buf, r)
		}
		return "", false
	}
	// An unrecognized key (a modifier, or someone genuinely typing on this
	// device) resets the buffer instead of silently corrupting a UID with
	// a stray, un-decodable character.
	d.buf = nil
	return "", false
}

// evdev event.value semantics (linux/input.h): 0 = key up, 1 = key down,
// 2 = autorepeat. Autorepeat is treated the same as "not a fresh press" so
// a held key never re-appends into the buffer.
func isKeyDown(value int32) bool { return value == 1 }
