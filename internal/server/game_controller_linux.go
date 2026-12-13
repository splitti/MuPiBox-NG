//go:build linux

package server

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux evdev liefert den Zustand echter HID-Controller ohne QtGamepad-Plugin.
// Wir grabben das Gerät NICHT: andere Anwendungen behalten die Eingabe.
type gamepadSnapshot struct {
	LeftShoulder bool   `json:"leftShoulder"`
	Select       bool   `json:"select"`
	West         bool   `json:"west"`
	Connected    bool   `json:"connected"`
	Bluetooth    bool   `json:"bluetooth"`
	Name         string `json:"name,omitempty"`
	Left         bool   `json:"left"`
	Right        bool   `json:"right"`
	Down         bool   `json:"down"`
	Up           bool   `json:"up"`
	Sprint       bool   `json:"sprint"`
	Mute         bool   `json:"mute"`
	Jump         bool   `json:"jump"`
	Music        bool   `json:"music"`
	Start        bool   `json:"start"`
}

type linuxGamepad struct {
	mu            sync.Mutex
	device        *os.File
	deviceID      string
	name          string
	bt            bool
	lastScan      time.Time
	buttons       map[uint16]bool
	axes          map[uint16]int32
	lastAxisEvent map[uint16]time.Time
	lastKeyEvent  time.Time
}

var localGamepad linuxGamepad

func gamepadLooksLikeController(name string) bool {
	n := strings.ToLower(name)
	for _, k := range []string{"controller", "gamepad", "joystick", "xbox", "8bitdo", "dualshock", "dualsense", "switch pro", "gamesir", "stadia"} {
		if strings.Contains(n, k) {
			return true
		}
	}
	return false
}

// sysfs capability bitmap: rightmost word contains bits 0..63 (ARM64 long).
// Some wireless controllers expose multiple event nodes for sensors/keyboard;
// select the node that actually exposes the primary game buttons.
func gamepadHasButton(bitmap string, code uint16) bool {
	words := strings.Fields(bitmap)
	idx := int(code) / 64
	if idx >= len(words) {
		return false
	}
	val, err := strconv.ParseUint(words[len(words)-1-idx], 16, 64)
	return err == nil && val&(uint64(1)<<(uint(code)%64)) != 0
}

func (p *linuxGamepad) closeDevice() {
	if p.device != nil {
		_ = p.device.Close()
	}
	p.device = nil
	p.deviceID = ""
	p.buttons = nil
	p.axes = nil
	p.lastAxisEvent = nil
	p.lastKeyEvent = time.Time{}
}
func (p *linuxGamepad) discover() {
	if p.device != nil || time.Since(p.lastScan) < 3*time.Second {
		return
	}
	p.lastScan = time.Now()
	entries, _ := filepath.Glob("/sys/class/input/event*/device/name")
	for _, entry := range entries {
		nameBytes, err := os.ReadFile(entry)
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(nameBytes))
		if !gamepadLooksLikeController(name) {
			continue
		}
		keyBits, keyErr := os.ReadFile(filepath.Join(filepath.Dir(entry), "capabilities", "key"))
		if keyErr == nil && !gamepadHasButton(string(keyBits), 304) && !gamepadHasButton(string(keyBits), 305) {
			continue
		}
		event := filepath.Base(filepath.Dir(filepath.Dir(entry)))
		path := "/dev/input/" + event
		file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			continue
		}
		busBytes, _ := os.ReadFile(filepath.Join(filepath.Dir(entry), "id", "bustype"))
		p.device = file
		p.deviceID = path
		p.name = name
		p.bt = strings.TrimSpace(string(busBytes)) == "0005"
		p.buttons = make(map[uint16]bool)
		p.axes = make(map[uint16]int32)
		p.lastAxisEvent = make(map[uint16]time.Time)
		return
	}
}

