//go:build linux

package rfid

// SPI and I2C carry the same PN532 frames and differ only in how a frame
// gets on and off the bus, so both share this reader.

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// pn532Link is one PN532 bus. readFrame waits until the chip is ready and
// returns errReaderClosed once done is closed.
type pn532Link interface {
	wakeChip() error
	writeFrame(frame []byte) error
	readFrame(timeout time.Duration, done <-chan struct{}) (data []byte, ack bool, err error)
	close() error
}

// PN532BusReader reads a PN532 wired to the Pi's SPI or I2C pins. These
// transports are opt-in; nothing probes a bus the owner did not select.
type PN532BusReader struct {
	removal                    removalWatch
	readerID, devicePath, name string
	kind                       ReaderType
	link                       pn532Link
	debouncer                  *Debouncer
	events                     chan TagEvent
	done, loopExited           chan struct{}
	closeOnce                  sync.Once

	mu         sync.Mutex
	status     ReaderStatus
	lastTagUID string
	lastSeenAt time.Time
}

// startPN532 sets the chip up and starts reading; it owns the link.
func startPN532(kind ReaderType, link pn532Link, readerID, devicePath, name string, debounceWindow time.Duration) (*PN532BusReader, error) {
	r := &PN532BusReader{
		kind: kind, link: link, readerID: readerID, devicePath: devicePath, name: name,
		debouncer: NewDebouncer(debounceWindow), events: make(chan TagEvent, 8),
		done: make(chan struct{}), loopExited: make(chan struct{}),
		status: ReaderStatusConnected,
	}
	if err := r.initialize(); err != nil {
		_ = link.close()
		return nil, fmt.Errorf("pn532: initialize %s: %w", devicePath, err)
	}
	go r.readLoop()
	return r, nil
}

func (r *PN532BusReader) Info() ReaderInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReaderInfo{ReaderID: r.readerID, ReportsRemoval: true, Type: r.kind,
		DevicePath: r.devicePath, Name: r.name, Status: r.status,
		LastTagUID: r.lastTagUID, LastSeenAt: r.lastSeenAt}
}
func (r *PN532BusReader) Events() <-chan TagEvent { return r.events }
func (r *PN532BusReader) Close() error {
	var err error
	r.closeOnce.Do(func() {
		close(r.done)
		<-r.loopExited
		err = r.link.close()
		r.mu.Lock()
		r.status = ReaderStatusDisconnected
		r.mu.Unlock()
	})
	return err
}

// ReportRemovals implements RemovalReporter.
func (r *PN532BusReader) ReportRemovals(wanted func() bool) { r.removal.report(wanted) }

func (r *PN532BusReader) command(cmd byte, params []byte, timeout time.Duration) ([]byte, error) {
	if err := r.link.writeFrame(pn532CommandFrame(cmd, params)); err != nil {
		return nil, err
	}
	ackData, ack, err := r.link.readFrame(time.Second, r.done)
	if err != nil {
		return nil, err
	}
	if !ack || len(ackData) != 0 {
		return nil, errors.New("pn532: expected ACK")
	}
	data, ack, err := r.link.readFrame(timeout, r.done)
	if err != nil {
		return nil, err
	}
	if ack || len(data) < 2 || data[0] != pn532PN532ToHost || data[1] != cmd+1 {
		return nil, fmt.Errorf("pn532: unexpected response to 0x%02X: % X", cmd, data)
	}
	return data[2:], nil
}

func (r *PN532BusReader) initialize() error {
	// Wake a PN532 in low-power mode before sending the first command.
	if err := r.link.wakeChip(); err != nil {
		return err
	}
	time.Sleep(20 * time.Millisecond)
	fw, err := r.command(0x02, nil, time.Second)
	if err != nil {
		return fmt.Errorf("GetFirmwareVersion: %w", err)
	}
	if len(fw) < 4 || fw[0] != 0x32 {
		return fmt.Errorf("unexpected PN532 firmware response % X", fw)
	}
	if _, err = r.command(0x14, []byte{0x01, 0x14, 0x01}, time.Second); err != nil {
		return fmt.Errorf("SAMConfiguration: %w", err)
	}
	// Bound the passive activation retries so no-tag scans return rather
	// than keeping the chip busy indefinitely (avoids stale ACK on polling).
	if _, err = r.command(0x32, []byte{0x05, 0xFF, 0x01, 0x01}, time.Second); err != nil {
		return fmt.Errorf("RFConfiguration passive retries: %w", err)
	}
	return nil
}

func (r *PN532BusReader) readLoop() {
	defer close(r.events)
	defer close(r.loopExited)
	presentUID := ""
	errorsInRow := 0
	for {
		select {
		case <-r.done:
			return
		default:
		}
		payload, err := r.command(0x4A, []byte{0x01, 0x00}, 1500*time.Millisecond)
		if err != nil {
			if errors.Is(err, errReaderClosed) {
				return
			}
			r.removal.unclear()
			errorsInRow++
			if errorsInRow < 3 {
				continue
			}
			if err = r.initialize(); err != nil {
				r.mu.Lock()
				r.status = ReaderStatusDisconnected
				r.mu.Unlock()
				return
			}
			errorsInRow = 0
			presentUID = ""
			continue
		}
		errorsInRow = 0
		uid, found, err := parsePN532ISO14443AUID(payload)
		if err != nil || !found {
			presentUID = ""
			if err != nil {
				r.removal.unclear()
			} else if !r.removal.emitRemoval(r.readerID, r.debouncer, r.events, r.done) {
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
