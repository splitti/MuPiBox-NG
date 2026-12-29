package oled

import (
	"fmt"
	"strings"
)

// The views of the display.
const (
	ViewClock   = "clock"
	ViewPlaying = "playing"
	ViewVolume  = "volume"
	ViewPause   = "pause-overlay"
	ViewPlay    = "play-overlay"
	ViewMessage = "message" // start, update, rest, goodbye
	ViewQR      = "qr"
	ViewPicture = "picture"
)

// State is everything a picture is made from.
type State struct {
	View   string
	Mode   string // while playing: full, mix or lite
	Title  string
	Artist string
	Album  string
	// Seconds; a stream has no duration.
	Elapsed, Duration int
	Countdown         bool // show what is left instead of what has passed
	Stream            bool
	TitleClock        bool // radio and podcasts without a picture: title and large clock
	Track, Tracks     int
	Volume            int
	Shuffle, Repeat   bool
	Output            string // "", "headphones" or "bluetooth"
	WiFi              int    // 0..4 bars, -1 without
	Battery           int    // percent, -1 without
	Clock             string
	Message           string
	Picture           *Frame // ViewPicture, or the 128x50 picture of a card
	Code              [][]bool
}

// Scroll is what a too long line does: "loop", "once" or "off".
type Scroll struct {
	Mode    string
	Seconds float64 // since the line appeared
}

const (
	scrollSpeed = 28.0 // pixels per second
	scrollWait  = 1.6
	scrollGap   = 24
)

// offset is how far a line wider than the display has moved; moving reports
// whether it will move again.
func (s Scroll) offset(width int) (pixels int, cut, moving bool) {
	if width <= Width {
		return 0, false, false
	}
	if s.Mode == "off" {
		return 0, true, false
	}
	travel := float64(width - Width + scrollGap)
	run := travel / scrollSpeed
	cycle := 2*scrollWait + run
	t := s.Seconds
	if s.Mode == "once" {
		if t >= cycle {
			return 0, true, false
		}
	} else {
		t -= cycle * float64(int(t/cycle))
	}
	switch {
	case t < scrollWait:
		return 0, false, true
	case t < scrollWait+run:
		return int((t - scrollWait) * scrollSpeed), false, true
	}
	return int(travel), false, true
}

// line draws one line of text, scrolling or cut, and reports movement.
func (frame *Frame) line(y int, s string, scroll Scroll) bool {
	offset, cut, moving := scroll.offset(textFont.Length(s))
	if cut {
		r := []rune(s)
		s = string(r[:Width/textFont.W-1]) + "…"
	}
	frame.Text(textFont, -offset, y, s, 1)
	return moving
}

func (frame *Frame) centered(f *Font, y int, s string, scale int) {
	frame.Text(f, (Width-f.Length(s)*scale)/2, y, s, scale)
}

