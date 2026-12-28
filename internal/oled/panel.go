// Package oled draws on a small SSD1306, SH1106 or SSD1309 display on I2C.
//
// The start-up commands and column offsets follow the OLED extension of
// MuPiBox Classic (MIT, Copyright MuPiBox.de).
package oled

import (
	"errors"
	"fmt"
)

// Width of all supported panels in pixels.
const Width = 128

// The supported controllers.
const (
	SSD1306 = "ssd1306"
	SH1106  = "sh1106"
	SSD1309 = "ssd1309"
)

// Bus sends one I2C message to the display.
type Bus interface {
	Write([]byte) error
	Close() error
}

// Config is what a panel needs to know about its glass.
type Config struct {
	Controller string
	Height     int // 32 or 64
	Rotate     bool
	Contrast   uint8
}

// Frame is a picture of the panel: Pix[y*Width+x] is true for a lit pixel.
type Frame struct {
	Height int
	Pix    []bool
}

// NewFrame is a dark picture.
func NewFrame(height int) *Frame { return &Frame{Height: height, Pix: make([]bool, Width*height)} }

// Set lights or darkens a pixel; outside the picture nothing happens.
func (f *Frame) Set(x, y int, on bool) {
	if x >= 0 && x < Width && y >= 0 && y < f.Height {
		f.Pix[y*Width+x] = on
	}
}

// pages packs the picture the way the chip stores it: bands of eight rows, one
// byte for each column, the top row in bit 0.
func (f *Frame) pages(rotate bool) []byte {
	out := make([]byte, Width*f.Height/8)
	for y := range f.Height {
		for x := range Width {
			if !f.Pix[y*Width+x] {
				continue
			}
			tx, ty := x, y
			if rotate {
				tx, ty = Width-1-x, f.Height-1-y
			}
			out[ty/8*Width+tx] |= 1 << (ty % 8)
		}
	}
	return out
}

// chunk keeps single transfers short: the card reader and the battery board
// may share the bus.
const chunk = 32

// Panel is one display. It is not safe for concurrent use.
type Panel struct {
	bus    Bus
	config Config
	shown  []byte // what is in the chip's memory; nil if unknown
	on     bool
}

// Open starts the panel. It stays dark until the first picture is in.
func Open(bus Bus, c Config) (*Panel, error) {
	if c.Height != 32 && c.Height != 64 {
		return nil, fmt.Errorf("oled: unsupported height %d", c.Height)
	}
	pins := byte(0x12)
	if c.Height == 32 {
		pins = 0x02
	}
	var setup []byte
	switch c.Controller {
	case SH1106:
		setup = []byte{0xAE, 0xD5, 0x80, 0xA8, byte(c.Height - 1), 0xD3, 0x00, 0x40, 0xAD, 0x8B, 0xA1, 0xC8, 0xDA, pins, 0x81, c.Contrast, 0xD9, 0x22, 0xDB, 0x35, 0xA4, 0xA6}
	case SSD1306, SSD1309:
		// The SSD1309 has no charge pump and ignores 0x8D 0x14.
		setup = []byte{0xAE, 0xD5, 0x80, 0xA8, byte(c.Height - 1), 0xD3, 0x00, 0x40, 0x8D, 0x14, 0x20, 0x00, 0xA1, 0xC8, 0xDA, pins, 0x81, c.Contrast, 0xD9, 0xF1, 0xDB, 0x40, 0xA4, 0xA6}
	default:
		return nil, errors.New("oled: unknown controller")
	}
	p := &Panel{bus: bus, config: c}
	return p, p.command(setup...)
}

func (p *Panel) command(values ...byte) error {
	return p.bus.Write(append([]byte{0x00}, values...))
}

// SetContrast changes the brightness.
func (p *Panel) SetContrast(v uint8) error {
	p.config.Contrast = v
	return p.command(0x81, v)
}

// Off darkens the panel. Its memory counts as lost.
func (p *Panel) Off() error {
	p.shown = nil
	p.on = false
	return p.command(0xAE)
}

// Show puts the picture on the panel and switches it on. Only the parts that
// changed are sent.
func (p *Panel) Show(f *Frame) error {
	if f.Height != p.config.Height {
		return fmt.Errorf("oled: picture of height %d on a panel of %d", f.Height, p.config.Height)
	}
	data := f.pages(p.config.Rotate)
	offset := 0
	if p.config.Controller == SH1106 {
		offset = 2 // 132 columns of memory, the glass shows the middle 128
	}
	for start := 0; start < len(data); start += chunk {
		end := start + chunk
		if p.shown != nil && string(p.shown[start:end]) == string(data[start:end]) {
			continue
		}
		page, column := byte(start/Width), start%Width
		var err error
		if p.config.Controller == SH1106 {
			column += offset
			err = p.command(0xB0+page, byte(column&0x0F), 0x10+byte(column>>4))
		} else {
			err = p.command(0x21, byte(column), byte(column+chunk-1), 0x22, page, page)
		}
		if err == nil {
			err = p.bus.Write(append([]byte{0x40}, data[start:end]...))
		}
		if err != nil {
			p.shown = nil // unknown now: send everything next time
			return err
		}
		if p.shown != nil {
			copy(p.shown[start:end], data[start:end])
		}
	}
	if p.shown == nil {
		p.shown = append([]byte(nil), data...)
	}
	// On only now, so a waking panel does not flash the old picture.
	if !p.on {
		if err := p.command(0xAF); err != nil {
			return err
		}
		p.on = true
	}
	return nil
}
