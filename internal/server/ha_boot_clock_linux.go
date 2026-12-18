//go:build linux

package server

import (
	"time"

	"golang.org/x/sys/unix"
)

// kernelBootClock reads CLOCK_BOOTTIME: the time since this boot, including
// time spent suspended. Unlike the wall clock it does not jump when NTP
// sets the time on a Pi without RTC, and it starts again at every boot.
func kernelBootClock() (time.Duration, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0, err
	}
	return time.Duration(ts.Nano()), nil
}
