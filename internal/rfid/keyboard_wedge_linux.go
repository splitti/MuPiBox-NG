package rfid

import (
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"mupibox/internal/wakeup"
)

// evEventSize is sizeof(struct input_event) on a 64-bit Linux kernel
// (struct timeval{int64 sec; int64 usec} + uint16 type + uint16 code +
// int32 value = 24 bytes). Both the test-host (amd64) and the Pi 3/4/5
// target (arm64) are 64-bit, so this single layout covers every platform
// MuPiBox-NG runs on -- there is no 32-bit target (see CLAUDE.md's
// ARM64-only policy). Real hardware still needs to confirm the actual
// byte stream from a Neuftech reader matches this decode (see the Phase 6
// report's open hardware items).
const evEventSize = 24
const evKey = 1 // struct input_event.type == EV_KEY

// errReaderClosed is returned by readFullCancellable exactly when the
// wakeup fd (not the device fd) reported readiness -- i.e. Close() was
// called. It never means the device itself errored.
var errReaderClosed = fmt.Errorf("rfid reader closed")

// HIDKeyboardWedgeReader reads raw evdev key events from one
// /dev/input/eventN device, decodes them with WedgeDecoder, and emits
// debounced TagEvents. It never reads any other device than the one it
// was explicitly constructed for (see NewHIDKeyboardWedgeReader) -- the
// admin portal's reader detection step only lists candidates; opening one
// always requires an explicit reader_id chosen by the admin (see
// docs "kein Zugriff auf normale Tastaturen abgreifen").
type HIDKeyboardWedgeReader struct {
	readerID   string
	devicePath string
	name       string

	// fd is a raw file descriptor, deliberately NOT wrapped in an *os.File
	// (see the package-level note in chardev_linux.go for why). It is
	// closed exactly once, by this reader's own readLoop goroutine after
	// that goroutine has itself observed wake and stopped touching fd --
	// never by Close() directly. This is what makes the shutdown path
	// fd-reuse-safe: no other goroutine ever calls unix.Close(fd) while a
	// poll/read on fd could still be in flight.
	fd        int
	wake      *wakeup.Wakeup
	debouncer *Debouncer
	events    chan TagEvent

	mu         sync.Mutex
	status     ReaderStatus
	lastTagUID string
	lastSeenAt time.Time

	closeOnce  sync.Once
	done       chan struct{}
	loopExited chan struct{}
}

// NewHIDKeyboardWedgeReader opens devicePath (an evdev character device,
// e.g. /dev/input/event7) and starts reading it in a background goroutine.
// The returned reader owns the file descriptor; Close releases it exactly
// once. debounceWindow <= 0 uses DefaultDebounceWindow.
func NewHIDKeyboardWedgeReader(readerID, devicePath, name string, debounceWindow time.Duration) (*HIDKeyboardWedgeReader, error) {
	fd, err := unix.Open(devicePath, unix.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("open rfid reader device %q: %w", devicePath, err)
	}
	wake, err := wakeup.New()
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("create wakeup eventfd for %q: %w", devicePath, err)
	}
	r := &HIDKeyboardWedgeReader{
		readerID: readerID, devicePath: devicePath, name: name,
		fd: fd, wake: wake, debouncer: NewDebouncer(debounceWindow),
		events: make(chan TagEvent, 8), status: ReaderStatusConnected,
		done: make(chan struct{}), loopExited: make(chan struct{}),
	}
	go r.readLoop()
	return r, nil
}

func (r *HIDKeyboardWedgeReader) Info() ReaderInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReaderInfo{
		ReaderID: r.readerID, Type: ReaderTypeHIDKeyboardWedge, DevicePath: r.devicePath,
		Name: r.name, Status: r.status, LastTagUID: r.lastTagUID, LastSeenAt: r.lastSeenAt,
	}
}

func (r *HIDKeyboardWedgeReader) Events() <-chan TagEvent { return r.events }

// Close signals the read loop to stop (via the wakeup eventfd, never by
// closing the device fd itself -- see fd's doc comment) and waits for it
// to actually exit before releasing the device fd and the eventfd. Safe
// to call more than once (e.g. once explicitly by the admin "disconnect
// reader" action and once more during shutdown) -- the second call is a
// no-op. Returns promptly: a genuinely blocked poll(2) wakes on the
// eventfd write immediately, no polling interval to wait out.
func (r *HIDKeyboardWedgeReader) Close() error {
	var err error
	r.closeOnce.Do(func() {
		close(r.done)
		_ = r.wake.Signal()
		<-r.loopExited // wait until readLoop has stopped touching fd
		err = unix.Close(r.fd)
		if wakeErr := r.wake.Close(); err == nil {
			err = wakeErr
		}
		r.mu.Lock()
		r.status = ReaderStatusDisconnected
		r.mu.Unlock()
	})
	return err
}

func (r *HIDKeyboardWedgeReader) readLoop() {
	defer close(r.events)
	defer close(r.loopExited)
	var decoder WedgeDecoder
	buf := make([]byte, evEventSize)
	for {
		if _, err := readFullCancellable(r.fd, r.wake, buf); err != nil {
			r.mu.Lock()
			r.status = ReaderStatusDisconnected
			r.mu.Unlock()
			return
		}
		evType := binary.LittleEndian.Uint16(buf[16:18])
		evCode := binary.LittleEndian.Uint16(buf[18:20])
		evValue := int32(binary.LittleEndian.Uint32(buf[20:24]))
		if evType != evKey {
			continue
		}
		uid, complete := decoder.Feed(evCode, isKeyDown(evValue))
		if !complete {
			continue
		}
		normalized := NormalizeTagUID(uid)
		if normalized == "" {
			continue
		}
		now := time.Now()
		r.mu.Lock()
		r.lastTagUID = normalized
		r.lastSeenAt = now
		r.mu.Unlock()
		if !r.debouncer.Allow(r.readerID, normalized, now) {
			continue
		}
		select {
		case r.events <- TagEvent{ReaderID: r.readerID, TagUID: normalized, At: now}:
		case <-r.done:
			return
		}
	}
}

// readFullCancellable reads exactly len(buf) bytes from fd, polling fd
// and wake.FD() together with an infinite timeout -- no artificial poll
// interval or CPU cost while idle, since wake's eventfd guarantees a
// prompt, deterministic wakeup on Close() instead of relying on a bounded
// re-check interval. The device fd itself is never closed by anything
// other than the caller's own goroutine (see HIDKeyboardWedgeReader.fd's
// doc comment) -- this function only ever reads it, never closes it,
// which is what makes the shutdown path free of the fd-reuse hazard a
// cross-goroutine unix.Close(deviceFD) would risk.
func readFullCancellable(fd int, wake *wakeup.Wakeup, buf []byte) (int, error) {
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
			return total, errReaderClosed
		}
		if pfds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return total, fmt.Errorf("rfid reader device closed or errored")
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
			return total, fmt.Errorf("unexpected EOF reading rfid device")
		}
		total += read
	}
	return total, nil
}
