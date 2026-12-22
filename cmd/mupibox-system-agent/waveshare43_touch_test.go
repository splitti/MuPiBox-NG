package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

// rawRecord encodes a first touch record the way the chip reports it, before
// the axis inversion.
func rawRecord(x, y int) []byte {
	return []byte{byte(x>>8) & 0x0f, byte(x), byte(y>>8) & 0x0f, byte(y), 0, 0}
}

func TestWS43DecodeInvertsBothAxes(t *testing.T) {
	for _, tc := range []struct{ rawX, rawY, x, y int }{
		{0, 0, 799, 479},
		{799, 479, 0, 0},
		{400, 240, 399, 239},
		{4095, 4095, 0, 0}, // out of range clamps
	} {
		x, y := ws43Decode(rawRecord(tc.rawX, tc.rawY))
		if x != tc.x || y != tc.y {
			t.Fatalf("raw %d,%d: got %d,%d want %d,%d", tc.rawX, tc.rawY, x, y, tc.x, tc.y)
		}
	}
}

func TestWS43TrackerTapScrollAndRelease(t *testing.T) {
	var tr ws43Tracker
	t0 := time.Unix(1000, 0)
	stale := rawRecord(100, 100)
	if a, _, _ := tr.step(t0, 0, stale); a != ws43None {
		t.Fatalf("idle baseline: %v", a)
	}
	if a, x, y := tr.step(t0.Add(10*time.Millisecond), 1, rawRecord(400, 240)); a != ws43Press || x != 399 || y != 239 {
		t.Fatalf("press: %v %d,%d", a, x, y)
	}
	if a, _, _ := tr.step(t0.Add(20*time.Millisecond), 1, rawRecord(400, 240)); a != ws43None {
		t.Fatalf("finger held still must send nothing: %v", a)
	}
	if a, x, _ := tr.step(t0.Add(30*time.Millisecond), 1, rawRecord(400, 200)); a != ws43Move || x != 399 {
		t.Fatalf("scroll: %v", a)
	}
	// Lift: 0x02 returns to 0 while the record keeps the last contact.
	if a, _, _ := tr.step(t0.Add(40*time.Millisecond), 0, rawRecord(400, 200)); a != ws43None {
		t.Fatalf("release must wait for the release delay: %v", a)
	}
	if a, _, _ := tr.step(t0.Add(40*time.Millisecond+ws43ReleaseAfter), 0, rawRecord(400, 200)); a != ws43Release {
		t.Fatalf("release: %v", a)
	}
	if a, _, _ := tr.step(t0.Add(time.Second), 0, rawRecord(400, 200)); a != ws43None {
		t.Fatalf("a stale record must not press again: %v", a)
	}
}

func TestWS43TrackerIgnoresTheBrokenHeaderCount(t *testing.T) {
	var tr ws43Tracker
	t0 := time.Unix(1000, 0)
	record := rawRecord(80, 71)
	tr.step(t0, 0xff, record)
	if a, _, _ := tr.step(t0.Add(10*time.Millisecond), 0xff, record); a != ws43None || tr.down {
		t.Fatalf("0xff (all touch slots) is not a touch: %v down=%v", a, tr.down)
	}
}

func TestWS43TrackerRecordOnlyTapUsesTheLongReleaseDelay(t *testing.T) {
	var tr ws43Tracker
	t0 := time.Unix(1000, 0)
	tr.step(t0, 0, rawRecord(10, 10))
	if a, _, _ := tr.step(t0.Add(10*time.Millisecond), 0, rawRecord(300, 300)); a != ws43Press {
		t.Fatalf("a quick tap that only changes the record must press: %v", a)
	}
	// The count rises shortly after the record changed: still one touch.
	if a, _, _ := tr.step(t0.Add(10*time.Millisecond+ws43ReleaseAfter), 0, rawRecord(300, 300)); a != ws43None {
		t.Fatalf("record-only contact released too early: %v", a)
	}
	if a, _, _ := tr.step(t0.Add(20*time.Millisecond+ws43ReleaseAfter), 2, rawRecord(300, 300)); a != ws43None {
		t.Fatalf("one touch became press, release, press: %v", a)
	}
	if a, _, _ := tr.step(t0.Add(30*time.Millisecond+2*ws43ReleaseAfter), 0, rawRecord(300, 300)); a != ws43Release {
		t.Fatalf("release after a confirmed contact: %v", a)
	}
}

