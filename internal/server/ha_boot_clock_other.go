//go:build !linux

package server

import (
	"errors"
	"time"
)

// kernelBootClock is only available on Linux; elsewhere HA poweroff timers
// are refused.
func kernelBootClock() (time.Duration, error) {
	return 0, errors.New("CLOCK_BOOTTIME is not available on this platform")
}
