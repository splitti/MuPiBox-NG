//go:build linux

package rfid

// PN5180 (NXP) over SPI0 with the BUSY and RST lines: ISO 14443 A and
// ISO 15693 (ICODE/SLIX tags). The chip handling is ported from the
// MuPiBox Classic NFC extension (extensions/nfc/pn5180.py, MIT licence,
// Copyright MuPiBox.de). The chip's EEPROM is only ever read.

import (
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"mupibox/internal/gpio"
)

const (
	// Default wiring of BUSY and RST, the Classic manual's suggestion.
	PN5180DefaultBusyPin  = 25
	PN5180DefaultResetPin = 23

	pn5180SPISpeedHz = 1_000_000
	pn5180Interval   = 150 * time.Millisecond

	pn5180WriteRegister        = 0x00
	pn5180WriteRegisterOrMask  = 0x01
	pn5180WriteRegisterAndMask = 0x02
	pn5180ReadRegister         = 0x04
	pn5180ReadEEPROM           = 0x07
	pn5180SendData             = 0x09
	pn5180ReadData             = 0x0A
	pn5180LoadRFConfig         = 0x11
	pn5180RFOn                 = 0x16
	pn5180RFOff                = 0x17

	pn5180SystemConfig = 0x00
	pn5180IRQStatus    = 0x02
	pn5180IRQClear     = 0x03
	pn5180CRCRx        = 0x12
	pn5180RxStatus     = 0x13
	pn5180CRCTx        = 0x19
	pn5180RFStatus     = 0x1D

	pn5180IRQRx           = 1 << 0
	pn5180IRQIdle         = 1 << 2
	pn5180IRQTxRFOff      = 1 << 8
	pn5180IRQTxRFOn       = 1 << 9
	pn5180IRQGeneralError = 1 << 17

	pn5180EEPROMProduct  = 0x10
	pn5180EEPROMFirmware = 0x12

	pn5180WaitTransmit = 1
)

// errPN5180Damaged: something answered, but not readably. It says nothing
// about whether the card is still there.
var errPN5180Damaged = errors.New("pn5180: damaged answer")

// pn5180Wires is the SPI bus and the two lines; tests put a model there.
type pn5180Wires interface {
	transfer(tx []byte) ([]byte, error)
	busy() (bool, error)
	setReset(high bool) error
	close() error
}

// PN5180Reader implements Reader and RemovalReporter.
type PN5180Reader struct {
	removal                    removalWatch
	readerID, devicePath, name string
	wires                      pn5180Wires
	mode                       byte // RF setup in the chip: 'a', 'v' or 0
	debouncer                  *Debouncer
	events                     chan TagEvent
	done, loopExited           chan struct{}
	closeOnce                  sync.Once

	mu         sync.Mutex
	status     ReaderStatus
	lastTagUID string
	lastSeenAt time.Time
}

// NewPN5180Reader opens the chip on SPI0 CE0/CE1 with BUSY and RST on the
// given BCM pins (0 means the default).
func NewPN5180Reader(readerID, devicePath, name, gpioChip string, busyPin, resetPin int, debounceWindow time.Duration) (*PN5180Reader, error) {
	if devicePath != "/dev/spidev0.0" && devicePath != "/dev/spidev0.1" {
		return nil, fmt.Errorf("pn5180: unsupported SPI path %q (only SPI0 CE0/CE1)", devicePath)
	}
	if busyPin == 0 {
		busyPin = PN5180DefaultBusyPin
	}
	if resetPin == 0 {
		resetPin = PN5180DefaultResetPin
	}
	wires, err := openPN5180Wires(devicePath, gpioChip, busyPin, resetPin)
	if err != nil {
		return nil, err
	}
	return startPN5180(wires, readerID, devicePath, name, debounceWindow)
}

