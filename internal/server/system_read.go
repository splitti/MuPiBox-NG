package server

import (
	"context"
	"sync"
	"time"
)

// A dead Wi-Fi chip makes the kernel wait seconds for every question about it
// (NG#156). Only one such read runs at a time, nobody waits long for it, and
// after a slow one the driver is left alone for a while: otherwise requests
// pile up and block the restart from the menu.
type boundedRead[T any] struct {
	mu        sync.Mutex
	last      T
	running   chan struct{} // closed when the read in flight is done
	notBefore time.Time
}

const (
	statusReadWait  = 700 * time.Millisecond
	statusReadSlow  = 2 * time.Second
	statusReadPause = 30 * time.Second
)

func (r *boundedRead[T]) read(read func() T, wait time.Duration) T {
	r.mu.Lock()
	done := r.running
	if done == nil {
		if time.Now().Before(r.notBefore) {
			defer r.mu.Unlock()
			return r.last
		}
		done = make(chan struct{})
		r.running = done
		go func() {
			start := time.Now()
			value := read()
			r.mu.Lock()
			r.last, r.running = value, nil
			if time.Since(start) >= statusReadSlow {
				r.notBefore = time.Now().Add(statusReadPause)
			}
			r.mu.Unlock()
			close(done)
		}()
	}
	r.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

type wirelessName struct{ iface, ssid string }

var (
	hostStatus boundedRead[SystemStatus]
	hostSSID   boundedRead[wirelessName]
)

// readWirelessSSID asks through the same guard: killing "iw" does not help
// while it hangs in the kernel.
func readWirelessSSID(ctx context.Context, iface string) string {
	if iface == "" {
		return ""
	}
	v := hostSSID.read(func() wirelessName {
		return wirelessName{iface, queryWirelessSSID(context.WithoutCancel(ctx), iface)}
	}, statusReadWait)
	if v.iface != iface {
		return ""
	}
	return v.ssid
}

func readSystemStatus() SystemStatus { return hostStatus.read(readHostStatus, statusReadWait) }
