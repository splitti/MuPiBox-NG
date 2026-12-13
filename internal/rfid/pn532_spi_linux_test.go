//go:build linux

package rfid

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestParsePN532SPIFrame(t *testing.T) {
	frame := pn532CommandFrame(0x02, nil)
	// Actual PN532 firmware response: TFI D5, cmd 03, IC 32, version, revision, support.
	data := []byte{0xD5, 0x03, 0x32, 0x01, 0x06, 0x07}
	sum := byte(0)
	for _, b := range data {
		sum += b
	}
	raw := append([]byte{0, 0, 0xFF, byte(len(data)), byte(-len(data))}, data...)
	raw = append(raw, -sum, 0)
	for _, tc := range []struct {
		name string
		raw  []byte
		want []byte
		ack  bool
		bad  bool
	}{
		{"ack", []byte{0, 0, 0xff, 0, 0xff, 0, 0, 0}, nil, true, false},
		{"firmware", append(bytes.Clone(raw), 0, 0, 0), data, false, false},
		{"truncated", raw[:len(raw)-1], nil, false, true},
		{"bad preamble", append([]byte{0xAA}, raw[1:]...), nil, false, true},
		{"bad checksum", func() []byte { b := bytes.Clone(raw); b[len(b)-2]++; return b }(), nil, false, true},
		{"bad length", func() []byte { b := bytes.Clone(raw); b[4]++; return b }(), nil, false, true},
		{"extended", []byte{0, 0, 0xff, 0xff, 0xff, 0, 0, 0}, nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ack, err := parsePN532SPIFrame(tc.raw)
			if (err != nil) != tc.bad {
				t.Fatalf("err=%v; want error=%v", err, tc.bad)
			}
			if tc.bad {
				return
			}
			if ack != tc.ack || !bytes.Equal(got, tc.want) {
				t.Fatalf("got data=%x ack=%v", got, ack)
			}
		})
	}
	if len(frame) == 0 {
		t.Fatal("command frame missing")
	}
}

func TestPN532GPIOAndSPICandidates(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{"serial0", "ttyAMA0", "spidev0.0"} {
		if err := os.WriteFile(filepath.Join(root, file), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	uart := DetectPN532GPIOUARTCandidates(root)
	if len(uart) != 2 || uart[0].ReaderType != ReaderTypePN532GPIOUART || uart[1].DevicePath != "/dev/ttyAMA0" {
		t.Fatalf("UART candidates: %+v", uart)
	}
	spi := DetectPN532SPICandidates(root)
	if len(spi) != 1 || spi[0].ReaderType != ReaderTypePN532SPI || spi[0].DevicePath != "/dev/spidev0.0" {
		t.Fatalf("SPI candidates: %+v", spi)
	}
}
