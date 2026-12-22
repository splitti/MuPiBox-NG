package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"mupibox/internal/displayprofile"
)

// Userspace touch driver for the Waveshare 4.3" DSI panel (opt-in).
//
// On some of these panels the FT5x06-compatible controller answers the kernel
// edt_ft5x06 driver's 3-byte header read at register 0x00 with 00 ff ff, so
// the driver discards every reading and touch stays dead (classic #187). Read
// on its own, register 0x02 holds the correct number of touches and the first
// touch record starts at 0x03. With the option on, the agent unbinds the
// kernel driver from this one controller, polls the chip that way and feeds a
// single-touch uinput touchscreen; switching it off stops polling and binds
// the kernel driver again. Chip behaviour this follows (reported on real
// hardware in #187): a transaction straight after reading 0x02 fails unless a
// short gap follows; after a lift 0x02 returns to 0 while the record keeps its
// last contact, so the release comes from 0x02; a very quick tap may change
// only the record, which therefore also counts as contact but is released
// later; raw coordinates are inverted on both axes like the overlay's
// touchscreen-inverted-x/y.

const (
	ws43TouchProfile = "waveshare-4.3-dsi-800x480"
	ws43TouchAddr    = 0x38
	ws43TouchName    = "MuPiBox Waveshare 4.3 Touch" // keeps "touch" for wait-touch-ready.sh
	ws43RegCount     = 0x02
	ws43RegPoint     = 0x03
	ws43PointLen     = 6
	ws43MaxPoints    = 10
	ws43Width        = 800
	ws43Height       = 480
)

var (
	ws43ActivePoll         = 10 * time.Millisecond // while a finger is down
	ws43IdlePoll           = 20 * time.Millisecond // quick taps last longer than this
	ws43StandbyPoll        = 60 * time.Millisecond // only the backend's wake reader listens
	ws43ReadGap            = 2 * time.Millisecond
	ws43ReleaseAfter       = 40 * time.Millisecond
	ws43RecordReleaseAfter = 200 * time.Millisecond
	ws43BootWait           = 30 * time.Second // the DSI I2C bus can appear after the agent
	ws43KernelDriverDir    = "/sys/bus/i2c/drivers/edt_ft5x06"
	ws43I2CDevicesDir      = "/sys/bus/i2c/devices"
	ws43StatePath          = "/var/lib/mupibox-touch-driver/waveshare43"
	ws43ModulesLoadPath    = "/etc/modules-load.d/mupibox-touch-driver.conf"
	ws43StandbyActive      atomic.Bool
)

type ws43Action int

const (
	ws43None ws43Action = iota
	ws43Press
	ws43Move
	ws43Release
)

// ws43Tracker turns one poll (touch count and first record) into at most one
// touchscreen action.
type ws43Tracker struct {
	lastRecord  []byte
	down        bool
	weak        bool // the last contact was only a record change
	x, y        int
	lastContact time.Time
}

func ws43Decode(record []byte) (int, int) {
	x := int(record[0]&0x0f)<<8 | int(record[1])
	y := int(record[2]&0x0f)<<8 | int(record[3])
	x = min(max(ws43Width-1-x, 0), ws43Width-1)
	y = min(max(ws43Height-1-y, 0), ws43Height-1)
	return x, y
}

func (t *ws43Tracker) step(now time.Time, count byte, record []byte) (ws43Action, int, int) {
	touches := int(count & 0x0f)
	strong := touches >= 1 && touches <= ws43MaxPoints
	changed := t.lastRecord != nil && !bytes.Equal(record, t.lastRecord)
	t.lastRecord = append(t.lastRecord[:0], record...)
	if strong || changed {
		x, y := ws43Decode(record)
		t.lastContact, t.weak = now, !strong
		if !t.down {
			t.down, t.x, t.y = true, x, y
			return ws43Press, x, y
		}
		if x != t.x || y != t.y {
			t.x, t.y = x, y
			return ws43Move, x, y
		}
		return ws43None, x, y
	}
	if t.down {
		wait := ws43ReleaseAfter
		if t.weak {
			wait = ws43RecordReleaseAfter
		}
		if now.Sub(t.lastContact) >= wait {
			t.down = false
			return ws43Release, t.x, t.y
		}
	}
	return ws43None, t.x, t.y
}

