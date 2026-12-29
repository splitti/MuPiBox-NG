package oled

import (
	"errors"
	"math/rand"
	"testing"
)

// fakeChip reads the messages the way the controller does and keeps its memory.
type fakeChip struct {
	controller            string
	ram                   [8][132]byte
	column, page          int
	first, last           int // column window, horizontal mode
	on, fail              bool
	data, largestTransfer int
}

func (c *fakeChip) Close() error { return nil }

func (c *fakeChip) Write(b []byte) error {
	if c.fail {
		return errors.New("no answer")
	}
	c.largestTransfer = max(c.largestTransfer, len(b))
	if b[0] == 0x40 {
		for _, v := range b[1:] {
			c.ram[c.page][c.column] = v
			c.data++
			c.column++
			if c.controller != SH1106 && c.column > c.last {
				c.column = c.first
			}
		}
		return nil
	}
	args := map[byte]int{0xD5: 1, 0xA8: 1, 0xD3: 1, 0x8D: 1, 0x20: 1, 0xDA: 1, 0x81: 1, 0xD9: 1, 0xDB: 1, 0xAD: 1, 0x21: 2, 0x22: 2}
	for i := 1; i < len(b); i += 1 + args[b[i]] {
		switch op := b[i]; {
		case op == 0xAE:
			c.on = false
		case op == 0xAF:
			c.on = true
		case op == 0x21:
			c.first, c.last, c.column = int(b[i+1]), int(b[i+2]), int(b[i+1])
		case op == 0x22:
			c.page = int(b[i+1])
		case c.controller == SH1106 && op >= 0xB0 && op <= 0xB7:
			c.page = int(op - 0xB0)
		case c.controller == SH1106 && op <= 0x0F:
			c.column = c.column&0xF0 | int(op)
		case c.controller == SH1106 && op >= 0x10 && op <= 0x1F:
			c.column = c.column&0x0F | int(op-0x10)<<4
		}
	}
	return nil
}

// picture reads back what the glass shows.
func (c *fakeChip) picture(height int) *Frame {
	offset := 0
	if c.controller == SH1106 {
		offset = 2
	}
	f := NewFrame(height)
	for y := range height {
		for x := range Width {
			f.Set(x, y, c.ram[y/8][x+offset]&(1<<(y%8)) != 0)
		}
	}
	return f
}

func same(t *testing.T, got, want *Frame, rotate bool) {
	t.Helper()
	for y := range want.Height {
		for x := range Width {
			wx, wy := x, y
			if rotate {
				wx, wy = Width-1-x, want.Height-1-y
			}
			if got.Pix[y*Width+x] != want.Pix[wy*Width+wx] {
				t.Fatalf("pixel %d,%d differs", x, y)
			}
		}
	}
}

func TestEveryPanelShowsThePicture(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	for _, controller := range []string{SSD1306, SH1106, SSD1309} {
		for _, height := range []int{32, 64} {
			for _, rotate := range []bool{false, true} {
				chip := &fakeChip{controller: controller}
				p, err := Open(chip, Config{Controller: controller, Height: height, Rotate: rotate, Contrast: 127})
				if err != nil || chip.on {
					t.Fatal("open:", err, chip.on)
				}
				f := NewFrame(height)
				for i := range f.Pix {
					f.Pix[i] = random.Intn(2) == 0
				}
				if err := p.Show(f); err != nil || !chip.on {
					t.Fatal("show:", err)
				}
				same(t, chip.picture(height), f, rotate)
				sent := chip.data
				if err := p.Show(f); err != nil || chip.data != sent {
					t.Fatal("an unchanged picture was sent again")
				}
				f.Set(70, 20, !f.Pix[20*Width+70])
				if err := p.Show(f); err != nil || chip.data != sent+chunk {
					t.Fatal("one pixel should send one piece:", chip.data-sent, err)
				}
				same(t, chip.picture(height), f, rotate)
				if chip.largestTransfer > chunk+1 {
					t.Fatal("transfer too long for a shared bus:", chip.largestTransfer)
				}
			}
		}
	}
}

func TestAfterAFailureEverythingIsSentAgain(t *testing.T) {
	chip := &fakeChip{controller: SSD1306}
	p, _ := Open(chip, Config{Controller: SSD1306, Height: 64})
	f := NewFrame(64)
	if err := p.Show(f); err != nil {
		t.Fatal(err)
	}
	f.Set(0, 0, true)
	chip.fail = true
	if p.Show(f) == nil {
		t.Fatal("no error from a silent display")
	}
	chip.fail = false
	before := chip.data
	if err := p.Show(f); err != nil || chip.data-before != Width*8 {
		t.Fatal(chip.data-before, err)
	}
	same(t, chip.picture(64), f, false)
}

func TestOpenRejectsUnknownHardware(t *testing.T) {
	for _, c := range []Config{{Controller: "x", Height: 64}, {Controller: SSD1306, Height: 48}} {
		if _, err := Open(&fakeChip{}, c); err == nil {
			t.Fatal(c)
		}
	}
}