// startPN5180 resets the chip and starts reading; it owns the wires.
func startPN5180(wires pn5180Wires, readerID, devicePath, name string, debounceWindow time.Duration) (*PN5180Reader, error) {
	r := &PN5180Reader{
		readerID: readerID, devicePath: devicePath, name: name, wires: wires,
		debouncer: NewDebouncer(debounceWindow), events: make(chan TagEvent, 8),
		done: make(chan struct{}), loopExited: make(chan struct{}),
		status: ReaderStatusConnected,
	}
	if err := r.initialize(); err != nil {
		_ = wires.close()
		return nil, fmt.Errorf("pn5180: initialize %s: %w", devicePath, err)
	}
	go r.readLoop()
	return r, nil
}

func (r *PN5180Reader) Info() ReaderInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReaderInfo{ReaderID: r.readerID, ReportsRemoval: true, Type: ReaderTypePN5180SPI,
		DevicePath: r.devicePath, Name: r.name, Status: r.status,
		LastTagUID: r.lastTagUID, LastSeenAt: r.lastSeenAt}
}

func (r *PN5180Reader) Events() <-chan TagEvent { return r.events }

func (r *PN5180Reader) Close() error {
	var err error
	r.closeOnce.Do(func() {
		close(r.done)
		<-r.loopExited
		if r.mode != 0 {
			_ = r.rfOff()
		}
		err = r.wires.close()
		r.mu.Lock()
		r.status = ReaderStatusDisconnected
		r.mu.Unlock()
	})
	return err
}

// ReportRemovals implements RemovalReporter.
func (r *PN5180Reader) ReportRemovals(wanted func() bool) { r.removal.report(wanted) }

// -- handshake: a frame is only sent while BUSY is low; after each one the
// chip raises BUSY while it works.

func (r *PN5180Reader) waitBusy(high bool, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		level, err := r.wires.busy()
		if err != nil {
			return false, err
		}
		if level == high {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		time.Sleep(200 * time.Microsecond)
	}
}

func (r *PN5180Reader) waitReady() error {
	ready, err := r.waitBusy(false, 500*time.Millisecond)
	if err == nil && !ready {
		err = errors.New("pn5180: BUSY stays high (check BUSY, RST, 5 V and 3.3 V)")
	}
	return err
}

func (r *PN5180Reader) frameDone() error {
	time.Sleep(500 * time.Microsecond)
	// The busy phase may be over before it is seen.
	if _, err := r.waitBusy(true, 5*time.Millisecond); err != nil {
		return err
	}
	return r.waitReady()
}

// command sends one frame and, with answer > 0, clocks the answer out.
func (r *PN5180Reader) command(send []byte, answer int) ([]byte, error) {
	if err := r.waitReady(); err != nil {
		return nil, err
	}
	if _, err := r.wires.transfer(send); err != nil {
		return nil, err
	}
	if err := r.frameDone(); err != nil {
		return nil, err
	}
	if answer == 0 {
		return nil, nil
	}
	idle := make([]byte, answer)
	for i := range idle {
		idle[i] = 0xFF
	}
	data, err := r.wires.transfer(idle)
	if err != nil {
		return nil, err
	}
	return data, r.frameDone()
}

func (r *PN5180Reader) register(op, reg byte, value uint32) error {
	_, err := r.command([]byte{op, reg, byte(value), byte(value >> 8), byte(value >> 16), byte(value >> 24)}, 0)
	return err
}

func (r *PN5180Reader) readRegister(reg byte) (uint32, error) {
	d, err := r.command([]byte{pn5180ReadRegister, reg}, 4)
	if err != nil {
		return 0, err
	}
	return uint32(d[0]) | uint32(d[1])<<8 | uint32(d[2])<<16 | uint32(d[3])<<24, nil
}

func (r *PN5180Reader) waitIRQ(mask uint32, timeout time.Duration) (uint32, error) {
	deadline := time.Now().Add(timeout)
	for {
		irq, err := r.readRegister(pn5180IRQStatus)
		if err != nil || irq&mask != 0 {
			return irq, err
		}
		if time.Now().After(deadline) {
			return 0, nil
		}
		time.Sleep(time.Millisecond)
	}
}