type ws43Bus interface {
	read(reg byte, n int) ([]byte, error)
	Close() error
}

type ws43Output interface {
	press(x, y int) error
	move(x, y int) error
	release() error
	Close() error
}

// ws43Poll reads the touch count, waits the gap the chip needs and reads the
// first touch record.
func ws43Poll(bus ws43Bus, sleep func(time.Duration) bool) (byte, []byte, error) {
	count, err := bus.read(ws43RegCount, 1)
	if err != nil {
		return 0, nil, err
	}
	if !sleep(ws43ReadGap) {
		return 0, nil, context.Canceled
	}
	record, err := bus.read(ws43RegPoint, ws43PointLen)
	if err != nil {
		return 0, nil, err
	}
	return count[0], record, nil
}

// runWS43Touch polls until ctx ends. It never leaves a finger pressed: read
// errors and the end release a contact. Repeated errors back off up to 2 s.
func runWS43Touch(ctx context.Context, bus ws43Bus, out ws43Output) {
	sleep := func(d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		}
	}
	var tracker ws43Tracker
	failures := 0
	defer func() {
		if tracker.down {
			_ = out.release()
		}
	}()
	for ctx.Err() == nil {
		count, record, err := ws43Poll(bus, sleep)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			if failures == 1 || failures%100 == 0 {
				log.Printf("waveshare43 touch: read failed (%d in a row): %v", failures, err)
			}
			if tracker.down {
				tracker.down = false
				_ = out.release()
			}
			wait := ws43IdlePoll
			if failures > 5 {
				wait = min(time.Duration(failures)*100*time.Millisecond, 2*time.Second)
			}
			if !sleep(wait) {
				return
			}
			continue
		}
		if failures > 0 {
			log.Printf("waveshare43 touch: reading again after %d failures", failures)
			failures = 0
		}
		action, x, y := tracker.step(time.Now(), count, record)
		switch action {
		case ws43Press:
			err = out.press(x, y)
		case ws43Move:
			err = out.move(x, y)
		case ws43Release:
			err = out.release()
		}
		if err != nil {
			log.Printf("waveshare43 touch: input event failed: %v", err)
		}
		wait := ws43IdlePoll
		switch {
		case tracker.down:
			wait = ws43ActivePoll
		case ws43StandbyActive.Load():
			wait = ws43StandbyPoll
		}
		if !sleep(wait) {
			return
		}
	}
}

// ws43I2C reads registers with one combined I2C_RDWR transaction (register
// write, repeated start, read), the access pattern the chip answers correctly.
type ws43I2C struct{ file *os.File }

const ioctlI2CRdwr = 0x0707 // linux/i2c-dev.h

type i2cMsg struct {
	Addr  uint16
	Flags uint16
	Len   uint16
	_     uint16
	Buf   uintptr
}

type i2cRdwrData struct {
	Msgs  uintptr
	Nmsgs uint32
	_     uint32
}

func openWS43I2C(bus int) (*ws43I2C, error) {
	path := fmt.Sprintf("/dev/i2c-%d", bus)
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &ws43I2C{file: file}, nil
}

func (b *ws43I2C) read(reg byte, n int) ([]byte, error) {
	out := []byte{reg}
	in := make([]byte, n)
	msgs := make([]i2cMsg, 2)
	data := &i2cRdwrData{Nmsgs: 2}
	// The kernel reads these through raw addresses: pin them so they can
	// neither move nor be freed before the ioctl returns.
	var pinner runtime.Pinner
	defer pinner.Unpin()
	pinner.Pin(&out[0])
	pinner.Pin(&in[0])
	pinner.Pin(&msgs[0])
	pinner.Pin(data)
	msgs[0] = i2cMsg{Addr: ws43TouchAddr, Len: 1, Buf: uintptr(unsafe.Pointer(&out[0]))}
	msgs[1] = i2cMsg{Addr: ws43TouchAddr, Flags: 0x0001, Len: uint16(n), Buf: uintptr(unsafe.Pointer(&in[0]))} // I2C_M_RD
	data.Msgs = uintptr(unsafe.Pointer(&msgs[0]))
	conn, err := b.file.SyscallConn()
	if err != nil {
		return nil, err
	}
	var errno unix.Errno
	if err := conn.Control(func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, ioctlI2CRdwr, uintptr(unsafe.Pointer(data)))
	}); err != nil {
		return nil, err
	}
	if errno != 0 {
		return nil, fmt.Errorf("read register 0x%02X: %w", reg, errno)
	}
	return in, nil
}

