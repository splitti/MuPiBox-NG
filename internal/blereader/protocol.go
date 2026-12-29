// Package blereader receives the cards of the wireless reader of MuPiBox
// Classic (ESP32 with PN5180, tools/ble-reader, MIT, Copyright
// MuPiBox.de). The radio format is the same, so a reader that is already flashed
// works unchanged.
package blereader

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// CompanyID marks the manufacturer data of the reader.
const CompanyID = 0xFFFF

const (
	flagGone     = 0x04
	flagPresence = 0x08
	// Without news for this long a card that reports itself counts as gone:
	// 2.5 times the heartbeat of the firmware.
	goneAfter = 25 * time.Second
	// SampleKey is the placeholder in the firmware's config.h.
	SampleKey = "CHANGE-ME-0123456789abcdef"
)

// CheckKey accepts the shared text of config.h.
func CheckKey(key string) error {
	switch {
	case key == SampleKey:
		return errors.New("choose a key of your own, not the sample of the firmware")
	case len(key) < 16 || len(key) > 128:
		return errors.New("the key needs 16 to 128 characters")
	case strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r > '~' || r == '"' || r == '\\' }):
		return errors.New("the key may only contain plain characters without quotes")
	}
	return nil
}

// Announcement is one signed message of the reader.
type Announcement struct {
	Seq     uint16
	Battery int
	Flags   byte
	UID     string
}

// Parse reads the manufacturer data after the company id. ok is false when it
// is not ours or the signature is wrong.
//
//	version(1)=1 | seq(2, LE) | battery(1) | uidLen<<4|flags(1) | uid | mac(4)
func Parse(payload, key []byte) (Announcement, bool) {
	if len(payload) < 5+1+4 || payload[0] != 1 || len(key) == 0 {
		return Announcement{}, false
	}
	n := int(payload[4] >> 4)
	if n < 1 || n > 10 || len(payload) != 5+n+4 {
		return Announcement{}, false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(payload[:5+n])
	if !hmac.Equal(mac.Sum(nil)[:4], payload[5+n:]) {
		return Announcement{}, false
	}
	return Announcement{
		Seq: binary.LittleEndian.Uint16(payload[1:3]), Battery: int(payload[3]), Flags: payload[4] & 0x0F,
		UID: strings.ToUpper(hex.EncodeToString(payload[5 : 5+n])),
	}, true
}

// event is what the box is told: a card was put on, or taken away.
type event struct {
	uid     string
	removed bool
}

// tracker turns announcements into events. Every announcement is heard many
// times; the counter tells them apart.
type tracker struct {
	seen     []uint16 // the last counters
	uid      string   // the card that lies on a reader in presence mode
	presence bool     // the last announcement came from presence mode
	alive    time.Time
}

func (t *tracker) feed(a Announcement, now time.Time) []event {
	for _, s := range t.seen {
		if s == a.Seq {
			return nil
		}
	}
	// The firmware starts at a random counter, so only repeats are refused.
	if t.seen = append(t.seen, a.Seq); len(t.seen) > 16 {
		t.seen = t.seen[1:]
	}
	t.presence = a.Flags&flagPresence != 0
	switch {
	case a.Flags&flagGone != 0:
		if t.uid != a.UID {
			return nil
		}
		t.uid = ""
		return []event{{a.UID, true}}
	case !t.presence:
		// Announced once when put on; nobody will say when it leaves.
		t.uid = ""
		return []event{{uid: a.UID}}
	case t.uid == a.UID: // a sign of life
		t.alive = now
		return nil
	}
	t.uid, t.alive = a.UID, now
	return []event{{uid: a.UID}}
}

// resume restarts the wait after a time in which nothing could be heard.
func (t *tracker) resume(now time.Time) { t.alive = now }

func (t *tracker) tick(now time.Time) []event {
	if t.uid == "" || now.Sub(t.alive) <= goneAfter {
		return nil
	}
	uid := t.uid
	t.uid = ""
	return []event{{uid, true}}
}
