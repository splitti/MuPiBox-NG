//go:build linux

package server

import "syscall"

// kernelClockSynced reports whether a time service currently disciplines the
// clock. adjtimex with no mode set only reads and needs no privilege.
func kernelClockSynced() bool {
	const timeError = 5
	var value syscall.Timex
	state, err := syscall.Adjtimex(&value)
	return err == nil && state != timeError
}