func (b *ws43I2C) Close() error { return b.file.Close() }

// ws43Uinput is a single-touch uinput touchscreen without the remote touch
// watchdog: a finger held still sends no events and must stay pressed.
type ws43Uinput struct{ file *os.File }

func (u *ws43Uinput) write(events ...[3]int32) error {
	var buf bytes.Buffer
	now := time.Now()
	for _, e := range events {
		_ = binary.Write(&buf, binary.LittleEndian, inputEvent{
			Sec: now.Unix(), Usec: int64(now.Nanosecond() / 1000),
			Type: uint16(e[0]), Code: uint16(e[1]), Value: e[2],
		})
	}
	_ = binary.Write(&buf, binary.LittleEndian, inputEvent{Sec: now.Unix(), Usec: int64(now.Nanosecond() / 1000), Type: evSyn, Code: synReport})
	_, err := u.file.Write(buf.Bytes())
	return err
}

func (u *ws43Uinput) press(x, y int) error {
	return u.write([3]int32{evAbs, absX, int32(x)}, [3]int32{evAbs, absY, int32(y)}, [3]int32{evKey, btnTouch, 1})
}

func (u *ws43Uinput) move(x, y int) error {
	return u.write([3]int32{evAbs, absX, int32(x)}, [3]int32{evAbs, absY, int32(y)})
}

func (u *ws43Uinput) release() error { return u.write([3]int32{evKey, btnTouch, 0}) }

func (u *ws43Uinput) Close() error { return u.file.Close() }

