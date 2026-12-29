package oled

import (
	"fmt"
	"image"
)

// FromImage turns a picture into black and white dots: scaled to fit (not
// stretched), dark around it, transparent counts as dark.
func FromImage(img image.Image, height int) *Frame {
	out := NewFrame(height)
	b := img.Bounds()
	if b.Empty() {
		return out
	}
	scale := min(float64(Width)/float64(b.Dx()), float64(height)/float64(b.Dy()))
	w, h := max(1, int(float64(b.Dx())*scale+0.5)), max(1, int(float64(b.Dy())*scale+0.5))
	left, top := (Width-w)/2, (height-h)/2
	for y := range h {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+max(y*b.Dy()/h+1, (y+1)*b.Dy()/h)
		for x := range w {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+max(x*b.Dx()/w+1, (x+1)*b.Dx()/w)
			var sum, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					r, g, bl, _ := img.At(sx, sy).RGBA() // premultiplied
					sum += uint64(299*r+587*g+114*bl) / 1000
					n++
				}
			}
			out.Set(left+x, top+y, sum/n > 0x7FFF)
		}
	}
	return out
}

// Bytes packs the picture row by row, the first pixel in the highest bit.
func (f *Frame) Bytes() []byte {
	out := make([]byte, Width/8*f.Height)
	for i, on := range f.Pix {
		if on {
			out[i/8] |= 0x80 >> (i % 8)
		}
	}
	return out
}

// FromBytes is the reverse of Bytes.
func FromBytes(height int, data []byte) (*Frame, error) {
	if len(data) != Width/8*height {
		return nil, fmt.Errorf("oled: picture data of %d bytes", len(data))
	}
	f := NewFrame(height)
	for i := range f.Pix {
		f.Pix[i] = data[i/8]&(0x80>>(i%8)) != 0
	}
	return f, nil
}
