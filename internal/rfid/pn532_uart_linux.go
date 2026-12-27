//go:build linux

package rfid

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"mupibox/internal/wakeup"
)

const (
	pn532HostToPN532 = 0xD4
	pn532PN532ToHost = 0xD5
	pn532BaudRate    = 115200
)

var errPN532Timeout = errors.New("pn532: serial timeout")

// PN532UARTReader talks to a PN532 in HSU/UART mode through a Linux serial
// device. USB-C PN532 boards with an onboard USB-to-UART bridge (commonly
// CH340/CH340E) therefore need only one USB cable and consume no GPIOs.
type PN532UARTReader struct {
	removal    removalWatch
	readerID   string
	devicePath string
	name       string
	readerType ReaderType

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

// NewPN532UARTReader opens a PN532 HSU/UART device at 115200 baud, verifies
// the chip with GetFirmwareVersion, switches the SAM into normal mode and
// starts polling ISO14443A cards (MIFARE/NTAG family) for their UID.
func NewPN532UARTReader(readerID, devicePath, name string, debounceWindow time.Duration) (*PN532UARTReader, error) {
	return newPN532UARTReader(readerID, devicePath, name, debounceWindow, ReaderTypePN532UART)
}

// NewPN532GPIOUARTReader reuses HSU UID scanning on Pi GPIO14/15.
// Disable any Linux login console bound to the selected UART first.
func NewPN532GPIOUARTReader(readerID, devicePath, name string, debounceWindow time.Duration) (*PN532UARTReader, error) {
	if devicePath != "/dev/serial0" && devicePath != "/dev/ttyAMA0" && devicePath != "/dev/ttyS0" {
		return nil, fmt.Errorf("pn532: unsupported GPIO UART path %q", devicePath)
	}
	return newPN532UARTReader(readerID, devicePath, name, debounceWindow, ReaderTypePN532GPIOUART)
}

func newPN532UARTReader(readerID, devicePath, name string, debounceWindow time.Duration, readerType ReaderType) (*PN532UARTReader, error) {
	fd, err := unix.Open(devicePath, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open PN532 serial device %q: %w", devicePath, err)
	}
	fail := func(err error) (*PN532UARTReader, error) {
		_ = unix.Close(fd)
		return nil, err
	}
	if err := configurePN532Serial(fd); err != nil {
		return fail(fmt.Errorf("configure PN532 serial device %q: %w", devicePath, err))
	}
	w, err := wakeup.New()
	if err != nil {
		return fail(fmt.Errorf("create PN532 wakeup eventfd: %w", err))
	}
	r := &PN532UARTReader{
		readerID: readerID, devicePath: devicePath, name: name, readerType: readerType,
		fd: fd, wake: w, debouncer: NewDebouncer(debounceWindow),
		events: make(chan TagEvent, 8), status: ReaderStatusConnected,
		done: make(chan struct{}), loopExited: make(chan struct{}),
	}
	if err := r.initialize(); err != nil {
		_ = w.Close()
		_ = unix.Close(fd)
		return nil, fmt.Errorf("initialize PN532 on %q: %w", devicePath, err)
	}
	go r.readLoop()
	return r, nil
}

func configurePN532Serial(fd int) error {
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	t.Iflag = unix.IGNPAR
	t.Oflag = 0
	t.Lflag = 0
	t.Cflag &^= unix.CSIZE | unix.PARENB | unix.CSTOPB | unix.CRTSCTS | unix.CBAUD
	t.Cflag |= unix.CS8 | unix.CLOCAL | unix.CREAD | unix.B115200
	t.Ispeed = unix.B115200
	t.Ospeed = unix.B115200
	t.Cc[unix.VMIN] = 0
	t.Cc[unix.VTIME] = 0
	return unix.IoctlSetTermios(fd, unix.TCSETS, t)
}

func (r *PN532UARTReader) Info() ReaderInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReaderInfo{
		ReaderID: r.readerID, ReportsRemoval: true, Type: r.readerType, DevicePath: r.devicePath,
		Name: r.name, Status: r.status, LastTagUID: r.lastTagUID, LastSeenAt: r.lastSeenAt,
	}
}

