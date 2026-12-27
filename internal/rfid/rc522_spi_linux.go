//go:build linux

package rfid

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
)

// RC522 uses SPI mode 0 through Linux spidev (CE0/CE1). NRSTPD must be
// held HIGH at 3.3 V; the driver issues SoftReset, so no reset GPIO is
// requested. No privileged access or third-party daemon is necessary.
const (
	rc522SPIMessageIOCTL = 0x40206b00 // SPI_IOC_MESSAGE(1), struct spi_ioc_transfer (32 bytes)
	rc522SPISpeedHz      = 1_000_000
	rc522PollInterval    = 100 * time.Millisecond
	rc522CommandReg      = 0x01
	rc522ComIrqReg       = 0x04
	rc522ErrorReg        = 0x06
	rc522FIFODataReg     = 0x09
	rc522FIFOLevelReg    = 0x0A
	rc522BitFramingReg   = 0x0D
	rc522ModeReg         = 0x11
	rc522TxControlReg    = 0x14
	rc522TxASKReg        = 0x15
	rc522TModeReg        = 0x2A
	rc522TPrescalerReg   = 0x2B
	rc522TReloadRegH     = 0x2C
	rc522TReloadRegL     = 0x2D
	rc522VersionReg      = 0x37
)

var errRC522NoCard = errors.New("rc522: no ISO14443-A card")
var errRC522Collision = errors.New("rc522: collision or invalid anticollision data")

// Kernel UAPI: linux/spi/spidev.h. sizeof(spi_ioc_transfer) = 32 bytes.
type rc522SPITransfer struct {
	TxBuf, RxBuf uint64
	Len, SpeedHz uint32
	DelayUsecs   uint16
	BitsPerWord  uint8
	CsChange     uint8
	TxNBits      uint8
	RxNBits      uint8
	WordDelay    uint8
	Pad          uint8
}

// RC522SPIReader implements the shared Reader contract. The reader is
// explicitly chosen in admin; it does not probe unrelated SPI devices.
type RC522SPIReader struct {
	removal                    removalWatch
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

func NewRC522SPIReader(readerID, devicePath, name string, debounceWindow time.Duration) (*RC522SPIReader, error) {
	if devicePath != "/dev/spidev0.0" && devicePath != "/dev/spidev0.1" {
		return nil, fmt.Errorf("rc522: unsupported SPI path %q (only SPI0 CE0/CE1)", devicePath)
	}
	fd, err := unix.Open(devicePath, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("rc522: open SPI device %q: %w", devicePath, err)
	}
	r := &RC522SPIReader{
		readerID: readerID, devicePath: devicePath, name: name, fd: fd,
		debouncer: NewDebouncer(debounceWindow), events: make(chan TagEvent, 8),
		done: make(chan struct{}), loopExited: make(chan struct{}),
		status: ReaderStatusConnected,
	}
	if err := r.initialize(); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("rc522: initialize %s: %w", devicePath, err)
	}
	go r.readLoop()
	return r, nil
}

func (r *RC522SPIReader) Info() ReaderInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReaderInfo{
		ReaderID: r.readerID, ReportsRemoval: true, Type: ReaderTypeRC522SPI, DevicePath: r.devicePath,
		Name: r.name, Status: r.status, LastTagUID: r.lastTagUID, LastSeenAt: r.lastSeenAt,
	}
}

func (r *RC522SPIReader) Events() <-chan TagEvent { return r.events }