type fakeWS43Bus struct {
	mu     sync.Mutex
	count  byte
	record []byte
	fail   bool
	reads  int
}

func (b *fakeWS43Bus) set(count byte, record []byte, fail bool) {
	b.mu.Lock()
	b.count, b.record, b.fail = count, append([]byte(nil), record...), fail
	b.mu.Unlock()
}

func (b *fakeWS43Bus) read(reg byte, n int) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads++
	if b.fail {
		return nil, errors.New("input/output error")
	}
	if reg == ws43RegCount && n == 1 {
		return []byte{b.count}, nil
	}
	if reg == ws43RegPoint && n == ws43PointLen {
		return append([]byte(nil), b.record...), nil
	}
	return nil, errors.New("unexpected register read")
}

func (b *fakeWS43Bus) Close() error { return nil }

type fakeWS43Out struct {
	mu     sync.Mutex
	events []string
	closed bool
}

func (o *fakeWS43Out) add(e string) error {
	o.mu.Lock()
	o.events = append(o.events, e)
	o.mu.Unlock()
	return nil
}
func (o *fakeWS43Out) press(x, y int) error { return o.add("press") }
func (o *fakeWS43Out) move(x, y int) error  { return o.add("move") }
func (o *fakeWS43Out) release() error       { return o.add("release") }
func (o *fakeWS43Out) Close() error {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()
	return nil
}
func (o *fakeWS43Out) last() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.events...)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestRunWS43TouchReleasesOnReadErrorsAndAtTheEnd(t *testing.T) {
	bus := &fakeWS43Bus{record: rawRecord(10, 10)}
	out := &fakeWS43Out{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); runWS43Touch(ctx, bus, out) }()
	waitFor(t, "baseline reads", func() bool { bus.mu.Lock(); defer bus.mu.Unlock(); return bus.reads >= 4 })
	bus.set(1, rawRecord(200, 200), false)
	waitFor(t, "press", func() bool { return len(out.last()) == 1 && out.last()[0] == "press" })
	bus.set(1, rawRecord(200, 200), true)
	waitFor(t, "release after read errors", func() bool { e := out.last(); return len(e) == 2 && e[1] == "release" })
	bus.set(1, rawRecord(250, 200), false)
	waitFor(t, "press after recovery", func() bool { e := out.last(); return len(e) == 3 && e[2] == "press" })
	cancel()
	<-done
	if e := out.last(); len(e) != 4 || e[3] != "release" {
		t.Fatalf("a finger must not stay pressed when the driver stops: %v", e)
	}
}

