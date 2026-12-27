// Package remote reads one Bluetooth input device used as remote control. The
// device is identified by its Bluetooth address and grabbed exclusively, so
// its keys reach neither the touch UI nor the host's power key handling.
package remote

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"mupibox/internal/wakeup"
)

const (
	eventSize    = 24 // struct input_event on 64-bit Linux
	evKey        = 1
	evSyn        = 0
	synDropped   = 3
	evRep        = 20 // bit in capabilities/ev
	busBluetooth = "0005"
	evIOCGRAB    = 0x40044590 // _IOW('E', 0x90, int)
	// A new device node exists before udev has given it to the input group.
	retryDelayMS = 500
	retries      = 10
)

// Device is a Bluetooth input device that can be chosen as remote.
type Device struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

// Status says whether the chosen remote is being read. A sleeping remote is
// simply not connected.
type Status struct {
	Connected bool `json:"connected"`
	// Blocked: the device is there but could not be opened or grabbed.
	Blocked bool `json:"blocked"`
}

type Options struct {
	Address string
	// OnKey is called on a worker goroutine, never concurrently. repeat is set
	// for the kernel's repeat events of a held key.
	OnKey func(code uint16, repeat bool)

	SysDir string // default /sys/class/input
	DevDir string // default /dev/input

	grab func(fd int) error
	// Repeat of a held key for devices without their own.
	repeatDelay, repeatPeriod time.Duration
}

// HID consumer controls report only press and release. The limit ends a repeat
// whose release got lost.
const maxRepeats = 25

type key struct {
	code   uint16
	repeat bool
}

type Listener struct {
	opt     Options
	wake    *wakeup.Wakeup
	inotify int
	keys    chan key
	busy    atomic.Bool
	closed  chan struct{}
	stopped sync.WaitGroup
	once    sync.Once

	mu      sync.Mutex
	status  Status
	learner chan uint16

	// owned by the read loop
	fds     map[string]int // event name -> fd
	learned uint16         // key taken by Learn that is still held
	timer   int            // timerfd of the own key repeat
	held    struct {
		event string
		code  uint16
		left  int
	}
	watched bool // DevDir is watched
}

func attr(sysDir, event, name string) string {
	b, _ := os.ReadFile(filepath.Join(sysDir, event, "device", name))
	return strings.TrimSpace(string(b))
}

func hasBit(bitmap string, code int) bool {
	words := strings.Fields(bitmap)
	i := code / strconv.IntSize
	if i >= len(words) {
		return false
	}
	v, err := strconv.ParseUint(words[len(words)-1-i], 16, 64)
	return err == nil && v&(1<<(code%strconv.IntSize)) != 0
}

// usable reports whether an event node belongs to a Bluetooth device with keys
// that is not a game controller: those drive the games.
func usable(sysDir, event string) bool {
	if !strings.EqualFold(attr(sysDir, event, "id/bustype"), busBluetooth) || attr(sysDir, event, "uniq") == "" {
		return false
	}
	bits := attr(sysDir, event, "capabilities/key")
	if strings.Trim(bits, "0 ") == "" {
		return false
	}
	return !hasBit(bits, 304) && !hasBit(bits, 305) // BTN_SOUTH, BTN_EAST
}

func events(sysDir string) []string {
	paths, _ := filepath.Glob(filepath.Join(sysDir, "event*"))
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		names = append(names, filepath.Base(p))
	}
	return names
}

// EventsOf lists the event nodes of one Bluetooth address.
func EventsOf(sysDir, address string) []string {
	if sysDir == "" {
		sysDir = "/sys/class/input"
	}
	return slices.DeleteFunc(events(sysDir), func(e string) bool { return !strings.EqualFold(attr(sysDir, e, "uniq"), address) })
}

// Devices lists the connected Bluetooth devices that can be a remote.
func Devices(sysDir string) []Device {
	if sysDir == "" {
		sysDir = "/sys/class/input"
	}
	// A game controller also has nodes without game buttons; leave it out as a
	// whole.
	controllers := map[string]bool{}
	for _, e := range events(sysDir) {
		bits := attr(sysDir, e, "capabilities/key")
		if hasBit(bits, 304) || hasBit(bits, 305) {
			controllers[strings.ToUpper(attr(sysDir, e, "uniq"))] = true
		}
	}
	found := []Device{}
	for _, e := range events(sysDir) {
		address := strings.ToUpper(attr(sysDir, e, "uniq"))
		if !usable(sysDir, e) || controllers[address] || slices.ContainsFunc(found, func(d Device) bool { return d.Address == address }) {
			continue
		}
		found = append(found, Device{Address: address, Name: attr(sysDir, e, "name")})
	}
	return found
}

