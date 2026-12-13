package rfid

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeSysfsDeviceFull(t *testing.T, root, event, name, vendor, product, phys, uniq string) {
	t.Helper()
	idDir := filepath.Join(root, event, "device", "id")
	if err := os.MkdirAll(idDir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		if content == "" {
			return
		}
		if err := os.WriteFile(path, []byte(content+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, event, "device", "name"), name)
	write(filepath.Join(idDir, "vendor"), vendor)
	write(filepath.Join(idDir, "product"), product)
	write(filepath.Join(root, event, "device", "phys"), phys)
	write(filepath.Join(root, event, "device", "uniq"), uniq)
}

func makeByIDSymlink(t *testing.T, byIDRoot, linkName, targetEvent string) {
	t.Helper()
	if err := os.MkdirAll(byIDRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", targetEvent), filepath.Join(byIDRoot, linkName)); err != nil {
		t.Fatal(err)
	}
}

const readerName = "HXGCoLtd Keyboard"

func readerIdentity() DeviceIdentity {
	return DeviceIdentity{Name: readerName, Vendor: "16c0", Product: "27db"}
}

// TestResolveDeviceIdentityFindsDeviceAfterRenumbering is the exact
// real-hardware scenario reported: the reader was /dev/input/event4, then
// after a restart the same physical reader answers as event0 instead.
func TestResolveDeviceIdentityFindsDeviceAfterRenumbering(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event0", readerName, "16c0", "27db", "usb-0000:01:00.0-1.1/input0", "")
	path, found, err := ResolveDeviceIdentity(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), readerIdentity())
	if err != nil {
		t.Fatal(err)
	}
	if !found || path != "/dev/input/event0" {
		t.Fatalf("expected event0 to resolve, got path=%q found=%v", path, found)
	}
}

// TestResolveDeviceIdentityNeverOpensDifferentDeviceAtOldNumber covers the
// dangerous half of the same scenario: the OLD event number (event4) is
// now a completely different device (the touchscreen) -- resolution must
// land on the reader's new number (event0), never on event4.
func TestResolveDeviceIdentityNeverOpensDifferentDeviceAtOldNumber(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event4", "10-0038 generic ft5x06 (00)", "", "", "", "")
	writeSysfsDeviceFull(t, sysfsRoot, "event0", readerName, "16c0", "27db", "", "")
	path, found, err := ResolveDeviceIdentity(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), readerIdentity())
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("expected the reader to still be found at its new number")
	}
	if path == "/dev/input/event4" {
		t.Fatal("must never resolve to the touchscreen's device path")
	}
	if path != "/dev/input/event0" {
		t.Fatalf("expected event0, got %q", path)
	}
}

// TestResolveDeviceIdentityReportsAbsentWithoutError covers "reader
// temporarily absent -> clear status, no crash": no device with the
// reader's identity is present at all.
func TestResolveDeviceIdentityReportsAbsentWithoutError(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event2", "10-0038 generic ft5x06 (00)", "", "", "", "")
	path, found, err := ResolveDeviceIdentity(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), readerIdentity())
	if err != nil {
		t.Fatalf("an absent reader must not be an error, got %v", err)
	}
	if found || path != "" {
		t.Fatalf("expected not-found, got path=%q found=%v", path, found)
	}
}

// TestResolveDeviceIdentityAmbiguousWithTwoIdenticalDevices covers
// "multiple matching devices -> deterministic/error state": two identical
// (indistinguishable) readers are plugged in at once.
func TestResolveDeviceIdentityAmbiguousWithTwoIdenticalDevices(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event0", readerName, "16c0", "27db", "", "")
	writeSysfsDeviceFull(t, sysfsRoot, "event1", readerName, "16c0", "27db", "", "")
	_, found, err := ResolveDeviceIdentity(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), readerIdentity())
	if !errors.Is(err, ErrAmbiguousReader) {
		t.Fatalf("expected ErrAmbiguousReader, got err=%v found=%v", err, found)
	}
}

