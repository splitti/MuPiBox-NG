//go:build linux

package rfid

import (
	"fmt"
	"math/bits"
	"runtime"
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

type pn532SPI struct{ fd int }

func NewPN532SPIReader(readerID, devicePath, name string, debounceWindow time.Duration) (*PN532BusReader, error) {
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
	return startPN532(ReaderTypePN532SPI, &pn532SPI{fd}, readerID, devicePath, name, debounceWindow)
}

func (r *pn532SPI) close() error { return unix.Close(r.fd) }

func (r *pn532SPI) wakeChip() error {
	_, err := r.transfer([]byte{0x00})
	return err
}

func (r *pn532SPI) writeFrame(frame []byte) error {
	_, err := r.transfer(append([]byte{pn532SPIDataWrite}, frame...))
	return err
}

// The NXP PN532 SPI protocol shifts least-significant bit first. Full-duplex
// transfers must keep chip-select asserted across the command and its bytes.
func (r *pn532SPI) transfer(tx []byte) ([]byte, error) {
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

func (r *pn532SPI) waitReady(timeout time.Duration, done <-chan struct{}) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-done:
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
// trailing clocked bytes. I2C frames look the same. Extended frames are intentionally unsupported.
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

func (r *pn532SPI) readFrame(timeout time.Duration, done <-chan struct{}) ([]byte, bool, error) {
	if err := r.waitReady(timeout, done); err != nil {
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
