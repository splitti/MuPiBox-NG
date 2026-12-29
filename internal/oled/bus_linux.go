//go:build linux

package oled

import (
	"fmt"

	"golang.org/x/sys/unix"
)

const i2cSlaveIOCTL = 0x0703 // I2C_SLAVE; never the _FORCE variant

type i2cBus struct{ fd int }

// OpenI2C opens the display at address 0x3C or 0x3D on I2C bus 1.
func OpenI2C(address int) (Bus, error) {
	if address != 0x3C && address != 0x3D {
		return nil, fmt.Errorf("oled: unsupported address %#x", address)
	}
	fd, err := unix.Open("/dev/i2c-1", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("oled: open I2C: %w", err)
	}
	if err := unix.IoctlSetInt(fd, i2cSlaveIOCTL, address); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("oled: select address: %w", err)
	}
	return &i2cBus{fd}, nil
}

func (b *i2cBus) Write(data []byte) error {
	n, err := unix.Write(b.fd, data)
	if err == nil && n != len(data) {
		err = fmt.Errorf("oled: short I2C write")
	}
	return err
}

func (b *i2cBus) Close() error { return unix.Close(b.fd) }