// TestResolveDeviceIdentityDisambiguatesTwoIdenticalDevicesByUniq shows
// that a serial number, when the reader exposes one, still allows a
// precise match even with two otherwise-identical devices present.
func TestResolveDeviceIdentityDisambiguatesTwoIdenticalDevicesByUniq(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event0", readerName, "16c0", "27db", "", "SERIAL-A")
	writeSysfsDeviceFull(t, sysfsRoot, "event1", readerName, "16c0", "27db", "", "SERIAL-B")
	want := readerIdentity()
	want.Uniq = "SERIAL-B"
	path, found, err := ResolveDeviceIdentity(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), want)
	if err != nil {
		t.Fatal(err)
	}
	if !found || path != "/dev/input/event1" {
		t.Fatalf("expected event1 (SERIAL-B) to resolve, got path=%q found=%v", path, found)
	}
}

// TestResolveDeviceIdentityPrefersByIDMatch covers the strongest signal:
// when a stored by-id name is still present, it alone decides the match.
func TestResolveDeviceIdentityPrefersByIDMatch(t *testing.T) {
	sysfsRoot := t.TempDir()
	byIDRoot := filepath.Join(t.TempDir(), "by-id")
	writeSysfsDeviceFull(t, sysfsRoot, "event3", readerName, "16c0", "27db", "", "")
	makeByIDSymlink(t, byIDRoot, "usb-HXGCoLtd_27db-event-kbd", "event3")

	want := readerIdentity()
	want.ByID = "usb-HXGCoLtd_27db-event-kbd"
	path, found, err := ResolveDeviceIdentity(sysfsRoot, byIDRoot, want)
	if err != nil {
		t.Fatal(err)
	}
	if !found || path != "/dev/input/event3" {
		t.Fatalf("expected event3 via by-id, got path=%q found=%v", path, found)
	}
}

// TestResolveDeviceIdentityFallsBackWhenByIDMissing covers a reduced udev
// ruleset that no longer provides a by-id symlink after a replug -- the
// weaker name/vendor/product match must still work.
func TestResolveDeviceIdentityFallsBackWhenByIDMissing(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event5", readerName, "16c0", "27db", "", "")
	want := readerIdentity()
	want.ByID = "usb-HXGCoLtd_27db-event-kbd" // no by-id directory at all this time
	path, found, err := ResolveDeviceIdentity(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), want)
	if err != nil {
		t.Fatal(err)
	}
	if !found || path != "/dev/input/event5" {
		t.Fatalf("expected the fallback match to still find event5, got path=%q found=%v", path, found)
	}
}

func TestResolveDeviceIdentityEmptyIdentityNeverMatches(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event0", readerName, "16c0", "27db", "", "")
	path, found, err := ResolveDeviceIdentity(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), DeviceIdentity{})
	if err != nil || found || path != "" {
		t.Fatalf("expected an empty identity to never match anything, got path=%q found=%v err=%v", path, found, err)
	}
}

func TestIdentityForDevicePathComputesIdentity(t *testing.T) {
	sysfsRoot := t.TempDir()
	byIDRoot := filepath.Join(t.TempDir(), "by-id")
	writeSysfsDeviceFull(t, sysfsRoot, "event0", readerName, "16c0", "27db", "usb-phys", "")
	makeByIDSymlink(t, byIDRoot, "usb-HXGCoLtd_27db-event-kbd", "event0")

	id, found := IdentityForDevicePath(sysfsRoot, byIDRoot, "/dev/input/event0")
	if !found {
		t.Fatal("expected event0 to resolve to an identity")
	}
	if id.Name != readerName || id.Vendor != "16c0" || id.Product != "27db" || id.Phys != "usb-phys" || id.ByID != "usb-HXGCoLtd_27db-event-kbd" {
		t.Fatalf("unexpected identity: %#v", id)
	}
}

func TestIdentityForDevicePathNotFoundForUnknownPath(t *testing.T) {
	sysfsRoot := t.TempDir()
	writeSysfsDeviceFull(t, sysfsRoot, "event0", readerName, "16c0", "27db", "", "")
	if _, found := IdentityForDevicePath(sysfsRoot, filepath.Join(t.TempDir(), "by-id"), "/dev/input/event9"); found {
		t.Fatal("expected no identity for a path with no matching device")
	}
}

func TestDeviceIdentityEmpty(t *testing.T) {
	if !(DeviceIdentity{}).Empty() {
		t.Fatal("expected the zero value to be Empty")
	}
	if (DeviceIdentity{Name: "x"}).Empty() {
		t.Fatal("expected a populated identity to not be Empty")
	}
}
