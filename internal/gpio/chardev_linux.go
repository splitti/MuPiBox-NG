package gpio

import (
	"encoding/binary"
	"fmt"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"mupibox/internal/wakeup"
)

// This file implements Backend using the Linux GPIO character-device v1
// "lineevent" ioctl (linux/gpio.h uapi, struct gpioevent_request /
// gpioevent_data). It is event-driven: GPIO_GET_LINEEVENT_IOCTL asks the
// kernel for a line and a NEW fd that a blocking Read() on delivers one
// gpioevent_data struct per edge -- there is no polling loop anywhere in
// this file, satisfying "Event-/Interrupt-basiert arbeiten, keine
// CPU-intensive Abfrage". Opening /dev/gpiochipN and reading its line
// events does not require root on a system where the device node's group
// (commonly "gpio" on DietPi/Raspberry Pi OS) includes the service user --
// no system-agent escalation is needed for this read-only path (see
// docs "Root-Rechte vermeiden").
//
// The exact byte layout below is transcribed from the kernel UAPI header,
// not verified against a running Pi in this LXC (no gpiochip device
// exists here) -- this is an explicit open item for the Phase 6 hardware
// acceptance step, exactly like the BQ25792 I2C register map was in
// Phase 4.

const (
	// gpioEventRequestSize is sizeof(struct gpioevent_request):
	//   __u32 lineoffset; __u32 handleflags; __u32 eventflags;
	//   char consumer_label[32]; int fd;
	// = 4+4+4+32+4 = 48 bytes, no padding (every field is 4-byte aligned
	// and the struct's own alignment requirement is 4 bytes).
	gpioEventRequestSize = 48
	// gpioGetLineEventIOCTL = _IOWR(0xB4, 0x04, struct gpioevent_request):
	// dir=3 (READ|WRITE) << 30 | size=48 << 16 | type=0xB4 << 8 | nr=0x04.
	gpioGetLineEventIOCTL = (3 << 30) | (gpioEventRequestSize << 16) | (0xB4 << 8) | 0x04

	gpioHandleRequestInput        = 1 << 0
	gpioHandleRequestOutput       = 1 << 1
	gpioHandleRequestActiveLow    = 1 << 2
	gpioHandleRequestBiasPullUp   = 1 << 5
	gpioHandleRequestBiasPullDown = 1 << 6
	gpioHandleRequestBiasDisable  = 1 << 7
	gpioEventRequestRisingEdge    = 1 << 0
	gpioEventRequestFallingEdge   = 1 << 1
	gpioEventRequestBothEdges     = gpioEventRequestRisingEdge | gpioEventRequestFallingEdge
	gpioEventDataSize             = 16 // struct gpioevent_data{u64 timestamp; u32 id} padded to 8-byte alignment
	gpioHandleRequestSize         = 364
	gpioHandleDataSize            = 64
	gpioGetLineHandleIOCTL        = (3 << 30) | (gpioHandleRequestSize << 16) | (0xB4 << 8) | 0x03
	gpioGetLineValuesIOCTL        = (3 << 30) | (gpioHandleDataSize << 16) | (0xB4 << 8) | 0x08
	gpioSetLineValuesIOCTL        = (3 << 30) | (gpioHandleDataSize << 16) | (0xB4 << 8) | 0x09
	gpioEventEventIDRisingEdge    = 0x01
	gpioEventEventIDFallingEdge   = 0x02
)

// errLineClosed is returned by readFullGPIO exactly when the wakeup fd
// (not the device fd) reported readiness -- i.e. Close() was called. It
// never means the GPIO line itself errored.
var errLineClosed = fmt.Errorf("gpio line closed")

// ChardevBackend is the real Backend for a Linux gpiochip character
// device, e.g. "/dev/gpiochip0" on a Pi 3/4/5.
type ChardevBackend struct{}

// OpenOutputLine requests one GPIO as a digital output. Fan PWM is generated
// by FanManager in userspace so this primitive only needs deterministic
// HIGH/LOW writes and a safe Close.
func (ChardevBackend) OpenOutputLine(chipPath string, offset int, initial bool) (OutputLine, error) {
	chip, err := os.OpenFile(chipPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open gpio chip %q: %w", chipPath, err)
	}
	defer chip.Close()

	req := make([]byte, gpioHandleRequestSize)
	binary.LittleEndian.PutUint32(req[0:4], uint32(offset))
	binary.LittleEndian.PutUint32(req[256:260], uint32(gpioHandleRequestOutput))
	if initial {
		req[260] = 1
	}
	copy(req[324:356], []byte("mupibox-ng-output\x00"))
	binary.LittleEndian.PutUint32(req[356:360], 1)
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, chip.Fd(), uintptr(gpioGetLineHandleIOCTL), uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		return nil, fmt.Errorf("gpio output ioctl on %q offset %d: %w", chipPath, offset, errno)
	}
	return &chardevOutputLine{fd: int(binary.LittleEndian.Uint32(req[360:364]))}, nil
}

