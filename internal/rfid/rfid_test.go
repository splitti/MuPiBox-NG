package rfid

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestNormalizeTagUIDUppercasesAndStripsNonHex(t *testing.T) {
	cases := map[string]string{
		"  a1b2c3  ": "A1B2C3",
		"a1-b2:c3":   "A1B2C3",
		"0000123456": "0000123456",
		"":           "",
	}
	for in, want := range cases {
		if got := NormalizeTagUID(in); got != want {
			t.Fatalf("NormalizeTagUID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeTagUIDEnforcesLengthAtCallSite(t *testing.T) {
	// NormalizeTagUID itself does not truncate (WedgeDecoder.Feed enforces
	// MaxTagUIDLength while accumulating); this documents that contract so
	// a future change to either side notices the other.
	long := ""
	for i := 0; i < MaxTagUIDLength+10; i++ {
		long += "A"
	}
	if got := NormalizeTagUID(long); len(got) != MaxTagUIDLength+10 {
		t.Fatalf("expected NormalizeTagUID to pass through length unchanged, got %d chars", len(got))
	}
}

func feedDown(d *WedgeDecoder, keycode uint16) (string, bool) { return d.Feed(keycode, true) }

func TestWedgeDecoderAccumulatesDigitsUntilEnter(t *testing.T) {
	var d WedgeDecoder
	for _, code := range []uint16{key1, key2, key3, key4, key5} {
		if _, complete := feedDown(&d, code); complete {
			t.Fatal("did not expect completion before Enter")
		}
	}
	uid, complete := feedDown(&d, keyEnter)
	if !complete || uid != "12345" {
		t.Fatalf("got uid=%q complete=%v, want \"12345\",true", uid, complete)
	}
}

func TestWedgeDecoderAcceptsHexLettersAndNumpad(t *testing.T) {
	var d WedgeDecoder
	for _, code := range []uint16{keyKP0, keyA, keyB, keyC, keyD, keyE, keyF} {
		feedDown(&d, code)
	}
	uid, complete := feedDown(&d, keyKPEnter)
	if !complete || uid != "0ABCDEF" {
		t.Fatalf("got uid=%q complete=%v, want \"0ABCDEF\",true", uid, complete)
	}
}

func TestWedgeDecoderIgnoresKeyUpEvents(t *testing.T) {
	var d WedgeDecoder
	if _, complete := d.Feed(key1, false); complete {
		t.Fatal("key-up must never complete a read")
	}
	uid, complete := feedDown(&d, keyEnter)
	if !complete || uid != "" {
		t.Fatalf("expected an empty (unconfirmed) read, got %q,%v", uid, complete)
	}
}

func TestWedgeDecoderResetsOnUnrecognizedKey(t *testing.T) {
	var d WedgeDecoder
	feedDown(&d, key1)
	feedDown(&d, key2)
	feedDown(&d, 999) // some unrelated key, e.g. a modifier
	feedDown(&d, key3)
	uid, complete := feedDown(&d, keyEnter)
	if !complete || uid != "3" {
		t.Fatalf("expected the buffer to reset on the unrecognized key, got uid=%q", uid)
	}
}

func TestWedgeDecoderCapsAtMaxTagUIDLength(t *testing.T) {
	var d WedgeDecoder
	for i := 0; i < MaxTagUIDLength+20; i++ {
		feedDown(&d, key1)
	}
	uid, complete := feedDown(&d, keyEnter)
	if !complete || len(uid) != MaxTagUIDLength {
		t.Fatalf("expected the buffer capped at %d chars, got %d", MaxTagUIDLength, len(uid))
	}
}

func TestDebouncerSuppressesRepeatsWithinWindow(t *testing.T) {
	d := NewDebouncer(1 * time.Second)
	base := time.Now()
	if !d.Allow("reader-1", "AABBCC", base) {
		t.Fatal("expected the first read to be allowed")
	}
	if d.Allow("reader-1", "AABBCC", base.Add(200*time.Millisecond)) {
		t.Fatal("expected a repeat within the window to be suppressed")
	}
	if !d.Allow("reader-1", "AABBCC", base.Add(1500*time.Millisecond)) {
		t.Fatal("expected a read after the window elapsed to be allowed")
	}
}

func TestDebouncerTracksReadersAndTagsIndependently(t *testing.T) {
	d := NewDebouncer(1 * time.Second)
	now := time.Now()
	if !d.Allow("reader-1", "AAAA", now) {
		t.Fatal("expected reader-1/AAAA to be allowed")
	}
	if !d.Allow("reader-2", "AAAA", now) {
		t.Fatal("expected the same tag on a different reader to be allowed independently")
	}
	if !d.Allow("reader-1", "BBBB", now) {
		t.Fatal("expected a different tag on the same reader to be allowed independently")
	}
}

func TestDebouncerDefaultsWindowWhenNonPositive(t *testing.T) {
	d := NewDebouncer(0)
	if d.Window != DefaultDebounceWindow {
		t.Fatalf("expected DefaultDebounceWindow, got %v", d.Window)
	}
}

// --- Detection (sysfs enumeration only, never opens a device) ---

func writeSysfsDevice(t *testing.T, root, event, name, vendor, product string) {
	t.Helper()
	dir := filepath.Join(root, event, "device", "id")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if name != "" {
		if err := os.WriteFile(filepath.Join(root, event, "device", "name"), []byte(name+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if vendor != "" {
		if err := os.WriteFile(filepath.Join(dir, "vendor"), []byte(vendor+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if product != "" {
		if err := os.WriteFile(filepath.Join(dir, "product"), []byte(product+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDetectCandidateReadersListsEventDevicesWithMetadata(t *testing.T) {
	root := t.TempDir()
	writeSysfsDevice(t, root, "event3", "USB RFID Reader", "0ffff", "0035")
	writeSysfsDevice(t, root, "event7", "AT Translated Set 2 keyboard", "0001", "0001")
	// A non-event entry (e.g. "mouse0") must be ignored.
	if err := os.MkdirAll(filepath.Join(root, "mouse0"), 0755); err != nil {
		t.Fatal(err)
	}

	candidates := DetectCandidateReaders(root)
	if len(candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %d: %#v", len(candidates), candidates)
	}
	if candidates[0].DevicePath != "/dev/input/event3" || candidates[0].Name != "USB RFID Reader" {
		t.Fatalf("unexpected first candidate: %#v", candidates[0])
	}
	if !candidates[0].LikelyKeyboard {
		t.Fatal("expected the RFID-named device to be flagged as likely-keyboard-wedge")
	}
	if candidates[1].LikelyKeyboard {
		t.Fatal("a plain keyboard's name must not match the RFID-reader naming heuristic")
	}
}

func TestDetectCandidateReadersReturnsEmptyWithoutSysfs(t *testing.T) {
	if got := DetectCandidateReaders(filepath.Join(t.TempDir(), "does-not-exist")); got != nil {
		t.Fatalf("expected nil for a missing sysfs root, got %#v", got)
	}
}

// --- Real evdev transport, against a fake device file (no real hardware) ---

func writeInputEvent(t *testing.T, f *os.File, evType, evCode uint16, evValue int32) {
	t.Helper()
	buf := make([]byte, evEventSize)
	binary.LittleEndian.PutUint16(buf[16:18], evType)
	binary.LittleEndian.PutUint16(buf[18:20], evCode)
	binary.LittleEndian.PutUint32(buf[20:24], uint32(evValue))
	if _, err := f.Write(buf); err != nil {
		t.Fatal(err)
	}
}

func TestHIDKeyboardWedgeReaderEmitsDebouncedTagEvents(t *testing.T) {
	dir := t.TempDir()
	devicePath := filepath.Join(dir, "fake-event0")
	// Use a regular file as a stand-in for the character device: the
	// reader only ever does sequential Read() calls, which a regular file
	// satisfies identically for this test's purposes.
	f, err := os.Create(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []uint16{key1, key2, key3} {
		writeInputEvent(t, f, evKey, code, 1)
	}
	writeInputEvent(t, f, evKey, keyEnter, 1)
	// A non-EV_KEY event (e.g. EV_SYN) must be ignored, not misdecoded.
	writeInputEvent(t, f, 0, 0, 0)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	reader, err := NewHIDKeyboardWedgeReader("reader-1", devicePath, "Fake Reader", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	select {
	case ev := <-reader.Events():
		if ev.TagUID != "123" || ev.ReaderID != "reader-1" {
			t.Fatalf("unexpected event: %#v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a tag event")
	}

	info := reader.Info()
	if info.LastTagUID != "123" {
		t.Fatalf("expected Info().LastTagUID to reflect the read, got %#v", info)
	}
}

func TestHIDKeyboardWedgeReaderClosesCleanlyAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	devicePath := filepath.Join(dir, "fake-event0")
	f, err := os.Create(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()

	reader, err := NewHIDKeyboardWedgeReader("reader-1", devicePath, "Fake Reader", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("second Close must be a safe no-op, got %v", err)
	}
	if reader.Info().Status != ReaderStatusDisconnected {
		t.Fatalf("expected status disconnected after Close, got %#v", reader.Info())
	}
	// The events channel must be closed by the read loop's exit, not left
	// dangling, so a consumer's range/select does not block forever.
	select {
	case _, ok := <-reader.Events():
		if ok {
			t.Fatal("expected the events channel to be closed, not to deliver a stray event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the events channel to close")
	}
}

func TestNewHIDKeyboardWedgeReaderFailsForMissingDevice(t *testing.T) {
	if _, err := NewHIDKeyboardWedgeReader("reader-1", "/nonexistent/device", "x", 0); err == nil {
		t.Fatal("expected an error opening a nonexistent device path")
	}
}

// TestHIDKeyboardWedgeReaderCloseUnblocksAGenuinelyBlockedRead guards
// against a real, if narrow, Go/Unix hazard: closing a file another
// goroutine is blocked reading from is not guaranteed by the language to
// unblock that read cleanly (unlike network conns, which get netpoller-
// integrated cancellation). The earlier "fake device" tests in this file
// all use a regular file, which returns EOF immediately instead of
// blocking, so they never actually exercised this path -- a FIFO with a
// connected writer and no pending data is what blocks on Read() the same
// way a live, idle RFID reader device does. This test proves Close()
// still terminates the read loop (no goroutine/fd leak) within a bounded
// time under that real condition.
func TestHIDKeyboardWedgeReaderCloseUnblocksAGenuinelyBlockedRead(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "fake-event-fifo")
	if err := syscall.Mkfifo(fifoPath, 0600); err != nil {
		t.Fatal(err)
	}
	// Open O_RDWR (a Linux-specific extension for FIFOs) rather than
	// O_WRONLY: opening a FIFO write-only blocks until a reader connects,
	// which would deadlock here since the reader is opened next, by
	// NewHIDKeyboardWedgeReader below. O_RDWR never blocks and keeps a
	// peer attached so the reader's open(2) and subsequent Read() proceed
	// exactly like a live, connected-but-currently-idle character device.
	writer, err := os.OpenFile(fifoPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	before := runtime.NumGoroutine()
	reader, err := NewHIDKeyboardWedgeReader("reader-1", fifoPath, "Fake FIFO Reader", 0)
	if err != nil {
		t.Fatal(err)
	}
	// Give readLoop a moment to actually enter its blocking poll() call.
	time.Sleep(50 * time.Millisecond)

	closeStart := time.Now()
	closeDone := make(chan error, 1)
	go func() { closeDone <- reader.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close returned an error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return while readLoop was blocked in poll()")
	}
	// With the eventfd wakeup, Close() must return essentially immediately
	// -- no artificial poll-interval latency to wait out (the previous,
	// bounded-poll-timeout implementation could take up to that interval).
	if elapsed := time.Since(closeStart); elapsed > 200*time.Millisecond {
		t.Fatalf("expected Close() to return near-instantly via the wakeup eventfd, took %v", elapsed)
	}

	select {
	case _, ok := <-reader.Events():
		if ok {
			t.Fatal("expected the events channel to be closed, not to deliver a stray event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the events channel to close after Close()")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > before {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before {
		t.Fatalf("expected the blocked readLoop goroutine to exit after Close(), before=%d after=%d", before, runtime.NumGoroutine())
	}
}

// TestHIDKeyboardWedgeReaderConcurrentCloseIsRaceFreeAndSingleClose proves
// under `go test -race` that many goroutines calling Close() at once on a
// reader that is actively blocked reading never race on the device fd:
// only the reader's own readLoop goroutine ever closes it, exactly once
// (sync.Once), regardless of how many external callers invoke Close()
// concurrently.
func TestHIDKeyboardWedgeReaderConcurrentCloseIsRaceFreeAndSingleClose(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "fake-event-fifo-concurrent")
	if err := syscall.Mkfifo(fifoPath, 0600); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(fifoPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	reader, err := NewHIDKeyboardWedgeReader("reader-1", fifoPath, "Fake FIFO Reader", 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = reader.Close()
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

// TestHIDKeyboardWedgeReaderIdleShutdown covers the plain "nothing ever
// happened" case: a reader that never sees a single tag, closed once --
// the everyday shutdown path for a box where no card has been scanned
// yet, and the case that must never hang or leak regardless of how the
// blocked-read cancellation is implemented.
func TestHIDKeyboardWedgeReaderIdleShutdown(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "fake-event-fifo-idle")
	if err := syscall.Mkfifo(fifoPath, 0600); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(fifoPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	before := runtime.NumGoroutine()
	reader, err := NewHIDKeyboardWedgeReader("reader-1", fifoPath, "Fake FIFO Reader", 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // idle: no data ever written

	done := make(chan error, 1)
	go func() { done <- reader.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close() on an idle reader did not return promptly")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > before {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before {
		t.Fatalf("expected no goroutine leak after idle shutdown, before=%d after=%d", before, runtime.NumGoroutine())
	}
}