// Start watches for the remote until Close.
func Start(opt Options) (*Listener, error) {
	if opt.Address == "" || opt.OnKey == nil {
		return nil, errors.New("remote: address and handler required")
	}
	if opt.SysDir == "" {
		opt.SysDir = "/sys/class/input"
	}
	if opt.DevDir == "" {
		opt.DevDir = "/dev/input"
	}
	if opt.grab == nil {
		opt.grab = func(fd int) error { return unix.IoctlSetInt(fd, evIOCGRAB, 1) }
	}
	if opt.repeatDelay == 0 {
		opt.repeatDelay, opt.repeatPeriod = 500*time.Millisecond, 200*time.Millisecond
	}
	wake, err := wakeup.New()
	if err != nil {
		return nil, err
	}
	in, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		_ = wake.Close()
		return nil, err
	}
	timer, err := unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_CLOEXEC|unix.TFD_NONBLOCK)
	if err != nil {
		_ = unix.Close(in)
		_ = wake.Close()
		return nil, err
	}
	l := &Listener{opt: opt, wake: wake, inotify: in, timer: timer, keys: make(chan key, 4), closed: make(chan struct{}), fds: map[string]int{}}
	l.stopped.Add(2)
	go l.read()
	go l.dispatch()
	return l, nil
}

// Close releases the device and waits for a running action to finish.
func (l *Listener) Close() {
	l.once.Do(func() {
		close(l.closed)
		_ = l.wake.Signal()
		l.stopped.Wait()
		_ = unix.Close(l.inotify)
		_ = unix.Close(l.timer)
		_ = l.wake.Close()
	})
}

func (l *Listener) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.status
}

// Learn returns the next key pressed on the remote. That press runs no action.
func (l *Listener) Learn(ctx context.Context) (uint16, error) {
	ch := make(chan uint16, 1)
	l.mu.Lock()
	if l.learner != nil {
		l.mu.Unlock()
		return 0, errors.New("remote: already learning")
	}
	l.learner = ch
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		if l.learner == ch {
			l.learner = nil
		}
		l.mu.Unlock()
	}()
	select {
	case code := <-ch:
		return code, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-l.closed:
		return 0, errors.New("remote: stopped")
	}
}

func (l *Listener) dispatch() {
	defer l.stopped.Done()
	for {
		select {
		case <-l.closed:
			return
		case k := <-l.keys:
			l.busy.Store(true)
			l.opt.OnKey(k.code, k.repeat)
			l.busy.Store(false)
		}
	}
}

func (l *Listener) press(code uint16, repeat bool) {
	l.mu.Lock()
	learner := l.learner
	if learner != nil && !repeat {
		l.learner = nil
	}
	l.mu.Unlock()
	if learner != nil {
		if !repeat {
			l.learned = code
			learner <- code
		}
		return
	}
	if repeat && code == l.learned {
		return
	}
	// Repeats never queue: a held volume key must stop when it is released.
	if repeat && (l.busy.Load() || len(l.keys) > 0) {
		return
	}
	select {
	case l.keys <- key{code, repeat}:
	default: // the box is busy; drop rather than replay presses later
	}
}

func (l *Listener) arm(delay, period time.Duration) {
	spec := unix.ItimerSpec{Value: unix.NsecToTimespec(int64(delay)), Interval: unix.NsecToTimespec(int64(period))}
	_ = unix.TimerfdSettime(l.timer, 0, &spec, nil)
}

// release ends the own repeat; a zero delay disarms the timer.
func (l *Listener) release() {
	l.held.event, l.held.code, l.held.left = "", 0, 0
	l.arm(0, 0)
}

func (l *Listener) repeat() {
	var expired [8]byte
	if n, err := unix.Read(l.timer, expired[:]); err != nil || n != len(expired) || l.held.event == "" {
		return
	}
	if l.held.left == 0 {
		l.release()
		return
	}
	l.held.left--
	l.press(l.held.code, true)
}

// watch registers for new nodes. /dev/input only exists once there is an input
// device. IN_ATTRIB: udev changing the group of a new node.
func (l *Listener) watch() {
	if !l.watched {
		_, err := unix.InotifyAddWatch(l.inotify, l.opt.DevDir, unix.IN_CREATE|unix.IN_ATTRIB|unix.IN_DELETE)
		l.watched = err == nil
	}
}

