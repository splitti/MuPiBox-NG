package wakeup

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSignalWakesUpABlockedPoll(t *testing.T) {
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	woken := make(chan error, 1)
	go func() {
		pfd := []unix.PollFd{w.PollFD()}
		_, err := unix.Poll(pfd, -1) // block indefinitely; only Signal should wake this
		if err == nil && pfd[0].Revents&unix.POLLIN == 0 {
			err = errNoPollin
		}
		woken <- err
	}()

	time.Sleep(50 * time.Millisecond) // let the goroutine actually enter poll()
	if err := w.Signal(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-woken:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("poll() did not wake up promptly after Signal()")
	}
}

var errNoPollin = &pollinError{}

type pollinError struct{}

func (*pollinError) Error() string { return "poll returned without POLLIN set on the wakeup fd" }

func TestSignalCoalescesWithoutBlockingOrErroring(t *testing.T) {
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	// Many signals before anything drains the eventfd counter must never
	// block (EFD_NONBLOCK) or return an error -- eventfd coalesces them.
	for i := 0; i < 10; i++ {
		if err := w.Signal(); err != nil {
			t.Fatalf("signal %d: %v", i, err)
		}
	}
}

func TestCloseReleasesTheDescriptor(t *testing.T) {
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// A second raw close on the same fd must fail (EBADF) -- proving the
	// fd was actually released and not silently ignored.
	if err := unix.Close(w.FD()); err == nil {
		t.Fatal("expected the fd to already be closed")
	}
}