type chardevOutputLine struct {
	mu     sync.Mutex
	fd     int
	closed bool
}

func (l *chardevOutputLine) Set(value bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return errLineClosed
	}
	data := make([]byte, gpioHandleDataSize)
	if value {
		data[0] = 1
	}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(l.fd), uintptr(gpioSetLineValuesIOCTL), uintptr(unsafe.Pointer(&data[0]))); errno != 0 {
		return fmt.Errorf("set gpio output: %w", errno)
	}
	return nil
}

func (l *chardevOutputLine) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	return unix.Close(l.fd)
}

func (ChardevBackend) OpenInputLine(chipPath string, offset int, pull PullMode, activeLow bool) (Line, error) {
	chip, err := os.OpenFile(chipPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open gpio chip %q: %w", chipPath, err)
	}
	defer chip.Close()

	req := make([]byte, gpioEventRequestSize)
	binary.LittleEndian.PutUint32(req[0:4], uint32(offset))
	handleFlags := uint32(gpioHandleRequestInput)
	if activeLow {
		handleFlags |= gpioHandleRequestActiveLow
	}
	switch pull {
	case PullUp:
		handleFlags |= gpioHandleRequestBiasPullUp
	case PullDown:
		handleFlags |= gpioHandleRequestBiasPullDown
	case PullNone:
		handleFlags |= gpioHandleRequestBiasDisable
	}
	binary.LittleEndian.PutUint32(req[4:8], handleFlags)
	binary.LittleEndian.PutUint32(req[8:12], uint32(gpioEventRequestBothEdges))
	copy(req[12:44], []byte("mupibox-ng\x00"))
	// req[44:48] (the fd field) is filled in by the kernel on success.

	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, chip.Fd(), uintptr(gpioGetLineEventIOCTL), uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		return nil, fmt.Errorf("gpio line event ioctl on %q offset %d: %w", chipPath, offset, errno)
	}
	eventFD := int(binary.LittleEndian.Uint32(req[44:48]))

	wake, err := wakeup.New()
	if err != nil {
		_ = unix.Close(eventFD)
		return nil, fmt.Errorf("create wakeup eventfd for %q offset %d: %w", chipPath, offset, err)
	}
	line := &chardevLine{
		fd: eventFD, wake: wake, events: make(chan Edge, 8),
		done: make(chan struct{}), loopExited: make(chan struct{}),
	}
	go line.readLoop()
	return line, nil
}

type chardevLine struct {
	// fd is a raw file descriptor, deliberately not wrapped in an *os.File:
	// this eventFD is never opened O_NONBLOCK, so Go's runtime does not
	// register it with the netpoller and a plain os.File.Read would not be
	// reliably interrupted by another goroutine's Close (confirmed by a
	// hanging regression test before this fix). fd is closed exactly once,
	// by this line's own readLoop goroutine after that goroutine has
	// itself observed wake and stopped touching fd -- never directly by
	// Close(). This is what makes the shutdown path fd-reuse-safe.
	fd     int
	wake   *wakeup.Wakeup
	fdMu   sync.Mutex // serializes value reads with final fd close
	events chan Edge

	closeOnce  sync.Once
	done       chan struct{}
	loopExited chan struct{}
}

func (l *chardevLine) Edges() <-chan Edge { return l.events }

// Close signals the read loop to stop via the wakeup eventfd (never by
// closing fd itself) and waits for it to actually exit before releasing
// fd and the eventfd. Safe to call more than once; returns promptly, no
// polling interval to wait out.
func (l *chardevLine) Close() error {
	var err error
	l.closeOnce.Do(func() {
		close(l.done)
		_ = l.wake.Signal()
		<-l.loopExited
		l.fdMu.Lock()
		err = unix.Close(l.fd)
		l.fdMu.Unlock()
		if wakeErr := l.wake.Close(); err == nil {
			err = wakeErr
		}
	})
	return err
}

