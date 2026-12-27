package server

import (
	"bytes"
	"context"
	"log"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// udevEvents is the netlink group on which udev repeats every kernel event
// once its database is up to date. Only root can send there; a message is
// used as a hint to look, never as data.
const udevEvents = 2

func watchBlockDevices(ctx context.Context, changed func()) {
	for ctx.Err() == nil {
		if err := readBlockDeviceEvents(ctx, changed); err != nil && ctx.Err() == nil {
			log.Printf("USB media: device events: %v", err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Minute):
				changed() // something may have been missed
			}
		}
	}
}

func readBlockDeviceEvents(ctx context.Context, changed func()) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_KOBJECT_UEVENT)
	if err != nil {
		return err
	}
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: udevEvents}); err != nil {
		_ = unix.Close(fd)
		return err
	}
	socket := os.NewFile(uintptr(fd), "uevent")
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	buffer := make([]byte, 16<<10)
	for {
		n, err := socket.Read(buffer)
		if err != nil {
			if pathErr, ok := err.(*os.PathError); ok && pathErr.Err == unix.ENOBUFS {
				changed() // events were lost, so look
				continue
			}
			return err
		}
		if bytes.Contains(buffer[:n], []byte("SUBSYSTEM=block\x00")) {
			changed()
		}
	}
}
