//go:build linux

package wled

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"regexp"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A pseudo terminal stands in for the controller.
func TestSerialDevice(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo terminals:", err)
	}
	defer master.Close()
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Skip(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Skip(err)
	}
	path := fmt.Sprintf("/dev/pts/%d", n)
	oldPath, oldBoot := serialPath, serialBoot
	serialPath, serialBoot = regexp.MustCompile(`^/dev/pts/[0-9]+$`), 3*time.Second
	defer func() {
		serialPath, serialBoot = oldPath, oldBoot
		if f := serialPorts[path]; f != nil {
			f.Close()
			delete(serialPorts, path)
		}
	}()
	lines := make(chan string, 4)
	go func() {
		s := bufio.NewScanner(master)
		for s.Scan() {
			lines <- s.Text()
			if s.Text() == `{"v":true}` {
				fmt.Fprint(master, `{"state":{"on":true,"bri":7},"info":{"brand":"WLED","name":"Desk","mac":"bb"}}`+"\n")
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	status, err := Read(ctx, serialPrefix+path)
	if err != nil || status.Name != "Desk" || status.Brightness != 7 {
		t.Fatal(status, err)
	}
	<-lines // the handshake
	<-lines // the read
	off := false
	if err = Send(ctx, serialPrefix+path, Command{On: &off}); err != nil {
		t.Fatal(err)
	}
	if got := <-lines; got != `{"on":false}` {
		t.Fatal(got)
	}
}

func TestSerialPathsAreLimited(t *testing.T) {
	for _, bad := range []string{"serial:/dev/sda", "serial:/dev/ttyS0", "serial:/dev/ttyUSB0/../sda", "serial:", "serial:/tmp/x"} {
		if _, err := ParseAddress(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := ParseAddress("serial:/dev/ttyACM0"); err != nil {
		t.Fatal(err)
	}
}