func (r *RC522SPIReader) Close() error {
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

func (r *RC522SPIReader) transfer(tx []byte) ([]byte, error) {
	if len(tx) == 0 {
		return nil, nil
	}
	rx := make([]byte, len(tx))
	t := rc522SPITransfer{
		TxBuf: uint64(uintptr(unsafe.Pointer(&tx[0]))),
		RxBuf: uint64(uintptr(unsafe.Pointer(&rx[0]))),
		Len:   uint32(len(tx)), SpeedHz: rc522SPISpeedHz, BitsPerWord: 8,
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(r.fd), rc522SPIMessageIOCTL, uintptr(unsafe.Pointer(&t)))
	runtime.KeepAlive(tx)
	runtime.KeepAlive(rx)
	if errno != 0 {
		return nil, fmt.Errorf("spidev transfer: %w", errno)
	}
	return rx, nil
}

func (r *RC522SPIReader) writeRegister(reg, value byte) error {
	_, err := r.transfer([]byte{(reg << 1) & 0x7e, value})
	return err
}

func (r *RC522SPIReader) readRegister(reg byte) (byte, error) {
	b, err := r.transfer([]byte{((reg << 1) & 0x7e) | 0x80, 0})
	if err != nil {
		return 0, err
	}
	return b[1], nil
}

func (r *RC522SPIReader) initialize() error {
	version, err := r.readRegister(rc522VersionReg)
	if err != nil {
		return err
	}
	if version == 0 || version == 0xff {
		return fmt.Errorf("no MFRC522 chip responded (VersionReg=0x%02X); check wiring, 3.3 V and SPI", version)
	}
	if err := r.writeRegister(rc522CommandReg, 0x0f); err != nil {
		return err
	} // SoftReset
	time.Sleep(50 * time.Millisecond)
	for _, setting := range [][2]byte{
		{rc522TModeReg, 0x8d}, {rc522TPrescalerReg, 0x3e},
		{rc522TReloadRegH, 0x00}, {rc522TReloadRegL, 0x1e},
		{rc522TxASKReg, 0x40}, {rc522ModeReg, 0x3d},
	} {
		if err := r.writeRegister(setting[0], setting[1]); err != nil {
			return err
		}
	}
	v, err := r.readRegister(rc522TxControlReg)
	if err != nil {
		return err
	}
	return r.writeRegister(rc522TxControlReg, v|0x03) // antenna ON
}

// transceive sends an ISO14443-A frame; lastBits=7 is required for REQA.
// The MFRC522 internal timer bounds hardware commands, and a host deadline
// ensures a disconnected card never creates an unbounded busy-loop.
func (r *RC522SPIReader) transceive(payload []byte, lastBits byte) ([]byte, error) {
	for _, p := range [][2]byte{
		{rc522CommandReg, 0x00}, {rc522ComIrqReg, 0x7f},
		{rc522FIFOLevelReg, 0x80}, {rc522BitFramingReg, lastBits & 0x07},
	} {
		if err := r.writeRegister(p[0], p[1]); err != nil {
			return nil, err
		}
	}
	for _, b := range payload {
		if err := r.writeRegister(rc522FIFODataReg, b); err != nil {
			return nil, err
		}
	}
	if err := r.writeRegister(rc522CommandReg, 0x0c); err != nil {
		return nil, err
	}
	if err := r.writeRegister(rc522BitFramingReg, (lastBits&0x07)|0x80); err != nil {
		return nil, err
	}
	defer r.writeRegister(rc522BitFramingReg, lastBits&0x07)

	deadline := time.Now().Add(30 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-r.done:
			return nil, errReaderClosed
		default:
		}
		irq, err := r.readRegister(rc522ComIrqReg)
		if err != nil {
			return nil, err
		}
		if irq&0x30 != 0 {
			break
		}
		if irq&0x01 != 0 {
			return nil, errRC522NoCard
		}
		time.Sleep(400 * time.Microsecond)
	}
	irq, err := r.readRegister(rc522ComIrqReg)
	if err != nil {
		return nil, err
	}
	if irq&0x30 == 0 {
		return nil, errRC522NoCard
	}
	errBits, err := r.readRegister(rc522ErrorReg)
	if err != nil {
		return nil, err
	}
	if errBits&0x1b != 0 {
		return nil, errRC522Collision
	}
	n, err := r.readRegister(rc522FIFOLevelReg)
	if err != nil {
		return nil, err
	}
	if n == 0 || n > 64 {
		return nil, errRC522NoCard
	}
	out := make([]byte, n)
	for i := range out {
		out[i], err = r.readRegister(rc522FIFODataReg)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// crcA implements ISO14443-A CRC (initial value 0x6363), transmitted LSB
// first. Select commands use a byte-aligned frame with this checksum.
func rc522CRCA(data []byte) [2]byte {
	crc := uint16(0x6363)
	for _, b := range data {
		x := b ^ byte(crc)
		x ^= x << 4
		crc = (crc >> 8) ^ (uint16(x) << 8) ^ (uint16(x) << 3) ^ (uint16(x) >> 4)
	}
	return [2]byte{byte(crc), byte(crc >> 8)}
}

// rc522ReadUID is separable from the SPI transport for hardware-free tests.
// Anti-collision covers 4-, 7- and 10-byte ISO14443A UIDs (CL1..CL3),
// checks BCC and SELECT/SAK CRC and never treats a cascade tag as UID data.
func rc522ReadUID(exchange func([]byte, byte) ([]byte, error)) (string, error) {
	atqa, err := exchange([]byte{0x26}, 7) // REQA
	if err != nil {
		return "", err
	}
	if len(atqa) != 2 {
		return "", errRC522NoCard
	}

	var uid []byte
	for _, level := range []byte{0x93, 0x95, 0x97} {
		b, err := exchange([]byte{level, 0x20}, 0)
		if err != nil {
			return "", err
		}
		if len(b) != 5 || b[0]^b[1]^b[2]^b[3] != b[4] {
			return "", errRC522Collision
		}
		frame := []byte{level, 0x70, b[0], b[1], b[2], b[3], b[4]}
		c := rc522CRCA(frame)
		frame = append(frame, c[0], c[1])
		sak, err := exchange(frame, 0)
		if err != nil {
			return "", err
		}
		if len(sak) != 3 || rc522CRCA(sak[:1]) != [2]byte{sak[1], sak[2]} {
			return "", errRC522Collision
		}
		more := sak[0]&0x04 != 0
		if more {
			if b[0] != 0x88 || level == 0x97 {
				return "", errRC522Collision
			}
			uid = append(uid, b[1:4]...)
		} else {
			if b[0] == 0x88 {
				return "", errRC522Collision
			}
			uid = append(uid, b[0:4]...)
			return strings.ToUpper(hex.EncodeToString(uid)), nil
		}
	}
	return "", errRC522Collision
}

func (r *RC522SPIReader) readLoop() {
	defer close(r.events)
	defer close(r.loopExited)
	ticker := time.NewTicker(rc522PollInterval)
	defer ticker.Stop()
	presentUID := ""
	missed := 0
	ioErrors := 0
	for {
		select {
		case <-r.done:
			return
		case <-ticker.C:
			uid, err := rc522ReadUID(r.transceive)
			if errors.Is(err, errRC522NoCard) || errors.Is(err, errRC522Collision) {
				missed++
				if missed >= 2 {
					presentUID = ""
				}
				if errors.Is(err, errRC522Collision) {
					r.removal.unclear()
				} else if !r.removal.emitRemoval(r.readerID, r.debouncer, r.events, r.done) {
					return
				}
				continue
			}
			if err != nil {
				r.removal.unclear()
				ioErrors++
				if ioErrors >= 5 {
					r.mu.Lock()
					r.status = ReaderStatusDisconnected
					r.mu.Unlock()
					return
				}
				continue
			}
			ioErrors, missed = 0, 0
			now := time.Now()
			r.mu.Lock()
			r.lastTagUID, r.lastSeenAt = uid, now
			r.mu.Unlock()
			r.removal.seen(uid)
			if uid == presentUID {
				continue
			}
			presentUID = uid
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
}

// ReportRemovals implements RemovalReporter.
func (r *RC522SPIReader) ReportRemovals(wanted func() bool) { r.removal.report(wanted) }
