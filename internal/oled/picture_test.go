package oled

import (
	"image"
	"image/color"
	"testing"
)

func TestPictureIsFittedNotStretched(t *testing.T) {
	// A white square becomes a square in the middle, dark left and right.
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	f := FromImage(img, 50)
	if !f.Pix[25*Width+64] || f.Pix[25*Width+30] || f.Pix[25*Width+97] || !f.Pix[25*Width+39] || !f.Pix[25*Width+88] {
		t.Fatal("not fitted")
	}
	back, err := FromBytes(50, f.Bytes())
	if err != nil || string(back.Bytes()) != string(f.Bytes()) {
		t.Fatal(err)
	}
	if _, err := FromBytes(64, f.Bytes()); err == nil {
		t.Fatal("wrong size taken")
	}
	img.Set(0, 0, color.Transparent)
	if FromImage(image.NewRGBA(image.Rect(0, 0, 10, 10)), 64).Bytes()[500] != 0 {
		t.Fatal("transparent must be dark")
	}
}