func (r *PN5180Reader) initialize() error {
	if err := r.wires.setReset(false); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)
	if err := r.wires.setReset(true); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	r.mode = 0
	if err := r.waitReady(); err != nil {
		return err
	}
	irq, err := r.waitIRQ(pn5180IRQIdle, 500*time.Millisecond)
	if err != nil {
		return err
	}
	if irq&pn5180IRQIdle == 0 {
		return errors.New("pn5180: no idle report after reset (check MISO, MOSI, SCK, NSS and power)")
	}
	// All zeros or all ones means nobody answers on the bus.
	for _, address := range []byte{pn5180EEPROMFirmware, pn5180EEPROMProduct} {
		version, err := r.command([]byte{pn5180ReadEEPROM, address, 2}, 2)
		if err != nil {
			return err
		}
		if (version[0] == 0 && version[1] == 0) || (version[0] == 0xFF && version[1] == 0xFF) {
			return errors.New("pn5180: the chip does not answer (check MISO, MOSI, SCK, NSS and power)")
		}
	}
	return nil
}

func (r *PN5180Reader) rfOff() error {
	if err := r.register(pn5180WriteRegister, pn5180IRQClear, pn5180IRQTxRFOff); err != nil {
		return err
	}
	if _, err := r.command([]byte{pn5180RFOff, 0}, 0); err != nil {
		return err
	}
	if _, err := r.waitIRQ(pn5180IRQTxRFOff, 100*time.Millisecond); err != nil {
		return err
	}
	return r.register(pn5180WriteRegister, pn5180IRQClear, pn5180IRQTxRFOff)
}

// use sets the RF part up for one card standard; the field is off meanwhile.
func (r *PN5180Reader) use(mode byte) error {
	if r.mode == mode {
		return nil
	}
	if r.mode != 0 {
		r.mode = 0
		if err := r.rfOff(); err != nil {
			return err
		}
	}
	tx, rx := byte(0x00), byte(0x80) // ISO 14443 A, 106 kbit/s
	if mode == 'v' {
		tx, rx = 0x0D, 0x8D // ISO 15693, ASK 100 %, 26 kbit/s
	}
	if _, err := r.command([]byte{pn5180LoadRFConfig, tx, rx}, 0); err != nil {
		return err
	}
	if err := r.register(pn5180WriteRegister, pn5180IRQClear, pn5180IRQTxRFOn); err != nil {
		return err
	}
	if _, err := r.command([]byte{pn5180RFOn, 0}, 0); err != nil {
		return err
	}
	irq, err := r.waitIRQ(pn5180IRQTxRFOn, 100*time.Millisecond)
	if err != nil {
		return err
	}
	if irq&pn5180IRQTxRFOn == 0 {
		return errors.New("pn5180: the RF field does not come up")
	}
	if err := r.register(pn5180WriteRegister, pn5180IRQClear, pn5180IRQTxRFOn); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond) // ISO 14443 asks for 5 ms before the first command
	r.mode = mode
	return nil
}

