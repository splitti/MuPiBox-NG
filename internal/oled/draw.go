package oled

import (
	_ "embed"
	"unicode"
)

//go:embed font-text.bin
var textData []byte

//go:embed font-big.bin
var bigData []byte

// Font is a fixed width bitmap font (DejaVu Sans Mono, LICENSES/font-dejavu.txt).
type Font struct {
	W, H   int
	glyphs map[rune][]byte
}

func loadFont(data []byte) *Font {
	f := &Font{W: int(data[0]), H: int(data[1]), glyphs: map[rune][]byte{}}
	size := (f.W + 7) / 8 * f.H
	for i := 2; i+3+size <= len(data); i += 3 + size {
		f.glyphs[rune(data[i])<<16|rune(data[i+1])<<8|rune(data[i+2])] = data[i+3 : i+3+size]
	}
	return f
}

var (
	textFont = loadFont(textData)
	bigFont  = loadFont(bigData)
)

// Length is the width of the string in pixels.
func (f *Font) Length(s string) int { return len([]rune(s)) * f.W }

func (f *Font) glyph(r rune) []byte {
	if g, ok := f.glyphs[r]; ok {
		return g
	}
	if unicode.IsSpace(r) {
		return nil
	}
	return f.glyphs['?']
}

// Text draws s with its top left corner at x, y. scale enlarges every pixel.
func (frame *Frame) Text(f *Font, x, y int, s string, scale int) {
	stride := (f.W + 7) / 8
	for _, r := range s {
		if g := f.glyph(r); g != nil && x < Width && x+f.W*scale > 0 {
			for gy := range f.H {
				for gx := range f.W {
					if g[gy*stride+gx/8]&(0x80>>(gx%8)) != 0 {
						frame.Fill(x+gx*scale, y+gy*scale, scale, scale, true)
					}
				}
			}
		}
		x += f.W * scale
	}
}

// Fill sets a rectangle.
func (frame *Frame) Fill(x, y, w, h int, on bool) {
	for dy := range h {
		for dx := range w {
			frame.Set(x+dx, y+dy, on)
		}
	}
}

// Box draws the outline of a rectangle.
func (frame *Frame) Box(x, y, w, h int) {
	frame.Fill(x, y, w, 1, true)
	frame.Fill(x, y+h-1, w, 1, true)
	frame.Fill(x, y, 1, h, true)
	frame.Fill(x+w-1, y, 1, h, true)
}
