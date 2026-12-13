//go:build linux

package server

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestGamepadNameHeuristic(t *testing.T) {
	for _, name := range []string{"Xbox Wireless Controller", "8BitDo Pro 2", "Sony DualSense", "Nintendo Switch Pro Controller"} {
		if !gamepadLooksLikeController(name) {
			t.Errorf("not detected: %s", name)
		}
	}
	for _, name := range []string{"AT Translated Set 2 keyboard", "Touchscreen", "USB Mouse"} {
		if gamepadLooksLikeController(name) {
			t.Errorf("false detection: %s", name)
		}
	}
}
func TestGamepadEventDecode(t *testing.T) {
	p := &linuxGamepad{buttons: map[uint16]bool{}, axes: map[uint16]int32{}}
	event := func(typ uint16, code uint16, val int32) []byte {
		buf := make([]byte, 24)
		binary.LittleEndian.PutUint16(buf[16:], typ)
		binary.LittleEndian.PutUint16(buf[18:], code)
		binary.LittleEndian.PutUint32(buf[20:], uint32(val))
		return buf
	}
	p.applyEvent(event(1, 304, 1))
	p.applyEvent(event(3, 16, -1))
	if !p.buttons[304] || p.axes[16] != -1 {
		t.Fatalf("unexpected state: %+v %+v", p.buttons, p.axes)
	}
	p.applyEvent(event(1, 304, 0))
	if p.buttons[304] {
		t.Fatal("release not recognized")
	}
	p.applyEvent(event(1, 311, 1)) // R1 shoulder sprint
	if !p.buttons[311] {
		t.Fatal("sprint key not decoded")
	}
	p.applyEvent(event(1, 547, 1)) // right D-pad
	p.applyEvent(event(0, 3, 0))   // SYN_DROPPED: state no longer reliable
	if len(p.buttons) != 0 || len(p.axes) != 0 {
		t.Fatal("dropped input event stream must clear stuck directions")
	}
}

func TestGamepadButtonBitmap(t *testing.T) {
	// bit 304 is bit 48 in word 4 (counted from the right).
	if !gamepadHasButton("1000000000000 0 0 0 0", 304) {
		t.Fatal("BTN_SOUTH not recognized")
	}
	if gamepadHasButton("1000000000000 0 0 0 0", 305) {
		t.Fatal("false positive BTN_EAST")
	}
}

func TestInputKeyPressedKernelBitmap(t *testing.T) {
	keys := make([]byte, 96)
	keys[311/8] |= 1 << (311 % 8)
	keys[547/8] |= 1 << (547 % 8)
	if !inputKeyPressed(keys, 311) || !inputKeyPressed(keys, 547) ||
		inputKeyPressed(keys, 546) || inputKeyPressed(keys, 304) {
		t.Fatal("kernel bitmap decoding must distinguish held and released buttons")
	}
	if inputKeyPressed(keys, 900) {
		t.Fatal("out of range bitmap access")
	}
}

func TestStaleUnverifiedControllerAxisCannotStayHeld(t *testing.T) {
	now := time.Now()
	if v := fallbackAxisOnProbeFailure(-32767, now.Add(-300*time.Millisecond), now); v != 0 {
		t.Fatalf("stale left axis remained active: %d", v)
	}
	if v := fallbackAxisOnProbeFailure(32767, time.Time{}, now); v != 0 {
		t.Fatalf("unverified right axis remained active: %d", v)
	}
	if v := fallbackAxisOnProbeFailure(24500, now.Add(-50*time.Millisecond), now); v != 24500 {
		t.Fatalf("fresh axis was discarded: %d", v)
	}
}
