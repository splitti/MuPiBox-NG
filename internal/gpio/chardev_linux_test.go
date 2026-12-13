package gpio

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"mupibox/internal/wakeup"
)

// newFIFOPeer creates a FIFO and opens a keep-alive O_RDWR peer on it (a
// Linux-specific extension that never blocks, unlike O_WRONLY/O_RDONLY
// which each block until the other side connects) so a subsequently
// opened O_RDONLY reader behaves like a live, connected-but-idle
// character device: open() succeeds immediately, and Read() genuinely
// blocks until data arrives.
func newFIFOPeer(t *testing.T, name string) (fifoPath string, peer *os.File) {
	t.Helper()
	fifoPath = filepath.Join(t.TempDir(), name)
	if err := syscall.Mkfifo(fifoPath, 0600); err != nil {
		t.Fatal(err)
	}
	peer, err := os.OpenFile(fifoPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	return fifoPath, peer
}

// TestReadFullGPIOWakesUpImmediatelyViaEventfd guards the real hazard
// confirmed for internal/rfid's evdev reader: a plain blocking read(2) on
// a fd with no data available is not reliably interrupted by another
// goroutine closing that same fd (a genuine Unix/Go pitfall -- an earlier
// os.File-based version of this code hung this exact scenario for 120s in
// CI). The fix polls the device fd together with a dedicated eventfd and
// signals only that eventfd, so this proves both correctness (readFullGPIO
// returns) and near-instant wakeup (no artificial poll-interval latency)
// without ever closing the device fd from outside its owning goroutine.
func TestReadFullGPIOWakesUpImmediatelyViaEventfd(t *testing.T) {
	fifoPath, _ := newFIFOPeer(t, "fake-gpio-line-fifo")
	fd, err := unix.Open(fifoPath, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	wake, err := wakeup.New()
	if err != nil {
		t.Fatal(err)
	}
	defer wake.Close()

	before := runtime.NumGoroutine()
	readDone := make(chan error, 1)
	go func() {
		_, err := readFullGPIO(fd, wake, make([]byte, gpioEventDataSize))
		readDone <- err
	}()
	time.Sleep(50 * time.Millisecond) // let the goroutine actually enter poll()

	start := time.Now()
	if err := wake.Signal(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-readDone:
		if err != errLineClosed {
			t.Fatalf("expected errLineClosed, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("readFullGPIO did not return after wake.Signal()")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("expected near-instant wakeup via eventfd, took %v", elapsed)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > before {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before {
		t.Fatalf("expected the blocked reader goroutine to exit, before=%d after=%d", before, runtime.NumGoroutine())
	}
	// The device fd must still be open and untouched by the cancellation
	// path -- only the wakeup fd was signaled here, matching the "device
	// fd only ever closed by its owning goroutine" contract. F_GETFD
	// fails with EBADF only if the fd was actually closed.
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
		t.Fatalf("expected the device fd to remain open after wake.Signal(), F_GETFD failed: %v", err)
	}
}

// TestChardevLineCloseUnblocksAGenuinelyBlockedReadPromptly exercises the
// full chardevLine (not just the readFullGPIO helper), proving Close()
// itself returns promptly for a line whose readLoop is genuinely blocked,
// with no goroutine or fd leak.
func TestChardevLineCloseUnblocksAGenuinelyBlockedReadPromptly(t *testing.T) {
	// ChardevBackend.OpenInputLine needs a real gpiochip ioctl, which this
	// LXC does not have -- construct chardevLine directly instead,
	// exercising exactly the same Close/readLoop machinery a real
	// OpenInputLine call would have wired up.
	fifoPath, _ := newFIFOPeer(t, "fake-gpio-line-fifo-2")
	fd, err := unix.Open(fifoPath, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	wake, err := wakeup.New()
	if err != nil {
		t.Fatal(err)
	}
	line := &chardevLine{fd: fd, wake: wake, events: make(chan Edge, 8), done: make(chan struct{}), loopExited: make(chan struct{})}
	go line.readLoop()
	time.Sleep(50 * time.Millisecond)

	before := runtime.NumGoroutine()
	start := time.Now()
	closeDone := make(chan error, 1)
	go func() { closeDone <- line.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close returned an error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return while readLoop was blocked")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("expected Close() to return near-instantly via the wakeup eventfd, took %v", elapsed)
	}

	select {
	case _, ok := <-line.Edges():
		if ok {
			t.Fatal("expected Edges() to be closed, not deliver a stray event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Edges() to close")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > before {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before {
		t.Fatalf("expected no goroutine leak, before=%d after=%d", before, runtime.NumGoroutine())
	}
}

// TestChardevLineConcurrentCloseIsRaceFreeAndSingleClose proves under
// `go test -race` that many goroutines calling Close() at once on a line
// actively blocked reading never race on the device fd: only the line's
// own readLoop goroutine ever closes it, exactly once.
func TestChardevLineConcurrentCloseIsRaceFreeAndSingleClose(t *testing.T) {
	fifoPath, _ := newFIFOPeer(t, "fake-gpio-line-fifo-3")
	fd, err := unix.Open(fifoPath, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	wake, err := wakeup.New()
	if err != nil {
		t.Fatal(err)
	}
	line := &chardevLine{fd: fd, wake: wake, events: make(chan Edge, 8), done: make(chan struct{}), loopExited: make(chan struct{})}
	go line.readLoop()
	time.Sleep(20 * time.Millisecond)

	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = line.Close()
		}(i)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent Close() calls did not all return promptly")
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Close() call %d returned an error: %v", i, err)
		}
	}
}

// TestChardevLineIdleShutdown covers a line that never sees a single edge,
// closed once -- the everyday shutdown path for a box where no button was
// ever pressed.
func TestChardevLineIdleShutdown(t *testing.T) {
	fifoPath, _ := newFIFOPeer(t, "fake-gpio-line-fifo-idle")
	fd, err := unix.Open(fifoPath, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	wake, err := wakeup.New()
	if err != nil {
		t.Fatal(err)
	}
	line := &chardevLine{fd: fd, wake: wake, events: make(chan Edge, 8), done: make(chan struct{}), loopExited: make(chan struct{})}
	go line.readLoop()
	before := runtime.NumGoroutine()
	time.Sleep(50 * time.Millisecond) // idle: no edge ever delivered

	done := make(chan error, 1)
	go func() { done <- line.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close() on an idle line did not return promptly")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > before {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before {
		t.Fatalf("expected no goroutine leak after idle shutdown, before=%d after=%d", before, runtime.NumGoroutine())
	}
}

// GPIO v1 events are logical regardless of the requested polarity.
// A physical falling edge on an active-low line arrives as logical rising.
func TestKernelLogicalEdgeDecoding(t *testing.T) {
	for _, tc := range []struct {
		name           string
		id             uint32
		pressed, valid bool
	}{
		{"active-low physical falling", gpioEventEventIDRisingEdge, true, true},
		{"active-low physical rising", gpioEventEventIDFallingEdge, false, true},
		{"active-high physical rising", gpioEventEventIDRisingEdge, true, true},
		{"active-high physical falling", gpioEventEventIDFallingEdge, false, true},
		{"unknown event", 99, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pressed, valid := pressedForEdge(tc.id)
			if pressed != tc.pressed || valid != tc.valid {
				t.Fatalf("pressed=%v valid=%v", pressed, valid)
			}
		})
	}
}
