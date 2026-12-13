// Package wakeup provides a dedicated, self-signaling file descriptor
// (Linux eventfd) that lets a goroutine blocked in poll(2) on some other
// device fd be woken up deterministically by another goroutine -- without
// ever closing that device fd from outside the goroutine that owns it.
//
// The pattern this replaces (closing the device fd itself from another
// goroutine to interrupt a blocked read/poll) has a real, if narrow,
// fd-reuse hazard: between the close(2) call and the still-in-flight
// poll/read syscall actually returning, the OS is free to hand that same
// fd number to an unrelated open() elsewhere in the process, so the
// "cancelled" syscall could silently end up observing a completely
// different file. Polling a dedicated eventfd alongside the device fd and
// signaling only that eventfd avoids this entirely: the device fd is
// never touched until the owning goroutine's poll/read loop has already
// exited on its own.
package wakeup

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// Wakeup wraps one Linux eventfd. Not safe for concurrent Signal/Close
// calls with each other beyond what eventfd itself guarantees at the
// syscall level (both are simple, independent syscalls); callers that
// need idempotent Close should guard it themselves (see
// internal/rfid/keyboard_wedge_linux.go and internal/gpio/chardev_linux.go,
// both of which wrap Close in a sync.Once).
type Wakeup struct {
	fd int
}

// New creates a non-blocking eventfd starting at counter value 0.
func New() (*Wakeup, error) {
	fd, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("create eventfd: %w", err)
	}
	return &Wakeup{fd: fd}, nil
}

// FD returns the raw file descriptor to add to a poll(2) set with
// POLLIN -- see PollFD.
func (w *Wakeup) FD() int { return w.fd }

// PollFD returns the unix.PollFd entry for this eventfd, watching for
// POLLIN (i.e. "someone called Signal").
func (w *Wakeup) PollFD() unix.PollFd {
	return unix.PollFd{Fd: int32(w.fd), Events: unix.POLLIN}
}

// Signal wakes up anything currently polling this eventfd for POLLIN.
// Safe to call more than once before a poller drains it: eventfd
// coalesces writes into a running 64-bit counter rather than queuing
// them, so redundant signals never build up or block.
func (w *Wakeup) Signal() error {
	buf := [8]byte{1, 0, 0, 0, 0, 0, 0, 0} // little-endian uint64(1)
	_, err := unix.Write(w.fd, buf[:])
	if err != nil && err != unix.EAGAIN {
		return fmt.Errorf("signal eventfd: %w", err)
	}
	return nil
}

// Close releases the eventfd. The caller is responsible for ensuring
// nothing is still polling it (and for making this idempotent, e.g. via
// sync.Once, if Close can be called more than once).
func (w *Wakeup) Close() error {
	return unix.Close(w.fd)
}
