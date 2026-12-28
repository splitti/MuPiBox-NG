package oled

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

func lit(f *Frame) (n int) {
	for _, on := range f.Pix {
		if on {
			n++
		}
	}
	return n
}

func sample(view, mode string) State {
	return State{View: view, Mode: mode, Title: "Die drei ??? und der Super-Papagei – Kapitel 1", Artist: "Ärger Ωμέγα Привет", Album: "Folge 1",
		Elapsed: 67, Duration: 600, Track: 3, Tracks: 12, Volume: 40, WiFi: 3, Battery: 70, Clock: "18:05", Shuffle: true, Output: "bluetooth",
		Message: "http://192.0.2.10:8090/"}
}

func TestScreens(t *testing.T) {
	code := [][]bool{}
	for y := range 25 {
		row := make([]bool, 25)
		for x := range row {
			row[x] = (x+y)%2 == 0
		}
		code = append(code, row)
	}
	var shots []*Frame
	for _, height := range []int{64, 32} {
		for _, c := range [][2]string{{ViewPlaying, "full"}, {ViewPlaying, "mix"}, {ViewPlaying, "lite"}, {ViewClock, ""}, {ViewVolume, ""}, {ViewPause, ""}, {ViewPlay, ""}, {ViewMessage, ""}, {ViewQR, ""}} {
			s := sample(c[0], c[1])
			s.Code = code
			f, _ := Render(s, height, Scroll{Mode: "loop"})
			if f.Height != height || lit(f) < 20 {
				t.Fatal(height, c, lit(f))
			}
			shots = append(shots, f)
		}
	}
	// For a look by eye: OLED_SHOTS=file.png
	if path := os.Getenv("OLED_SHOTS"); path != "" {
		img := image.NewGray(image.Rect(0, 0, 3*(Width+4), 6*68))
		for i, f := range shots {
			for y := range f.Height {
				for x := range Width {
					c := color.Gray{40}
					if f.Pix[y*Width+x] {
						c = color.Gray{255}
					}
					img.SetGray(i%3*(Width+4)+x, i/3*68+y, c)
				}
			}
		}
		out, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		if err := png.Encode(out, img); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEveryLanguageHasItsLetters(t *testing.T) {
	for _, r := range "äöüßÉèêçñåøæ" + "čřžłąęőű" + "ΑΒΓΔαβγδάέ" + "АБВГДабвгдіїєґ" + "…–♪" {
		if _, ok := textFont.glyphs[r]; !ok {
			t.Error("missing", string(r))
		}
	}
	if got := bigFont.Length("18:05"); got > Width {
		t.Fatal(got)
	}
}

func TestLongLinesScrollCutOrRest(t *testing.T) {
	long := strings.Repeat("Wort ", 10)
	width := textFont.Length(long)
	for _, c := range []struct {
		scroll      Scroll
		moved       bool
		cut, moving bool
	}{
		{Scroll{"loop", 0}, false, false, true},
		{Scroll{"loop", 4}, true, false, true},
		{Scroll{"once", 4}, true, false, true},
		{Scroll{"once", 100}, false, true, false},
		{Scroll{"off", 4}, false, true, false},
	} {
		offset, cut, moving := c.scroll.offset(width)
		if (offset > 0) != c.moved || cut != c.cut || moving != c.moving {
			t.Fatal(c.scroll, offset, cut, moving)
		}
	}
	if _, cut, moving := (Scroll{"loop", 9}).offset(Width); cut || moving {
		t.Fatal("a line that fits stays")
	}
}
