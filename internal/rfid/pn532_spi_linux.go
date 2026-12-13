//go:build linux

package rfid

import (
	"errors"
	"fmt"
	"math/bits"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	pn532SPISpeedHz    = 500_000
	pn532SPIDataWrite  = 0x01
	pn532SPIStatusRead = 0x02
	pn532SPIDataRead   = 0x03
	pn532SPIReadLength = 64 // Sufficient for ISO14443A UID and firmware replies.
)

// PN532SPIReader uses the kernel SPI0 controller directly, without wiring an
// IRQ/reset GPIO. This transport is opt-in; it never probes an arbitrary bus.
type PN532SPIReader struct {
	readerID, devicePath, name string
	fd                         int
	debouncer                  *Debouncer
	events                     chan TagEvent
	done, loopExited           chan struct{}
	closeOnce                  sync.Once

	mu         sync.Mutex
	status     ReaderStatus
	lastTagUID string
	lastSeenAt time.Time
}

func NewPN532SPIReader(readerID, devicePath, name string, debounceWindow time.Duration) (*PN532SPIReader, error) {
	if devicePath != "/dev/spidev0.0" && devicePath != "/dev/spidev0.1" {
		return nil, fmt.Errorf("pn532: unsupported SPI path %q (only SPI0 CE0/CE1)", devicePath)
	}
	fd, err := unix.Open(devicePath, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("pn532: open SPI device %q: %w", devicePath, err)
	}
	// SPI mode 0 is required. We reverse bits in software rather than relying
	// on SPI_LSB_FIRST, which is unsupported by some Raspberry Pi controllers.
	if err := unix.IoctlSetInt(fd, 0x40016b01, 0); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("pn532: set SPI mode 0: %w", err)
	}
	r := &PN532SPIReader{
		readerID: readerID, devicePath: devicePath, name: name, fd: fd,
		debouncer: NewDebouncer(debounceWindow), events: make(chan TagEvent, 8),
		done: make(chan struct{}), loopExited: make(chan struct{}),
		status: ReaderStatusConnected,
	}
	if err := r.initialize(); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("pn532: initialize %s: %w", devicePath, err)
	}
	go r.readLoop()
	return r, nil
}

func (r *PN532SPIReader) Info() ReaderInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReaderInfo{ReaderID: r.readerID, Type: ReaderTypePN532SPI,
		DevicePath: r.devicePath, Name: r.name, Status: r.status,
		LastTagUID: r.lastTagUID, LastSeenAt: r.lastSeenAt}
}
func (r *PN532SPIReader) Events() <-chan TagEvent { return r.events }
func (r *PN532SPIReader) Close() error {
	var err error
	r.closeOnce.Do(func() {
		close(r.done)
		<-r.loopExited
		err = unix.Close(r.fd)
		r.mu.Lock()
		r.status = ReaderStatusDisconnected
		r.mu.Unlock()
	})
	return err
}

// The NXP PN532 SPI protocol shifts least-significant bit first. Full-duplex
// transfers must keep chip-select asserted across the command and its bytes.
func (r *PN532SPIReader) transfer(tx []byte) ([]byte, error) {
	if len(tx) == 0 {
		return nil, nil
	}
	wireTx := make([]byte, len(tx))
	wireRx := make([]byte, len(tx))
	for i, b := range tx {
		wireTx[i] = bits.Reverse8(b)
	}
	t := rc522SPITransfer{TxBuf: uint64(uintptr(unsafe.Pointer(&wireTx[0]))),
		RxBuf: uint64(uintptr(unsafe.Pointer(&wireRx[0]))),
		Len:   uint32(len(tx)), SpeedHz: pn532SPISpeedHz, BitsPerWord: 8}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(r.fd), rc522SPIMessageIOCTL, uintptr(unsafe.Pointer(&t)))
	runtime.KeepAlive(wireTx)
	runtime.KeepAlive(wireRx)
	if errno != 0 {
		return nil, fmt.Errorf("pn532: SPI transfer: %w", errno)
	}
	for i, b := range wireRx {
		wireRx[i] = bits.Reverse8(b)
	}
	return wireRx, nil
}

func (r *PN532SPIReader) waitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-r.done:
			return errReaderClosed
		default:
		}
		status, err := r.transfer([]byte{pn532SPIStatusRead, 0})
		if err != nil {
			return err
		}
		if len(status) == 2 && status[1]&0x01 != 0 {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errPN532Timeout
}

