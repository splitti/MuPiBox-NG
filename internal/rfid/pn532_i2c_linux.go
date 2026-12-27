//go:build linux

package rfid

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

const (
	i2cSlaveIOCTL = 0x0703 // I2C_SLAVE; never the _FORCE variant
	pn532Address  = 0x24
)

// pn532I2C: every read starts with a status byte (bit 0 = ready), and the
// chip simply does not answer its address while it is busy or asleep.
type pn532I2C struct{ fd int }

func NewPN532I2CReader(readerID, devicePath, name string, debounceWindow time.Duration) (*PN532BusReader, error) {
	if devicePath != "/dev/i2c-1" {
		return nil, fmt.Errorf("pn532: unsupported I2C path %q (only I2C1)", devicePath)
	}
	fd, err := unix.Open(devicePath, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("pn532: open I2C device %q: %w", devicePath, err)
	}
	if err := unix.IoctlSetInt(fd, i2cSlaveIOCTL, pn532Address); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("pn532: select I2C address: %w", err)
	}
	return startPN532(ReaderTypePN532I2C, &pn532I2C{fd}, readerID, devicePath, name, debounceWindow)
}

func (r *pn532I2C) close() error { return unix.Close(r.fd) }

// wakeChip: addressing the chip wakes it; that first byte may go unanswered.
func (r *pn532I2C) wakeChip() error {
	_, _ = unix.Write(r.fd, []byte{0x00})
	return nil
}

func (r *pn532I2C) writeFrame(frame []byte) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if _, err = unix.Write(r.fd, frame); err == nil {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("pn532: I2C write: %w", err)
}

func (r *pn532I2C) readFrame(timeout time.Duration, done <-chan struct{}) ([]byte, bool, error) {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, pn532SPIReadLength+1)
	for {
		// One byte per poll: the charger shares this bus.
		if n, err := unix.Read(r.fd, buf[:1]); err == nil && n == 1 && buf[0]&0x01 != 0 {
			n, err = unix.Read(r.fd, buf)
			if err == nil && n > 1 && buf[0]&0x01 != 0 {
				return parsePN532SPIFrame(buf[1:n])
			}
		}
		if !time.Now().Before(deadline) {
			return nil, false, errPN532Timeout
		}
		select {
		case <-done:
			return nil, false, errReaderClosed
		case <-time.After(10 * time.Millisecond):
		}
	}
}