// timeText is minutes and seconds, up to 99:59.
func timeText(seconds int) string {
	if seconds < 0 {
		return "--:--"
	}
	if seconds > 99*60+59 {
		return ">99:59"
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

func (s State) time() string {
	if s.Countdown && !s.Stream && s.Duration > 0 {
		return "-" + timeText(max(0, s.Duration-s.Elapsed))
	}
	return timeText(s.Elapsed)
}

// statusLine: volume left; output, random, repeat, Wi-Fi and battery right.
func (frame *Frame) statusLine(s State) {
	frame.Text(textFont, 0, 0, fmt.Sprintf("♪%d", s.Volume), 1)
	x := Width
	if s.Battery >= 0 {
		x -= 16
		frame.Box(x, 2, 14, 7)
		frame.Fill(x+14, 4, 2, 3, true)
		frame.Fill(x+2, 4, min(100, s.Battery)/10, 3, true)
		x -= 4
	}
	if s.WiFi >= 0 {
		x -= 11
		for i := range 4 {
			height := 2
			if i < s.WiFi {
				height = 3 + 2*i
			}
			frame.Fill(x+3*i, 9-height, 2, height, true)
		}
		x -= 4
	}
	marks := ""
	switch s.Output {
	case "headphones":
		marks = "HP"
	case "bluetooth":
		marks = "BT"
	}
	if s.Shuffle {
		marks += " S"
	}
	if s.Repeat {
		marks += " R"
	}
	marks = strings.TrimSpace(marks)
	frame.Text(textFont, x-textFont.Length(marks), 0, marks, 1)
}

func (frame *Frame) progress(y int, s State) {
	frame.Box(0, y, Width, 4)
	if !s.Stream && s.Duration > 0 {
		frame.Fill(1, y+1, (Width-2)*min(s.Elapsed, s.Duration)/s.Duration, 2, true)
	}
}

func (frame *Frame) bottom(y int, s State) {
	if !s.Stream {
		frame.Text(textFont, 0, y, s.time(), 1)
	}
	if s.Tracks > 0 {
		count := fmt.Sprintf("%d/%d", s.Track, s.Tracks)
		frame.Text(textFont, Width-textFont.Length(count), y, count, 1)
	}
	frame.centered(textFont, y, s.Clock, 1)
}

// Render draws the state. moving reports that the picture changes by itself.
func Render(s State, height int, scroll Scroll) (frame *Frame, moving bool) {
	frame = NewFrame(height)
	small := height == 32
	switch s.View {
	case ViewPicture:
		if s.Picture != nil {
			// A 128x64 picture on a low panel shows its middle.
			top := (s.Picture.Height - height) / 2
			for y := range height {
				if sy := y + top; sy >= 0 && sy < s.Picture.Height {
					copy(frame.Pix[y*Width:(y+1)*Width], s.Picture.Pix[sy*Width:(sy+1)*Width])
				}
			}
		}
	case ViewQR:
		frame.code(s)
	case ViewVolume:
		frame.centered(textFont, 0, "♪", 1)
		if small {
			frame.centered(textFont, 9, fmt.Sprint(s.Volume), 1)
		} else {
			frame.centered(bigFont, 18, fmt.Sprint(s.Volume), 1)
		}
		frame.Box(4, height-10, 120, 8)
		frame.Fill(6, height-8, 116*max(0, min(100, s.Volume))/100, 4, true)
	case ViewPlay, ViewPause:
		size := height * 5 / 8
		top := (height - size) / 2
		if s.View == ViewPause {
			frame.Fill(64-size/2, top, size/3, size, true)
			frame.Fill(64+size/2-size/3, top, size/3, size, true)
		} else {
			for x := range size {
				half := (size - x) / 2
				frame.Fill(64-size/2+x, height/2-half, 1, 2*half, true)
			}
		}
	case ViewMessage:
		moving = frame.line((height-textFont.H)/2, s.Message, scroll)
		if !moving && textFont.Length(s.Message) <= Width {
			frame = NewFrame(height)
			frame.centered(textFont, (height-textFont.H)/2, s.Message, 1)
		}
	case ViewClock:
		if small {
			frame.centered(bigFont, (height-bigFont.H)/2, s.Clock, 1)
		} else {
			frame.statusLine(s)
			frame.centered(bigFont, 24, s.Clock, 1)
		}
	case ViewPlaying:
		moving = frame.playing(s, small, scroll)
	}
	return frame, moving
}

func (frame *Frame) playing(s State, small bool, scroll Scroll) (moving bool) {
	title := s.Title
	if s.Artist != "" && small {
		title = s.Artist + " – " + title
	}
	if s.TitleClock {
		y := 30
		if small {
			y = 10
		}
		moving = frame.line(0, title, scroll)
		frame.centered(textFont, y, s.Clock, 2)
		return moving
	}
	if small {
		moving = frame.line(0, title, scroll)
		frame.bottom(11, s)
		frame.progress(27, s)
		return moving
	}
	if s.Picture != nil {
		copy(frame.Pix, s.Picture.Pix[:Width*min(50, s.Picture.Height)])
		frame.bottom(53, s)
		return false
	}
	switch s.Mode {
	case "lite":
		frame.statusLine(s)
		big := s.time()
		if s.Track > 0 {
			big = fmt.Sprint(s.Track)
		} else if s.Stream {
			big = s.Clock
		}
		frame.centered(bigFont, 17, big, 1)
		frame.progress(46, s)
		return frame.line(53, s.Title, scroll)
	case "mix":
		moving = frame.line(0, s.Title, scroll)
		big := s.time()
		if s.Stream {
			big = s.Clock
		}
		frame.centered(bigFont, 20, big, 1)
		frame.progress(45, s)
		frame.bottom(52, s)
		return moving
	}
	frame.statusLine(s)
	moving = frame.line(12, s.Title, scroll)
	// Every line moves or none; a short one stays by itself.
	moving = frame.line(24, s.Artist, scroll) || moving
	moving = frame.line(35, s.Album, scroll) || moving
	frame.progress(47, s)
	frame.bottom(53, s)
	return moving
}

// code draws a QR code as large as it fits, dark modules on a lit ground.
func (frame *Frame) code(s State) {
	n := len(s.Code)
	if n == 0 {
		return
	}
	scale := max(1, frame.Height/(n+2))
	side := (n + 2) * scale
	left, top := 0, (frame.Height-side)/2
	frame.Fill(left, top, side, side, true)
	for y := range n {
		for x := range n {
			if s.Code[y][x] {
				frame.Fill(left+(x+1)*scale, top+(y+1)*scale, scale, scale, false)
			}
		}
	}
	// The address beside it, in as many pieces as it needs.
	columns := (Width - side - 2) / textFont.W
	r := []rune(s.Message)
	for y := 0; len(r) > 0 && columns > 0 && y+textFont.H <= frame.Height; y += textFont.H {
		cut := min(columns, len(r))
		frame.Text(textFont, side+2, y, string(r[:cut]), 1)
		r = r[cut:]
	}
}
