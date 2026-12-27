// Package memguard watches the free memory while an app is open. The Raspberry
// Pi kernel starts with the memory controller off (cgroup_disable=memory), so
// a systemd MemoryMax is accepted there and has no effect.
package memguard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"time"
)

// Readings follow the distance to the reserve. A runaway page takes 80 MB per
// second on a Pi 4 and a native program more than 200; a fixed interval that
// is cheap enough for hours would come too late for those.
const (
	slowest  = 250 * time.Millisecond
	fastest  = 20 * time.Millisecond
	fastFill = 400 * mib // per second
)

const mib = 1 << 20

// Free returns the memory of the box and what is still available, in bytes.
func Free() (total, available int64, err error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	return read(f, make([]byte, 512))
}

// read needs the first lines only. An open file and a buffer from outside
// keep it from asking for memory when there is none.
func read(f io.ReaderAt, buf []byte) (total, available int64, err error) {
	n, err := f.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		return 0, 0, err
	}
	total, ok1 := field(buf[:n], "MemTotal:")
	available, ok2 := field(buf[:n], "MemAvailable:")
	if !ok1 || !ok2 || total <= 0 {
		return 0, 0, errors.New("free memory unknown")
	}
	return total, available, nil
}

func field(text []byte, name string) (int64, bool) {
	_, rest, found := bytes.Cut(text, []byte(name))
	line, _, whole := bytes.Cut(rest, []byte("\n"))
	number, isKB := bytes.CutSuffix(bytes.TrimSpace(line), []byte(" kB"))
	if !found || !whole || !isKB {
		return 0, false
	}
	kb, err := strconv.ParseInt(string(number), 10, 64)
	return kb << 10, err == nil && kb >= 0
}

// Reserve is what player, interface and system keep for themselves: an eighth
// of the memory, at least 64 and at most 200 MB.
func Reserve(total int64) int64 {
	return min(max(total/8, 64*mib), 200*mib)
}

// Watch calls low once when the free memory falls below the reserve, and
// returns then or when ctx ends. It must only run while an app is open.
func Watch(ctx context.Context, low func()) error {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 512)
	watch(ctx, func() (int64, int64, error) { return read(f, buf) }, low)
	return nil
}

func watch(ctx context.Context, free func() (int64, int64, error), low func()) {
	next := time.NewTimer(0)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
		}
		wait := fastest
		if total, available, err := free(); err == nil {
			spare := available - Reserve(total)
			if spare < 0 {
				low()
				return
			}
			wait = pause(spare)
		}
		next.Reset(wait)
	}
}

// pause is the time in which even a fast program cannot use up the spare
// memory.
func pause(spare int64) time.Duration {
	return min(max(time.Duration(spare*int64(time.Second)/fastFill), fastest), slowest)
}