func TestRunWS43TouchPollsSlowerWhenIdleAndInStandby(t *testing.T) {
	bus := &fakeWS43Bus{record: rawRecord(10, 10)}
	out := &fakeWS43Out{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	ws43StandbyActive.Store(true)
	defer ws43StandbyActive.Store(false)
	go func() { defer close(done); runWS43Touch(ctx, bus, out) }()
	time.Sleep(300 * time.Millisecond)
	cancel()
	<-done
	bus.mu.Lock()
	polls := bus.reads / 2
	bus.mu.Unlock()
	// 300 ms at the 60 ms standby interval is about 5 polls; the active
	// interval would give about 25.
	if polls < 2 || polls > 9 {
		t.Fatalf("standby polls in 300 ms: %d", polls)
	}
}

// ws43Sysfs builds a fake /sys/bus/i2c tree with one FT5x06 client.
func ws43Sysfs(t *testing.T, chip string, bound bool) (devices, driver string) {
	t.Helper()
	root := t.TempDir()
	devices = filepath.Join(root, "devices")
	driver = filepath.Join(root, "drivers", "edt_ft5x06")
	client := filepath.Join(devices, "10-0038")
	for _, dir := range []string{client, driver} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(client, "name"), []byte(chip+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The kernel provides bind and unbind; the driver never creates them.
	// Readable here, so that the tests also run without root (CI).
	for _, control := range []string{"bind", "unbind"} {
		if err := os.WriteFile(filepath.Join(driver, control), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if bound {
		if err := os.Symlink(driver, filepath.Join(client, "driver")); err != nil {
			t.Fatal(err)
		}
	}
	return devices, driver
}

// ws43Written returns what the driver wrote to the bind or unbind file.
func ws43Written(t *testing.T, driver, control string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(driver, control))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func ws43TestHooks(t *testing.T, profile bool, devices, driver string) (*fakeWS43Bus, *fakeWS43Out) {
	t.Helper()
	bus, out := &fakeWS43Bus{record: rawRecord(1, 1)}, &fakeWS43Out{}
	oldDevices, oldDriver, oldState, oldModules := ws43I2CDevicesDir, ws43KernelDriverDir, ws43StatePath, ws43ModulesLoadPath
	oldProfile, oldBus, oldOut, oldLoad := ws43ProfileCheck, ws43OpenBus, ws43OpenOutput, ws43LoadModules
	state := filepath.Join(t.TempDir(), "state", "waveshare43")
	ws43I2CDevicesDir, ws43KernelDriverDir, ws43StatePath = devices, driver, state
	ws43ModulesLoadPath = filepath.Join(t.TempDir(), "modules.conf")
	ws43ProfileCheck = func() bool { return profile }
	ws43OpenBus = func(int) (ws43Bus, error) { return bus, nil }
	ws43OpenOutput = func() (ws43Output, error) { return out, nil }
	ws43LoadModules = func() error { return nil }
	t.Cleanup(func() {
		ws43.stop()
		ws43I2CDevicesDir, ws43KernelDriverDir, ws43StatePath, ws43ModulesLoadPath = oldDevices, oldDriver, oldState, oldModules
		ws43ProfileCheck, ws43OpenBus, ws43OpenOutput, ws43LoadModules = oldProfile, oldBus, oldOut, oldLoad
	})
	return bus, out
}

func TestWS43EnableUnbindsTheKernelDriverAndDisableBindsItAgain(t *testing.T) {
	devices, driver := ws43Sysfs(t, "generic ft5x06 (00)", true)
	_, out := ws43TestHooks(t, true, devices, driver)
	changed, status, err := setWaveshare43Touch(true)
	if err != nil || !changed || status != "running on 10-0038" {
		t.Fatalf("enable: changed=%v status=%q err=%v", changed, status, err)
	}
	if got := ws43Written(t, driver, "unbind"); got != "10-0038" {
		t.Fatalf("kernel driver not unbound: %q", got)
	}
	if _, err := os.Stat(ws43StatePath); err != nil {
		t.Fatalf("choice not remembered for the next boot: %v", err)
	}
	if changed, _, _ := setWaveshare43Touch(true); changed {
		t.Fatal("enabling twice must not report a change")
	}
	// The kernel driver is unbound now: the fake link goes away.
	_ = os.Remove(filepath.Join(devices, "10-0038", "driver"))
	changed, status, err = setWaveshare43Touch(false)
	if err != nil || !changed || status != "off" {
		t.Fatalf("disable: changed=%v status=%q err=%v", changed, status, err)
	}
	if got := ws43Written(t, driver, "bind"); got != "10-0038" {
		t.Fatalf("kernel driver not bound again: %q", got)
	}
	if _, err := os.Stat(ws43StatePath); !os.IsNotExist(err) {
		t.Fatalf("choice still remembered after disable: %v", err)
	}
	out.mu.Lock()
	closed := out.closed
	out.mu.Unlock()
	if !closed {
		t.Fatal("virtual touchscreen not closed")
	}
}

func TestWS43StaysInactiveForOtherDisplayProfiles(t *testing.T) {
	devices, driver := ws43Sysfs(t, "generic ft5x06 (00)", true)
	ws43TestHooks(t, false, devices, driver)
	_, status, err := setWaveshare43Touch(true)
	if err != nil || status != "inactive: display profile is not "+ws43TouchProfile {
		t.Fatalf("status=%q err=%v", status, err)
	}
	if got := ws43Written(t, driver, "unbind"); got != "" {
		t.Fatalf("the kernel driver must stay bound for other display profiles: unbind %q", got)
	}
}

func TestWS43RefusesUnknownOrAmbiguousControllers(t *testing.T) {
	devices, driver := ws43Sysfs(t, "goodix-ts", true)
	ws43TestHooks(t, true, devices, driver)
	status, err := ws43.start(0)
	if err == nil || status == "" || status[:6] != "error:" {
		t.Fatalf("a non-FT5x06 controller must not be taken over: status=%q err=%v", status, err)
	}
	if got := ws43Written(t, driver, "unbind"); got != "" {
		t.Fatalf("unbind written for an unknown controller: %q", got)
	}
}

// A missing unbind file (driver directory gone) is an error; the driver must
// not create a regular file in its place and must not start polling.
func TestWS43NeverCreatesAMissingDriverControlFile(t *testing.T) {
	devices, driver := ws43Sysfs(t, "generic ft5x06 (00)", true)
	ws43TestHooks(t, true, devices, driver)
	if err := os.Remove(filepath.Join(driver, "unbind")); err != nil {
		t.Fatal(err)
	}
	status, err := ws43.start(0)
	if err == nil || !strings.HasPrefix(status, "error: unbind kernel driver:") {
		t.Fatalf("status=%q err=%v", status, err)
	}
	if _, err := os.Stat(filepath.Join(driver, "unbind")); !os.IsNotExist(err) {
		t.Fatalf("unbind was created: %v", err)
	}
	if ws43.stop() != "off" {
		t.Fatal("driver must not run after a failed unbind")
	}
}

func TestWS43BootStartOnlyWhenEnabledBefore(t *testing.T) {
	devices, driver := ws43Sysfs(t, "generic ft5x06 (00)", true)
	ws43TestHooks(t, true, devices, driver)
	startWaveshare43TouchOnBoot()
	time.Sleep(50 * time.Millisecond)
	if got := ws43Written(t, driver, "unbind"); got != "" {
		t.Fatalf("boot start without a remembered choice: unbind %q", got)
	}
	if err := os.MkdirAll(filepath.Dir(ws43StatePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ws43StatePath, []byte("enabled\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	startWaveshare43TouchOnBoot()
	waitFor(t, "boot start", func() bool {
		raw, err := os.ReadFile(filepath.Join(driver, "unbind"))
		return err == nil && string(raw) == "10-0038"
	})
}

func TestWS43KernelStructLayout(t *testing.T) {
	// struct i2c_msg and struct i2c_rdwr_ioctl_data on 64-bit Linux.
	if size := unsafe.Sizeof(i2cMsg{}); unsafe.Sizeof(uintptr(0)) == 8 && size != 16 {
		t.Fatalf("i2c_msg size %d", size)
	}
	if off := unsafe.Offsetof(i2cMsg{}.Buf); unsafe.Sizeof(uintptr(0)) == 8 && off != 8 {
		t.Fatalf("i2c_msg buf offset %d", off)
	}
	if size := unsafe.Sizeof(i2cRdwrData{}); unsafe.Sizeof(uintptr(0)) == 8 && size != 16 {
		t.Fatalf("i2c_rdwr_ioctl_data size %d", size)
	}
}

func TestWS43UinputEventsEndWithASyncReport(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := &ws43Uinput{file: w}
	if err := out.press(12, 34); err != nil {
		t.Fatal(err)
	}
	if err := out.release(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	const size = 24 // struct input_event on 64-bit
	if len(raw) != 6*size {
		t.Fatalf("wrote %d bytes, want 6 events", len(raw))
	}
	event := func(i int) (uint16, uint16, int32) {
		e := raw[i*size:]
		return binary.LittleEndian.Uint16(e[16:]), binary.LittleEndian.Uint16(e[18:]), int32(binary.LittleEndian.Uint32(e[20:]))
	}
	want := [][3]int64{{evAbs, absX, 12}, {evAbs, absY, 34}, {evKey, btnTouch, 1}, {evSyn, synReport, 0}, {evKey, btnTouch, 0}, {evSyn, synReport, 0}}
	for i, wnt := range want {
		typ, code, value := event(i)
		if int64(typ) != wnt[0] || int64(code) != wnt[1] || int64(value) != wnt[2] {
			t.Fatalf("event %d = %d/%d/%d, want %v", i, typ, code, value, wnt)
		}
	}
}
