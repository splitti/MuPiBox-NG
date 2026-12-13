package wireguard

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

// Subscribe to kernel link/address/route changes. A buffered signal and
// debounce keep bursts of DHCP and our own tunnel events cheap. The controller
// also polls while enabled, so subscription failure is not fatal.
func NetworkEvents(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_ROUTE)
		if err != nil {
			return
		}
		defer unix.Close(fd)
		groups := uint32(unix.RTMGRP_LINK | unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV6_IFADDR | unix.RTMGRP_IPV4_ROUTE | unix.RTMGRP_IPV6_ROUTE)
		if unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: groups}) != nil {
			return
		}
		buf := make([]byte, 8192)
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		var last time.Time
		for ctx.Err() == nil {
			n, e := unix.Poll(poll, 1000)
			if e == unix.EINTR {
				continue
			}
			if e != nil {
				return
			}
			if n == 0 {
				continue
			}
			_, _, e = unix.Recvfrom(fd, buf, 0)
			if e == unix.EAGAIN || e == unix.EINTR {
				continue
			}
			if e != nil {
				return
			}
			if time.Since(last) < time.Second {
				continue
			}
			last = time.Now()
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out
}
