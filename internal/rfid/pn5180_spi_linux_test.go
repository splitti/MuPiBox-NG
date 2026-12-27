//go:build linux

package rfid

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"
)

// pn5180Model is the chip as the driver sees it: frames in, answers out.
type pn5180Model struct {
	mu      sync.Mutex
	irq     uint32
	rx      []byte
	rfSetup byte // 'a' or 'v'
	pending []byte
	cardA   []byte // 4-byte UID of an ISO 14443 A card on the antenna
	tagV    []byte // 8-byte UID, as printed
	broken  bool
	pulse   bool   // BUSY is high once after each frame
	eeprom  []byte // addresses read
}

func (m *pn5180Model) busy() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	high := m.pulse
	m.pulse = false
	return high, nil
}
func (m *pn5180Model) setReset(bool) error   { m.irq = pn5180IRQIdle; return nil }
func (m *pn5180Model) close() error          { return nil }
func (m *pn5180Model) lay(a, v []byte)       { m.mu.Lock(); m.cardA, m.tagV = a, v; m.mu.Unlock() }
func (m *pn5180Model) setBroken(broken bool) { m.mu.Lock(); m.broken = broken; m.mu.Unlock() }

func (m *pn5180Model) transfer(tx []byte) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken {
		return nil, errors.New("bus error")
	}
	m.pulse = true
	if tx[0] == 0xFF && m.pending != nil {
		out := m.pending
		m.pending = nil
		return out, nil
	}
	switch tx[0] {
	case pn5180ReadEEPROM:
		m.eeprom = append(m.eeprom, tx[1])
		m.pending = []byte{0, 4}
	case pn5180ReadRegister:
		var value uint32
		switch tx[1] {
		case pn5180IRQStatus:
			value = m.irq
		case pn5180RFStatus:
			value = pn5180WaitTransmit << 24
		case pn5180RxStatus:
			value = uint32(len(m.rx))
		}
		m.pending = []byte{byte(value), byte(value >> 8), byte(value >> 16), byte(value >> 24)}
	case pn5180WriteRegister:
		if tx[1] == pn5180IRQClear {
			m.irq &^= uint32(tx[2]) | uint32(tx[3])<<8 | uint32(tx[4])<<16 | uint32(tx[5])<<24
		}
	case pn5180LoadRFConfig:
		m.rfSetup = 'a'
		if tx[1] == 0x0D {
			m.rfSetup = 'v'
		}
	case pn5180RFOn:
		m.irq |= pn5180IRQTxRFOn
	case pn5180RFOff:
		m.irq |= pn5180IRQTxRFOff
	case pn5180SendData:
		m.rx = m.answer(tx[2:])
		if m.rx != nil {
			m.irq |= pn5180IRQRx
		}
	case pn5180ReadData:
		m.pending = bytes.Clone(m.rx)
	}
	return make([]byte, len(tx)), nil
}

func (m *pn5180Model) answer(data []byte) []byte {
	if m.rfSetup == 'v' {
		if m.tagV == nil {
			return nil
		}
		out := []byte{0, 0}
		for i := len(m.tagV) - 1; i >= 0; i-- {
			out = append(out, m.tagV[i])
		}
		return out
	}
	if m.cardA == nil {
		return nil
	}
	u := m.cardA
	switch {
	case data[0] == 0x52:
		return []byte{4, 0}
	case data[1] == 0x20:
		p := u
		if len(u) == 7 { // two cascade levels, the first led by the cascade tag
			p = []byte{0x88, u[0], u[1], u[2]}
			if data[0] == 0x95 {
				p = u[3:]
			}
		}
		return []byte{p[0], p[1], p[2], p[3], p[0] ^ p[1] ^ p[2] ^ p[3]}
	case data[1] == 0x70:
		if len(u) == 7 && data[0] == 0x93 {
			return []byte{0x04}
		}
		return []byte{0x08}
	}
	return nil // HLTA has no answer
}

func TestPN5180ReadsBothStandardsAndReportsRemoval(t *testing.T) {
	chip := &pn5180Model{}
	r, err := startPN5180(chip, "r", "/dev/spidev0.0", "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.ReportRemovals(func() bool { return true })
	wait := func(for_ time.Duration) (events []string) {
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
	short, long := 1200*time.Millisecond, RemovalDelay+1500*time.Millisecond
	chip.lay([]byte{0x04, 0xA1, 0xB2, 0xC3}, nil)
	expect(t, wait(short), "placed 04A1B2C3")
	chip.setBroken(true)
	expect(t, wait(300*time.Millisecond)) // errors are not absence
	chip.setBroken(false)
	expect(t, wait(short))
	chip.lay(nil, nil)
	expect(t, wait(long), "removed 04A1B2C3")
	chip.lay([]byte{0x04, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66}, nil)
	expect(t, wait(short), "placed 04112233445566")
	chip.lay(nil, nil)
	expect(t, wait(long), "removed 04112233445566")
	// ISO 15693: printed most significant byte first (E0...).
	chip.lay(nil, []byte{0xE0, 0x04, 0x01, 0x50, 0x12, 0x34, 0x56, 0x78})
	expect(t, wait(short), "placed E004015012345678")
	chip.lay(nil, nil)
	expect(t, wait(long), "removed E004015012345678")
	chip.mu.Lock()
	defer chip.mu.Unlock()
	if !bytes.Equal(chip.eeprom, []byte{pn5180EEPROMFirmware, pn5180EEPROMProduct}) {
		t.Fatalf("EEPROM reads = %x", chip.eeprom)
	}
}

func TestPN5180WithoutAnAnsweringChip(t *testing.T) {
	chip := &pn5180Model{broken: true}
	if _, err := startPN5180(chip, "r", "/dev/spidev0.0", "test", 0); err == nil {
		t.Fatal("a silent chip was accepted")
	}
}