func (r *PN532UARTReader) Events() <-chan TagEvent { return r.events }

func (r *PN532UARTReader) Close() error {
	var err error
	r.closeOnce.Do(func() {
		close(r.done)
		_ = r.wake.Signal()
		<-r.loopExited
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

// initialize uses the PN532 HSU wakeup preamble and first command in the SAME
// write. FT232R/USB-UART bridges may buffer a separate short wakeup write, and
// the chip can enter standby between the wakeup and the firmware command.
func (r *PN532UARTReader) initialize() error {
	var fw []byte
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		fw, err = r.commandWithWakeup(0x02, nil, 2*time.Second, true)
		if err == nil {
			break
		}
		if attempt == 2 {
			return fmt.Errorf("GetFirmwareVersion after %d attempts: %w", attempt, err)
		}
		time.Sleep(80 * time.Millisecond)
	}
	if len(fw) < 4 || fw[0] != 0x32 {
		return fmt.Errorf("unexpected PN532 firmware response % X", fw)
	}
	// SAM normal mode. Wake again in case the chip went back to standby.
	if _, err := r.commandWithWakeup(0x14, []byte{0x01, 0x14, 0x01}, 2*time.Second, true); err != nil {
		return fmt.Errorf("SAMConfiguration: %w", err)
	}
	// Bound passive-target retries so card polling does not stall indefinitely.
	if _, err := r.command(0x32, []byte{0x05, 0xFF, 0x01, 0x01}, 1600*time.Millisecond); err != nil {
		return fmt.Errorf("RFConfiguration: %w", err)
	}
	return nil
}

func (r *PN532UARTReader) readLoop() {
	defer close(r.events)
	defer close(r.loopExited)
	presentUID := ""
	consecutiveErrors := 0

	for {
		select {
		case <-r.done:
			return
		default:
		}

		payload, err := r.command(0x4A, []byte{0x01, 0x00}, 1500*time.Millisecond) // InListPassiveTarget, ISO14443A 106 kbps
		if err != nil {
			if errors.Is(err, errReaderClosed) {
				return
			}
			if errors.Is(err, errPN532Timeout) {
				// No target / transient serial silence is not a fatal reader
				// failure. Keep polling and let the next command recover.
				presentUID = ""
				r.removal.unclear()
				consecutiveErrors++
				if consecutiveErrors < 3 {
					continue
				}
			}
			// Re-sync after a few bad frames/timeouts. A USB unplug will make
			// initialize fail and transition the reader to disconnected.
			if initErr := r.initialize(); initErr != nil {
				r.mu.Lock()
				r.status = ReaderStatusDisconnected
				r.mu.Unlock()
				return
			}
			consecutiveErrors = 0
			presentUID = ""
			r.removal.unclear()
			continue
		}
		consecutiveErrors = 0

		uid, found, err := parsePN532ISO14443AUID(payload)
		if err != nil {
			presentUID = ""
			r.removal.unclear()
			continue
		}
		if !found {
			presentUID = ""
			if !r.removal.emitRemoval(r.readerID, r.debouncer, r.events, r.done) {
				return
			}
			time.Sleep(80 * time.Millisecond)
			continue
		}
		r.removal.seen(uid)
		if uid == presentUID {
			time.Sleep(80 * time.Millisecond)
			continue
		}
		presentUID = uid
		now := time.Now()
		r.mu.Lock()
		r.lastTagUID = uid
		r.lastSeenAt = now
		r.mu.Unlock()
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

// parsePN532ISO14443AUID parses the payload after the 0x4B response command:
// NbTg, Tg, SENS_RES[2], SEL_RES, NFCIDLength, NFCID.
func parsePN532ISO14443AUID(payload []byte) (string, bool, error) {
	if len(payload) == 0 {
		return "", false, fmt.Errorf("empty InListPassiveTarget response")
	}
	if payload[0] == 0 {
		return "", false, nil
	}
	if len(payload) < 6 {
		return "", false, fmt.Errorf("short InListPassiveTarget response")
	}
	uidLen := int(payload[5])
	if uidLen < 1 || uidLen > 10 || len(payload) < 6+uidLen {
		return "", false, fmt.Errorf("invalid PN532 UID length %d", uidLen)
	}
	uid := strings.ToUpper(hex.EncodeToString(payload[6 : 6+uidLen]))
	return NormalizeTagUID(uid), true, nil
}

func pn532CommandFrame(cmd byte, params []byte) []byte {
	length := byte(len(params) + 2) // TFI + command + params
	frame := make([]byte, 0, len(params)+9)
	frame = append(frame, 0x00, 0x00, 0xFF, length, byte(0-length), pn532HostToPN532, cmd)
	frame = append(frame, params...)
	sum := int(pn532HostToPN532) + int(cmd)
	for _, b := range params {
		sum += int(b)
	}
	frame = append(frame, byte(-sum), 0x00)
	return frame
}

// pn532WakeupCommandFrame follows the known working HSU/Web Serial sequence:
// 55 55 + 12 zero bytes + PN532 command, transmitted as ONE serial write.
func pn532WakeupCommandFrame(cmd byte, params []byte) []byte {
	data := make([]byte, 14, 14+len(params)+9)
	data[0], data[1] = 0x55, 0x55
	return append(data, pn532CommandFrame(cmd, params)...)
}

func (r *PN532UARTReader) command(cmd byte, params []byte, timeout time.Duration) ([]byte, error) {
	return r.commandWithWakeup(cmd, params, timeout, false)
}

func (r *PN532UARTReader) commandWithWakeup(cmd byte, params []byte, timeout time.Duration, withWakeup bool) ([]byte, error) {
	drainSerial(r.fd)
	data := pn532CommandFrame(cmd, params)
	ackTimeout := time.Second
	if withWakeup {
		data = pn532WakeupCommandFrame(cmd, params)
		ackTimeout = 1500 * time.Millisecond
	}
	if err := writeAllSerial(r.fd, r.wake, data, time.Second); err != nil {
		return nil, fmt.Errorf("pn532: write command 0x%02X: %w", cmd, err)
	}
	ackData, ack, err := readPN532Packet(r.fd, r.wake, ackTimeout)
	if err != nil {
		return nil, fmt.Errorf("pn532: waiting for ACK (command 0x%02X): %w", cmd, err)
	}
	if !ack || len(ackData) != 0 {
		return nil, fmt.Errorf("pn532: expected ACK for 0x%02X", cmd)
	}
	data, ack, err = readPN532Packet(r.fd, r.wake, timeout)
	if err != nil {
		return nil, fmt.Errorf("pn532: waiting for response (command 0x%02X): %w", cmd, err)
	}
	if ack {
		return nil, fmt.Errorf("pn532: unexpected second ACK for 0x%02X", cmd)
	}
	if len(data) < 2 || data[0] != pn532PN532ToHost || data[1] != cmd+1 {
		return nil, fmt.Errorf("pn532: unexpected response for command 0x%02X: % X", cmd, data)
	}
	return data[2:], nil
}

func readPN532Packet(fd int, wake *wakeup.Wakeup, timeout time.Duration) (data []byte, ack bool, err error) {
	deadline := time.Now().Add(timeout)
	// Tolerate stale/noise bytes until the PN532 preamble 00 00 FF.
	state := 0
	var one [1]byte
	for state < 3 {
		if _, err := readSerialUntil(fd, wake, one[:], deadline); err != nil {
			return nil, false, err
		}
		switch state {
		case 0:
			if one[0] == 0x00 {
				state = 1
			}
		case 1:
			if one[0] == 0x00 {
				state = 2
			} else {
				state = 0
			}
		case 2:
			if one[0] == 0xFF {
				state = 3
			} else if one[0] != 0x00 {
				state = 0
			}
		}
	}
	var ll [2]byte
	if _, err := readSerialUntil(fd, wake, ll[:], deadline); err != nil {
		return nil, false, err
	}
	if ll[0] == 0x00 && ll[1] == 0xFF {
		if _, err := readSerialUntil(fd, wake, one[:], deadline); err != nil {
			return nil, false, err
		}
		if one[0] != 0x00 {
			return nil, false, fmt.Errorf("pn532: invalid ACK postamble")
		}
		return nil, true, nil
	}
	if ll[0] == 0xFF && ll[1] == 0xFF {
		return nil, false, fmt.Errorf("pn532: extended frames are not supported")
	}
	if byte(ll[0]+ll[1]) != 0 {
		return nil, false, fmt.Errorf("pn532: invalid frame length checksum")
	}
	if ll[0] == 0 {
		return nil, false, fmt.Errorf("pn532: invalid zero-length frame")
	}
	data = make([]byte, int(ll[0]))
	if _, err := readSerialUntil(fd, wake, data, deadline); err != nil {
		return nil, false, err
	}
	var tail [2]byte
	if _, err := readSerialUntil(fd, wake, tail[:], deadline); err != nil {
		return nil, false, err
	}
	sum := int(tail[0])
	for _, b := range data {
		sum += int(b)
	}
	if byte(sum) != 0 || tail[1] != 0x00 {
		return nil, false, fmt.Errorf("pn532: invalid frame checksum")
	}
	return data, false, nil
}

func readSerialUntil(fd int, wake *wakeup.Wakeup, buf []byte, deadline time.Time) (int, error) {
	total := 0
	for total < len(buf) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return total, errPN532Timeout
		}
		ms := int(remaining / time.Millisecond)
		if ms < 1 {
			ms = 1
		}
		pfds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, wake.PollFD()}
		if _, err := unix.Poll(pfds, ms); err != nil {
			if err == unix.EINTR {
				continue
			}
			return total, err
		}
		if pfds[1].Revents&unix.POLLIN != 0 {
			return total, errReaderClosed
		}
		if pfds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return total, fmt.Errorf("pn532: serial device closed or errored")
		}
		if pfds[0].Revents&unix.POLLIN == 0 {
			continue
		}
		n, err := unix.Read(fd, buf[total:])
		if err != nil {
			if err == unix.EAGAIN || err == unix.EINTR {
				continue
			}
			return total, err
		}
		if n == 0 {
			return total, fmt.Errorf("pn532: unexpected EOF")
		}
		total += n
	}
	return total, nil
}

func writeAllSerial(fd int, wake *wakeup.Wakeup, data []byte, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for len(data) > 0 {
		n, err := unix.Write(fd, data)
		if err == nil {
			data = data[n:]
			continue
		}
		if err != unix.EAGAIN && err != unix.EINTR {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return errPN532Timeout
		}
		ms := int(remaining / time.Millisecond)
		if ms < 1 {
			ms = 1
		}
		pfds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}, wake.PollFD()}
		if _, err := unix.Poll(pfds, ms); err != nil && err != unix.EINTR {
			return err
		}
		if pfds[1].Revents&unix.POLLIN != 0 {
			return errReaderClosed
		}
	}
	return nil
}

func drainSerial(fd int) {
	var buf [256]byte
	for {
		pfds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(pfds, 0)
		if err != nil || n == 0 || pfds[0].Revents&unix.POLLIN == 0 {
			return
		}
		if _, err := unix.Read(fd, buf[:]); err != nil {
			return
		}
	}
}

// pn532BaudRate is kept as a named protocol constant for diagnostics/tests.
var _ = pn532BaudRate

// ReportRemovals implements RemovalReporter.
func (r *PN532UARTReader) ReportRemovals(wanted func() bool) { r.removal.report(wanted) }