// Linux input_event auf ARM64 (DietPi 64bit): timeval(16), type(2), code(2), value(4).
// Die Funktion trennt das Protokoll von der Geräteerkennung und ist direkt testbar.
func (p *linuxGamepad) applyEvent(raw []byte) {
	if len(raw) < 24 {
		return
	}
	typ := binary.LittleEndian.Uint16(raw[16:18])
	code := binary.LittleEndian.Uint16(raw[18:20])
	val := int32(binary.LittleEndian.Uint32(raw[20:24]))
	if typ == 1 {
		p.buttons[code] = val != 0
		p.lastKeyEvent = time.Now()
	}
	if typ == 3 {
		p.axes[code] = val
		if p.lastAxisEvent == nil {
			p.lastAxisEvent = make(map[uint16]time.Time)
		}
		p.lastAxisEvent[code] = time.Now()
	}
	if typ == 0 && code == 3 { // SYN_DROPPED: event stream lost state
		p.buttons = make(map[uint16]bool)
		p.axes = make(map[uint16]int32)
	}
}

// Recheck the kernel's authoritative key/axis state on every snapshot.
// A missed evdev release must never leave MuPi running forever.
// EVIOCGKEY(96) and EVIOCGABS(code) on Linux, _IOC_READ=2.
func inputKeyPressed(bits []byte, code uint16) bool {
	idx := int(code) / 8
	return idx < len(bits) && bits[idx]&(1<<(code%8)) != 0
}
func gamepadIoctlRead(fd uintptr, request uintptr, dest unsafe.Pointer) bool {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, request, uintptr(dest))
	return errno == 0
}
func fallbackAxisOnProbeFailure(value int32, lastEvent, now time.Time) int32 {
	if lastEvent.IsZero() || now.Sub(lastEvent) > 250*time.Millisecond {
		return 0
	}
	return value
}
func (p *linuxGamepad) refreshKernelState() {
	if p.device == nil {
		return
	}
	fd := p.device.Fd()
	var keys [96]byte
	keyReq := uintptr((2 << 30) | (len(keys) << 16) | (int('E') << 8) | 0x18)
	if gamepadIoctlRead(fd, keyReq, unsafe.Pointer(&keys[0])) {
		for _, code := range []uint16{304, 305, 307, 308, 310, 311, 314, 315, 544, 545, 546, 547} {
			p.buttons[code] = inputKeyPressed(keys[:], code)
		}
	} else if time.Since(p.lastKeyEvent) > 250*time.Millisecond {
		// The event cache may contain a lost release. Fail safe rather than
		// trusting a pressed D-pad button forever when ioctl isn't available.
		for _, code := range []uint16{544, 545, 546, 547} {
			p.buttons[code] = false
		}
	}
	for _, code := range []uint16{0, 1, 16, 17} {
		var abs [6]int32
		absReq := uintptr((2 << 30) | (24 << 16) | (int('E') << 8) | 0x40 + int(code))
		if gamepadIoctlRead(fd, absReq, unsafe.Pointer(&abs[0])) {
			p.axes[code] = abs[0]
		} else {
			// Missing kernel verification must not preserve a held axis.
			p.axes[code] = fallbackAxisOnProbeFailure(
				p.axes[code], p.lastAxisEvent[code], time.Now())
		}
	}
}
func (p *linuxGamepad) snapshot() gamepadSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.discover()
	if p.device == nil {
		return gamepadSnapshot{}
	}
	fd := int(p.device.Fd())
	var raw [24]byte
	for i := 0; i < 256; i++ {
		n, err := unix.Read(fd, raw[:])
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
			break
		}
		if err != nil || n == 0 {
			p.closeDevice()
			return gamepadSnapshot{}
		}
		if n == 24 {
			p.applyEvent(raw[:])
		}
		if n != 24 {
			break
		}
	}
	p.refreshKernelState()
	b := p.buttons
	a := p.axes
	// ABS_HAT0X/Y (16/17), ABS_X/Y (0/1); Digital D-pad codes 544..547.
	return gamepadSnapshot{
		Connected: true, Bluetooth: p.bt, Name: p.name,
		Left:   b[546] || a[16] < 0 || a[0] < -14000,
		Right:  b[547] || a[16] > 0 || a[0] > 14000,
		Down:   b[545] || a[17] > 0 || a[1] > 14000,
		Up:     b[544] || a[17] < 0 || a[1] < -14000,
		Select: b[314], West: b[308], LeftShoulder: b[310],
		Sprint: b[311], // right shoulder / R1
		Mute:   b[307], // X / north face button
		Jump:   b[304], Music: b[305], Start: b[315],
	}
}