// parsePN532SPIFrame validates a complete ACK or normal response, ignoring
// trailing clocked bytes. Extended frames are intentionally unsupported.
func parsePN532SPIFrame(raw []byte) (data []byte, ack bool, err error) {
	if len(raw) < 6 || raw[0] != 0 || raw[1] != 0 || raw[2] != 0xFF {
		return nil, false, fmt.Errorf("pn532: invalid SPI frame preamble")
	}
	if raw[3] == 0 && raw[4] == 0xFF {
		if raw[5] != 0 {
			return nil, false, fmt.Errorf("pn532: invalid ACK postamble")
		}
		return nil, true, nil
	}
	if raw[3] == 0xFF && raw[4] == 0xFF {
		return nil, false, fmt.Errorf("pn532: extended SPI frames unsupported")
	}
	if byte(raw[3]+raw[4]) != 0 || raw[3] == 0 {
		return nil, false, fmt.Errorf("pn532: invalid SPI length checksum")
	}
	size := int(raw[3])
	if size+7 > len(raw) {
		return nil, false, fmt.Errorf("pn532: truncated SPI frame")
	}
	data = raw[5 : 5+size]
	checksum := raw[5+size]
	for _, b := range data {
		checksum += b
	}
	if checksum != 0 || raw[6+size] != 0 {
		return nil, false, fmt.Errorf("pn532: invalid SPI data checksum")
	}
	return data, false, nil
}

func (r *PN532SPIReader) readFrame(timeout time.Duration) ([]byte, bool, error) {
	if err := r.waitReady(timeout); err != nil {
		return nil, false, err
	}
	tx := make([]byte, pn532SPIReadLength+1)
	tx[0] = pn532SPIDataRead
	rx, err := r.transfer(tx)
	if err != nil {
		return nil, false, err
	}
	return parsePN532SPIFrame(rx[1:])
}

func (r *PN532SPIReader) command(cmd byte, params []byte, timeout time.Duration) ([]byte, error) {
	frame := append([]byte{pn532SPIDataWrite}, pn532CommandFrame(cmd, params)...)
	if _, err := r.transfer(frame); err != nil {
		return nil, err
	}
	ackData, ack, err := r.readFrame(time.Second)
	if err != nil {
		return nil, err
	}
	if !ack || len(ackData) != 0 {
		return nil, errors.New("pn532: expected SPI ACK")
	}
	data, ack, err := r.readFrame(timeout)
	if err != nil {
		return nil, err
	}
	if ack || len(data) < 2 || data[0] != pn532PN532ToHost || data[1] != cmd+1 {
		return nil, fmt.Errorf("pn532: unexpected SPI response to 0x%02X: % X", cmd, data)
	}
	return data[2:], nil
}

func (r *PN532SPIReader) initialize() error {
	// Wake a PN532 in low-power mode before sending the first command.
	if _, err := r.transfer([]byte{0x00}); err != nil {
		return err
	}
	time.Sleep(20 * time.Millisecond)
	fw, err := r.command(0x02, nil, time.Second)
	if err != nil {
		return fmt.Errorf("GetFirmwareVersion: %w", err)
	}
	if len(fw) < 4 || fw[0] != 0x32 {
		return fmt.Errorf("unexpected PN532 firmware response % X", fw)
	}
	if _, err = r.command(0x14, []byte{0x01, 0x14, 0x01}, time.Second); err != nil {
		return fmt.Errorf("SAMConfiguration: %w", err)
	}
	// Bound the passive activation retries so no-tag scans return rather
	// than keeping the chip busy indefinitely (avoids stale ACK on polling).
	if _, err = r.command(0x32, []byte{0x05, 0xFF, 0x01, 0x01}, time.Second); err != nil {
		return fmt.Errorf("RFConfiguration passive retries: %w", err)
	}
	return nil
}

func (r *PN532SPIReader) readLoop() {
	defer close(r.events)
	defer close(r.loopExited)
	presentUID := ""
	errorsInRow := 0
	for {
		select {
		case <-r.done:
			return
		default:
		}
		payload, err := r.command(0x4A, []byte{0x01, 0x00}, 1500*time.Millisecond)
		if err != nil {
			if errors.Is(err, errReaderClosed) {
				return
			}
			errorsInRow++
			if errorsInRow < 3 {
				continue
			}
			if err = r.initialize(); err != nil {
				r.mu.Lock()
				r.status = ReaderStatusDisconnected
				r.mu.Unlock()
				return
			}
			errorsInRow = 0
			presentUID = ""
			continue
		}
		errorsInRow = 0
		uid, found, err := parsePN532ISO14443AUID(payload)
		if err != nil || !found {
			presentUID = ""
			time.Sleep(80 * time.Millisecond)
			continue
		}
		if uid == presentUID {
			time.Sleep(80 * time.Millisecond)
			continue
		}
		presentUID = uid
		now := time.Now()
		r.mu.Lock()
		r.lastTagUID = uid
		r.lastSeenAt = now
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
