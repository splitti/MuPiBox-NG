//go:build linux

package rfid

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"mupibox/internal/wakeup"
)

// Exercise the complete HSU startup exchange, including wakeup framing,
// ACK/response separation and RF configuration, against a simulated PN532.
func TestPN532UARTInitializationHSU(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[0])
	peer := os.NewFile(uintptr(fds[1]), "simulated-pn532")
	defer peer.Close()
	wake, err := wakeup.New()
	if err != nil {
		t.Fatal(err)
	}
	defer wake.Close()
	reader := &PN532UARTReader{fd: fds[0], wake: wake}

	steps := []struct {
		command  byte
		params   []byte
		response []byte
		wakeup   bool
	}{
		{0x02, nil, []byte{0x32, 0x01, 0x06, 0x07}, true},
		{0x14, []byte{0x01, 0x14, 0x01}, []byte{0x15}, true},
		{0x32, []byte{0x05, 0xFF, 0x01, 0x01}, nil, false},
	}
	done := make(chan error, 1)
	go func() {
		for _, step := range steps {
			want := pn532CommandFrame(step.command, step.params)
			if step.wakeup {
				want = pn532WakeupCommandFrame(step.command, step.params)
			}
			received := make([]byte, len(want))
			if _, err := io.ReadFull(peer, received); err != nil {
				done <- fmt.Errorf("read 0x%02X: %w", step.command, err)
				return
			}
			if !bytes.Equal(received, want) {
				done <- fmt.Errorf("command 0x%02X: got % X, want % X", step.command, received, want)
				return
			}
			payload := append([]byte{pn532PN532ToHost, step.command + 1}, step.response...)
			packet := []byte{0x00, 0x00, 0xFF, byte(len(payload)), byte(-len(payload))}
			checksum := byte(0)
			for _, value := range payload {
				checksum += value
			}
			packet = append(packet, payload...)
			packet = append(packet, -checksum, 0x00)
			reply := append([]byte{0x00, 0x00, 0xFF, 0x00, 0xFF, 0x00}, packet...)
			if _, err := peer.Write(reply); err != nil {
				done <- fmt.Errorf("reply 0x%02X: %w", step.command, err)
				return
			}
		}
		done <- nil
	}()

	if err := reader.initialize(); err != nil {
		t.Fatalf("initialization failed: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PN532 simulator did not finish")
	}
}
