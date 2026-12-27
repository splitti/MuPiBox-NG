//go:build linux

package wled

// WLED over USB serial (https://kno.wled.ge/interfaces/serial/): the same JSON
// objects at 115200 baud. A port stays open, because opening it restarts many
// boards.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const serialPrefix = "serial:"

var (
	// serialPath limits which device files can be named. Tests replace it.
	serialPath = regexp.MustCompile(`^/dev/tty(USB|ACM)[0-9]{1,2}$`)
	// How long a board may take to answer after the port was opened.
	serialBoot = 5 * time.Second

	serialMu    sync.Mutex
	serialPorts = map[string]*os.File{}
)

// SerialAddresses lists the USB serial ports without opening any of them.
func SerialAddresses() []string {
	out := []string{}
	for _, pattern := range []string{"/dev/ttyUSB*", "/dev/ttyACM*"} {
		found, _ := filepath.Glob(pattern)
		for _, path := range found {
			if serialPath.MatchString(path) && len(out) < 16 {
				out = append(out, serialPrefix+path)
			}
		}
	}
	return out
}

func openSerial(ctx context.Context, path string) (*os.File, error) {
	if f := serialPorts[path]; f != nil {
		return f, nil
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("serial port not available")
	}
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err == nil {
		t.Iflag, t.Oflag, t.Lflag = 0, 0, 0
		t.Cflag = unix.CS8 | unix.CREAD | unix.CLOCAL | unix.B115200
		t.Ispeed, t.Ospeed = unix.B115200, unix.B115200
		err = unix.IoctlSetTermios(fd, unix.TCSETS, t)
	}
	if err != nil {
		unix.Close(fd)
		return nil, errors.New("not a serial port")
	}
	f := os.NewFile(uintptr(fd), path)
	// Opening restarts many boards: wait until it answers, not a fixed time.
	until := time.Now().Add(serialBoot)
	if d, ok := ctx.Deadline(); ok && d.Before(until) {
		until = d
	}
	for ctx.Err() == nil && time.Now().Before(until) {
		var reply struct {
			Info struct {
				Brand string `json:"brand"`
			} `json:"info"`
		}
		if exchange(f, []byte(`{"v":true}`), &reply, time.Now().Add(500*time.Millisecond)) == nil && reply.Info.Brand == "WLED" {
			serialPorts[path] = f
			return f, nil
		}
	}
	f.Close()
	return nil, errors.New("no WLED device answers on this port")
}

func exchange(f *os.File, raw []byte, out any, deadline time.Time) error {
	_ = f.SetDeadline(deadline)
	if out != nil {
		// Old output must not be taken for the answer.
		_ = unix.IoctlSetInt(int(f.Fd()), unix.TCFLSH, unix.TCIFLUSH)
		_ = unix.SetNonblock(int(f.Fd()), true)
	}
	if _, err := f.Write(append(raw, '\n')); err != nil || out == nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(f, maxReply)).Decode(out)
}

// Prepare opens the port of a serial device ahead of time, so that the command
// sent while the box shuts down does not have to wait for the board.
func Prepare(ctx context.Context, address string) {
	if path, ok := parseSerial(address); ok {
		serialMu.Lock()
		defer serialMu.Unlock()
		_, _ = openSerial(ctx, path)
	}
}

// serialCall writes one JSON object and, if out is given, reads the answer.
func serialCall(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	serialMu.Lock()
	defer serialMu.Unlock()
	f, err := openSerial(ctx, path)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	err = exchange(f, raw, out, deadline)
	if err != nil {
		f.Close()
		delete(serialPorts, path)
		return errors.New("WLED device not reachable")
	}
	return nil
}

func parseSerial(address string) (string, bool) {
	path, ok := strings.CutPrefix(address, serialPrefix)
	return path, ok && serialPath.MatchString(path)
}