func (r *PN5180Reader) crc(on bool) error {
	for _, reg := range []byte{pn5180CRCRx, pn5180CRCTx} {
		var err error
		if on {
			err = r.register(pn5180WriteRegisterOrMask, reg, 1)
		} else {
			err = r.register(pn5180WriteRegisterAndMask, reg, 0xFFFFFFFE)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// exchange sends to the tag; nil data without an error means no answer.
func (r *PN5180Reader) exchange(data []byte, validBits byte, wait time.Duration) ([]byte, error) {
	if err := r.register(pn5180WriteRegisterAndMask, pn5180SystemConfig, 0xFFFFFFF8); err != nil { // idle ...
		return nil, err
	}
	if err := r.register(pn5180WriteRegisterOrMask, pn5180SystemConfig, 3); err != nil { // ... then transceive
		return nil, err
	}
	state, err := r.readRegister(pn5180RFStatus)
	if err != nil {
		return nil, err
	}
	if (state>>24)&0x07 != pn5180WaitTransmit {
		return nil, errors.New("pn5180: the chip is not ready to send")
	}
	if err := r.register(pn5180WriteRegister, pn5180IRQClear, 0xFFFFFFFF); err != nil {
		return nil, err
	}
	if _, err := r.command(append([]byte{pn5180SendData, validBits}, data...), 0); err != nil {
		return nil, err
	}
	irq, err := r.waitIRQ(pn5180IRQRx|pn5180IRQGeneralError, wait)
	if err != nil {
		return nil, err
	}
	if irq&pn5180IRQRx == 0 {
		return nil, nil
	}
	status, err := r.readRegister(pn5180RxStatus)
	if err != nil {
		return nil, err
	}
	length := int(status & 0x1FF)
	if length == 0 || status&0x30000 != 0 {
		return nil, errPN5180Damaged
	}
	return r.command([]byte{pn5180ReadData, 0}, length)
}

// pollA looks for an ISO 14443 A card; "" without an error means none.
func (r *PN5180Reader) pollA() (string, error) {
	if err := r.use('a'); err != nil {
		return "", err
	}
	if err := r.crc(false); err != nil {
		return "", err
	}
	const wait = 15 * time.Millisecond
	// WUPA wakes idle and halted tags, so a card we halted answers again.
	atqa, err := r.exchange([]byte{0x52}, 7, wait)
	if err != nil || atqa == nil {
		return "", err
	}
	if len(atqa) != 2 {
		return "", errPN5180Damaged
	}
	var uid []byte
	for _, level := range []byte{0x93, 0x95, 0x97} {
		if err := r.crc(false); err != nil {
			return "", err
		}
		part, err := r.exchange([]byte{level, 0x20}, 0, wait)
		if err != nil {
			return "", err
		}
		if len(part) != 5 || part[0]^part[1]^part[2]^part[3] != part[4] {
			return "", errPN5180Damaged
		}
		if err := r.crc(true); err != nil {
			return "", err
		}
		sak, err := r.exchange(append([]byte{level, 0x70}, part...), 0, wait)
		if err != nil {
			return "", err
		}
		if len(sak) < 1 {
			return "", errPN5180Damaged
		}
		if part[0] == 0x88 { // cascade tag: the UID continues on the next level
			uid = append(uid, part[1:4]...)
		} else {
			uid = append(uid, part[0:4]...)
		}
		if sak[0]&0x04 == 0 {
			// Halt it; there is no answer to that.
			if _, err := r.exchange([]byte{0x50, 0x00}, 0, 4*time.Millisecond); err != nil && !errors.Is(err, errPN5180Damaged) {
				return "", err
			}
			return strings.ToUpper(hex.EncodeToString(uid)), nil
		}
	}
	return "", errPN5180Damaged
}

// pollV looks for an ISO 15693 tag. Its UID is sent least significant byte
// first and written the other way round, as Classic stored it.
func (r *PN5180Reader) pollV() (string, error) {
	if err := r.use('v'); err != nil {
		return "", err
	}
	answer, err := r.exchange([]byte{0x26, 0x01, 0x00}, 0, 30*time.Millisecond)
	if err != nil || answer == nil {
		return "", err
	}
	if len(answer) < 10 || answer[0]&0x01 != 0 {
		return "", errPN5180Damaged
	}
	uid := make([]byte, 8)
	for i := range uid {
		uid[i] = answer[9-i]
	}
	return strings.ToUpper(hex.EncodeToString(uid)), nil
}

// poll tries the standard that answered last first.
func (r *PN5180Reader) poll(preferred *byte) (string, error) {
	modes := []byte{'a', 'v'}
	if *preferred == 'v' {
		modes = []byte{'v', 'a'}
	}
	var unclear error
	for _, mode := range modes {
		var uid string
		var err error
		if mode == 'a' {
			uid, err = r.pollA()
		} else {
			uid, err = r.pollV()
		}
		switch {
		case errors.Is(err, errPN5180Damaged):
			unclear = err
		case err != nil:
			return "", err
		case uid != "":
			*preferred = mode
			return uid, nil
		}
	}
	return "", unclear
}

func (r *PN5180Reader) readLoop() {
	defer close(r.events)
	defer close(r.loopExited)
	preferred := byte('a')
	presentUID := ""
	missed, errorsInRow := 0, 0
	ticker := time.NewTicker(pn5180Interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-ticker.C:
		}
		uid, err := r.poll(&preferred)
		if errors.Is(err, errPN5180Damaged) {
			r.removal.unclear()
			continue
		}
		if err != nil {
			r.removal.unclear()
			if errorsInRow++; errorsInRow < 5 {
				continue
			}
			if r.initialize() != nil {
				r.mu.Lock()
				r.status = ReaderStatusDisconnected
				r.mu.Unlock()
				return
			}
			errorsInRow, presentUID = 0, ""
			continue
		}
		errorsInRow = 0
		if uid == "" {
			if missed++; missed >= 3 {
				presentUID = ""
			}
			if !r.removal.emitRemoval(r.readerID, r.debouncer, r.events, r.done) {
				return
			}
			continue
		}
		missed = 0
		r.removal.seen(uid)
		if uid == presentUID {
			continue
		}
		presentUID = uid
		now := time.Now()
		r.mu.Lock()
		r.lastTagUID, r.lastSeenAt = uid, now
		r.mu.Unlock()
		if !r.debouncer.Allow(r.readerID, uid, now) {
			continue
		}
		select {
		case r.events <- TagEvent{ReaderID: r.readerID, TagUID: uid, At: now}:
		case <-r.done:
			return
		}
	}
}

type pn5180Hardware struct {
	fd       int
	busyLine gpio.LevelLine
	rstLine  gpio.OutputLine
}

func openPN5180Wires(devicePath, gpioChip string, busyPin, resetPin int) (*pn5180Hardware, error) {
	fd, err := unix.Open(devicePath, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("pn5180: open SPI device %q: %w", devicePath, err)
	}
	if err := unix.IoctlSetInt(fd, 0x40016b01, 0); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("pn5180: set SPI mode 0: %w", err)
	}
	backend := gpio.ChardevBackend{}
	busyLine, err := backend.OpenLevelLine(gpioChip, busyPin)
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("pn5180: BUSY on GPIO %d: %w", busyPin, err)
	}
	rstLine, err := backend.OpenOutputLine(gpioChip, resetPin, true)
	if err != nil {
		_ = busyLine.Close()
		_ = unix.Close(fd)
		return nil, fmt.Errorf("pn5180: RST on GPIO %d: %w", resetPin, err)
	}
	return &pn5180Hardware{fd: fd, busyLine: busyLine, rstLine: rstLine}, nil
}

func (h *pn5180Hardware) busy() (bool, error)      { return h.busyLine.Level() }
func (h *pn5180Hardware) setReset(high bool) error { return h.rstLine.Set(high) }

func (h *pn5180Hardware) close() error {
	return errors.Join(h.rstLine.Close(), h.busyLine.Close(), unix.Close(h.fd))
}

func (h *pn5180Hardware) transfer(tx []byte) ([]byte, error) {
	rx := make([]byte, len(tx))
	t := rc522SPITransfer{TxBuf: uint64(uintptr(unsafe.Pointer(&tx[0]))),
		RxBuf: uint64(uintptr(unsafe.Pointer(&rx[0]))),
		Len:   uint32(len(tx)), SpeedHz: pn5180SPISpeedHz, BitsPerWord: 8}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(h.fd), rc522SPIMessageIOCTL, uintptr(unsafe.Pointer(&t)))
	runtime.KeepAlive(tx)
	runtime.KeepAlive(rx)
	if errno != 0 {
		return nil, fmt.Errorf("pn5180: SPI transfer: %w", errno)
	}
	return rx, nil
}