// scan opens every node of the remote that is not open yet and reports whether
// one of them could not be taken and is worth another try.
func (l *Listener) scan() (retry bool) {
	present := 0
	for _, e := range events(l.opt.SysDir) {
		if !strings.EqualFold(attr(l.opt.SysDir, e, "uniq"), l.opt.Address) || !usable(l.opt.SysDir, e) {
			continue
		}
		present++
		if _, open := l.fds[e]; open {
			continue
		}
		fd, err := unix.Open(filepath.Join(l.opt.DevDir, e), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			retry = true
			continue
		}
		// Without the grab the keys would also act elsewhere, so don't use it.
		if err := l.opt.grab(fd); err != nil {
			_ = unix.Close(fd)
			retry = true
			continue
		}
		l.fds[e] = fd
	}
	l.mu.Lock()
	l.status = Status{Connected: len(l.fds) > 0, Blocked: present > len(l.fds)}
	l.mu.Unlock()
	return retry
}

func (l *Listener) drop(event string) {
	_ = unix.Close(l.fds[event])
	delete(l.fds, event)
	l.learned = 0
	if l.held.event == event {
		l.release()
	}
	l.mu.Lock()
	l.status.Connected = len(l.fds) > 0
	l.mu.Unlock()
}

// drain reads the pending events of one node; false means the node is gone.
func (l *Listener) drain(event string, fd int, buf []byte) bool {
	ownRepeat := !hasBit(attr(l.opt.SysDir, event, "capabilities/ev"), evRep)
	n, err := unix.Read(fd, buf)
	if err == unix.EAGAIN || err == unix.EINTR {
		return true
	}
	if err != nil || n <= 0 {
		return false
	}
	for ; n >= eventSize; n, buf = n-eventSize, buf[eventSize:] {
		typ := binary.LittleEndian.Uint16(buf[16:18])
		code := binary.LittleEndian.Uint16(buf[18:20])
		value := int32(binary.LittleEndian.Uint32(buf[20:24]))
		if typ == evKey && (value == 1 || value == 2) {
			l.press(code, value == 2)
		}
		if typ == evKey && value == 1 && ownRepeat && code != l.learned {
			l.held.event, l.held.code, l.held.left = event, code, maxRepeats
			l.arm(l.opt.repeatDelay, l.opt.repeatPeriod)
		}
		// Lost events may include the release.
		if (typ == evKey && value == 0 && event == l.held.event && code == l.held.code) || (typ == evSyn && code == synDropped) {
			l.release()
		}
		if typ == evKey && value == 0 && code == l.learned {
			l.learned = 0
		}
	}
	return true
}

func (l *Listener) read() {
	defer l.stopped.Done()
	defer func() {
		for e := range l.fds {
			l.drop(e)
		}
	}()
	buf := make([]byte, 64*eventSize)
	left := 0
	l.watch()
	if l.scan() {
		left = retries
	}
	for {
		polls := []unix.PollFd{l.wake.PollFD(), {Fd: int32(l.inotify), Events: unix.POLLIN}, {Fd: int32(l.timer), Events: unix.POLLIN}}
		names := make([]string, 0, len(l.fds))
		for e, fd := range l.fds {
			names = append(names, e)
			polls = append(polls, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN})
		}
		timeout := -1
		if left > 0 {
			timeout = retryDelayMS
		} else if !l.watched {
			timeout = 10 * retryDelayMS
		}
		n, err := unix.Poll(polls, timeout)
		if err == unix.EINTR {
			continue
		}
		if err != nil || polls[0].Revents != 0 {
			return
		}
		if n == 0 {
			l.watch()
			left = max(left, 1) - 1
			if !l.scan() {
				left = 0
			}
			continue
		}
		for i, e := range names {
			p := polls[i+3]
			gone := p.Revents&unix.POLLIN != 0 && !l.drain(e, int(p.Fd), buf)
			if gone || (p.Revents&unix.POLLIN == 0 && p.Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0) {
				l.drop(e)
			}
		}
		if polls[2].Revents&unix.POLLIN != 0 {
			l.repeat() // after the events: a release wins
		}
		if polls[1].Revents&unix.POLLIN != 0 {
			for {
				if m, err := unix.Read(l.inotify, buf); err != nil || m <= 0 {
					break
				}
			}
			left = 0
			if l.scan() {
				left = retries
			}
		}
	}
}