// ws43FindController returns the I2C client name (for example "10-0038") and
// bus of the touch controller at 0x38 when exactly one exists.
func ws43FindController() (string, int, error) {
	matches, _ := filepath.Glob(filepath.Join(ws43I2CDevicesDir, fmt.Sprintf("*-%04x", ws43TouchAddr)))
	var found []string
	for _, match := range matches {
		name := filepath.Base(match)
		raw, err := os.ReadFile(filepath.Join(match, "name"))
		if err != nil {
			continue
		}
		chip := strings.ToLower(strings.TrimSpace(string(raw)))
		if strings.Contains(chip, "ft5") || strings.Contains(chip, "edt") {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		return "", 0, fmt.Errorf("expected one FT5x06 touch controller at 0x38, found %d", len(found))
	}
	busText, _, _ := strings.Cut(found[0], "-")
	bus, err := strconv.Atoi(busText)
	if err != nil || bus < 0 {
		return "", 0, fmt.Errorf("unexpected I2C client name %q", found[0])
	}
	return found[0], bus, nil
}

// ws43KernelDriverBound reports whether edt_ft5x06 currently drives client.
func ws43KernelDriverBound(client string) bool {
	target, err := os.Readlink(filepath.Join(ws43I2CDevicesDir, client, "driver"))
	return err == nil && filepath.Base(target) == filepath.Base(ws43KernelDriverDir)
}

// ws43WriteDriverControl writes to the driver's bind or unbind file. Like
// every sysfs control file it must exist already; it is never created.
func ws43WriteDriverControl(file, client string) error {
	f, err := os.OpenFile(filepath.Join(ws43KernelDriverDir, file), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(client)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func ws43ProfileActive() bool {
	lines := strings.Split(strings.TrimSuffix(readBootConfig(), "\n"), "\n")
	id, _, managed := displayprofile.Selection(lines)
	if !managed {
		id, _ = displayprofile.LegacySelection(lines)
	}
	return id == ws43TouchProfile
}

type ws43Controller struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	status string
}

var ws43 = &ws43Controller{status: "off"}

// Hooks for tests.
var (
	ws43ProfileCheck = ws43ProfileActive
	ws43OpenBus      = func(bus int) (ws43Bus, error) { return openWS43I2C(bus) }
	ws43OpenOutput   = func() (ws43Output, error) {
		file, err := createUinputTouch(ws43TouchName, ws43Width, ws43Height)
		if err != nil {
			return nil, err
		}
		return &ws43Uinput{file: file}, nil
	}
	ws43LoadModules = func() error {
		if err := os.MkdirAll(filepath.Dir(ws43ModulesLoadPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(ws43ModulesLoadPath, []byte("i2c-dev\nuinput\n"), 0o644); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return runCommand(ctx, "systemd-run", "--quiet", "--wait", "--pipe", "--collect", "modprobe", "-a", "i2c-dev", "uinput")
	}
)

// start unbinds the kernel driver and starts polling. It waits up to wait for
// the controller to appear (the DSI I2C bus registers late at boot) without
// holding the lock, so a stop is never delayed by that wait.
func (c *ws43Controller) start(wait time.Duration) (string, error) {
	if !ws43ProfileCheck() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.cancel == nil {
			c.status = "inactive: display profile is not " + ws43TouchProfile
		}
		return c.status, nil
	}
	if err := ws43LoadModules(); err != nil {
		log.Printf("waveshare43 touch: loading i2c-dev/uinput: %v", err)
	}
	deadline := time.Now().Add(wait)
	client, bus, err := ws43FindController()
	for err != nil && time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		client, bus, err = ws43FindController()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return c.status, nil
	}
	if err != nil {
		c.status = "error: " + err.Error()
		return c.status, err
	}
	if ws43KernelDriverBound(client) {
		if err := ws43WriteDriverControl("unbind", client); err != nil {
			c.status = "error: unbind kernel driver: " + err.Error()
			return c.status, err
		}
	}
	i2c, err := ws43OpenBus(bus)
	if err != nil {
		_ = ws43WriteDriverControl("bind", client)
		c.status = "error: " + err.Error()
		return c.status, err
	}
	out, err := ws43OpenOutput()
	if err != nil {
		_ = i2c.Close()
		_ = ws43WriteDriverControl("bind", client)
		c.status = "error: " + err.Error()
		return c.status, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer i2c.Close()
		defer out.Close()
		runWS43Touch(ctx, i2c, out)
	}()
	c.cancel, c.done = cancel, done
	c.status = "running on " + client
	log.Printf("waveshare43 touch: userspace driver running on %s (kernel driver unbound)", client)
	return c.status, nil
}

// stop ends polling and binds the kernel driver again.
func (c *ws43Controller) stop() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel == nil {
		c.status = "off"
		return c.status
	}
	c.cancel()
	<-c.done
	c.cancel, c.done = nil, nil
	if client, _, err := ws43FindController(); err == nil && !ws43KernelDriverBound(client) {
		if err := ws43WriteDriverControl("bind", client); err != nil {
			log.Printf("waveshare43 touch: binding the kernel driver again: %v", err)
		}
	}
	c.status = "off"
	log.Printf("waveshare43 touch: userspace driver stopped")
	return c.status
}

// setWaveshare43Touch applies and remembers the admin setting, so the next
// boot starts the driver before the UI needs touch.
func setWaveshare43Touch(enabled bool) (bool, string, error) {
	_, statErr := os.Stat(ws43StatePath)
	wasEnabled := statErr == nil
	if enabled {
		if err := os.MkdirAll(filepath.Dir(ws43StatePath), 0o700); err != nil {
			return false, "", err
		}
		if err := os.WriteFile(ws43StatePath, []byte("enabled\n"), 0o600); err != nil {
			return false, "", err
		}
		status, err := ws43.start(5 * time.Second)
		return !wasEnabled, status, err
	}
	if err := os.Remove(ws43StatePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, "", err
	}
	if err := os.Remove(ws43ModulesLoadPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("waveshare43 touch: removing module config: %v", err)
	}
	return wasEnabled, ws43.stop(), nil
}

// startWaveshare43TouchOnBoot restarts a driver the admin enabled earlier.
func startWaveshare43TouchOnBoot() {
	if _, err := os.Stat(ws43StatePath); err != nil {
		return
	}
	go func() {
		if _, err := ws43.start(ws43BootWait); err != nil {
			log.Printf("waveshare43 touch: not started at boot: %v", err)
		}
	}()
}