func (l *chardevLine) readLoop() {
	defer close(l.events)
	defer close(l.loopExited)
	buf := make([]byte, gpioEventDataSize)
	for {
		if _, err := readFullGPIO(l.fd, l.wake, buf); err != nil {
			return
		}
		id := binary.LittleEndian.Uint32(buf[8:12])
		pressed, valid := pressedForEdge(id)
		if !valid {
			continue
		}
		select {
		case l.events <- Edge{Pressed: pressed, At: time.Now()}:
		case <-l.done:
			return
		}
	}
}

// pressedForEdge decodes logical edges. The GPIO v1 kernel API already
// applies GPIOHANDLE_REQUEST_ACTIVE_LOW to both edge IDs and line values.
// A logical rising edge is always a press, including physical HIGH->LOW
// on an active-low input. Never invert the event a second time.
func pressedForEdge(eventID uint32) (pressed, valid bool) {
	switch eventID {
	case gpioEventEventIDRisingEdge:
		return true, true
	case gpioEventEventIDFallingEdge:
		return false, true
	default:
		return false, false
	}
}

// Pressed checks the current logical input using the existing event fd.
// This is only used during volume auto-repeat, not while idle.
func (l *chardevLine) Pressed() (bool, error) {
	l.fdMu.Lock()
	defer l.fdMu.Unlock()
	select {
	case <-l.done:
		return false, errLineClosed
	default:
	}
	var data [gpioHandleDataSize]byte
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(l.fd), uintptr(gpioGetLineValuesIOCTL), uintptr(unsafe.Pointer(&data[0]))); errno != 0 {
		return false, fmt.Errorf("get gpio input value: %w", errno)
	}
	return data[0] != 0, nil
}

// readFullGPIO reads exactly len(buf) bytes from fd, polling fd and
// wake.FD() together with an infinite timeout -- no artificial poll
// interval or CPU cost while idle (a button can sit unpressed for hours),
// since wake's eventfd guarantees a prompt, deterministic wakeup on
// Close() instead of relying on a bounded re-check interval. fd itself is
// never closed by anything other than the caller's own goroutine (see
// chardevLine.fd's doc comment).
func readFullGPIO(fd int, wake *wakeup.Wakeup, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		pfds := []unix.PollFd{
			{Fd: int32(fd), Events: unix.POLLIN},
			wake.PollFD(),
		}
		if _, err := unix.Poll(pfds, -1); err != nil {
			if err == unix.EINTR {
				continue
			}
			return total, err
		}
		if pfds[1].Revents&unix.POLLIN != 0 {
			return total, errLineClosed
		}
		if pfds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return total, fmt.Errorf("gpio line closed or errored")
		}
		if pfds[0].Revents&unix.POLLIN == 0 {
			continue // spurious wakeup; poll again
		}
		read, err := unix.Read(fd, buf[total:])
		if err != nil {
			if err == unix.EAGAIN || err == unix.EINTR {
				continue
			}
			return total, err
		}
		if read == 0 {
			return total, fmt.Errorf("unexpected EOF reading gpio line event")
		}
		total += read
	}
	return total, nil
}

// LevelLine is an input that is only ever asked for its current level.
type LevelLine interface {
	Level() (bool, error)
	Close() error
}

// OpenLevelLine requests an input without edge events, for handshake lines
// that toggle with every bus transfer and are polled.
func (ChardevBackend) OpenLevelLine(chipPath string, offset int) (LevelLine, error) {
	chip, err := os.OpenFile(chipPath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open gpio chip %q: %w", chipPath, err)
	}
	defer chip.Close()

	req := make([]byte, gpioHandleRequestSize)
	binary.LittleEndian.PutUint32(req[0:4], uint32(offset))
	binary.LittleEndian.PutUint32(req[256:260], uint32(gpioHandleRequestInput))
	copy(req[324:356], []byte("mupibox-ng-input\x00"))
	binary.LittleEndian.PutUint32(req[356:360], 1)
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, chip.Fd(), uintptr(gpioGetLineHandleIOCTL), uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		return nil, fmt.Errorf("gpio input ioctl on %q offset %d: %w", chipPath, offset, errno)
	}
	return &chardevLevelLine{chardevOutputLine{fd: int(binary.LittleEndian.Uint32(req[360:364]))}}, nil
}

// chardevLevelLine shares the handle's lifetime rules with the output line.
type chardevLevelLine struct{ chardevOutputLine }

func (l *chardevLevelLine) Level() (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false, errLineClosed
	}
	data := make([]byte, gpioHandleDataSize)
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(l.fd), uintptr(gpioGetLineValuesIOCTL), uintptr(unsafe.Pointer(&data[0]))); errno != 0 {
		return false, fmt.Errorf("get gpio input value: %w", errno)
	}
	return data[0] != 0, nil
}
