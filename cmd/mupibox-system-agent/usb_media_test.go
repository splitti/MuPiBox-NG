package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type usbTestTree struct {
	t    *testing.T
	root string
	host usbHost
}

func newUSBTestTree(t *testing.T) *usbTestTree {
	root := t.TempDir()
	tree := &usbTestTree{t: t, root: root, host: usbHost{sys: filepath.Join(root, "class"), udev: filepath.Join(root, "udev"),
		mountinfo: filepath.Join(root, "mountinfo"), swaps: filepath.Join(root, "swaps"), fstab: filepath.Join(root, "fstab")}}
	tree.write("class/.keep", "")
	tree.write("mountinfo", "")
	return tree
}

func (u *usbTestTree) write(path, content string) {
	u.t.Helper()
	path = filepath.Join(u.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		u.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		u.t.Fatal(err)
	}
}

// device adds one block device; bus is the sysfs path of its controller.
func (u *usbTestTree) device(bus, disk, name, number, udev string) {
	u.t.Helper()
	path := filepath.Join("devices", bus, "block", disk)
	if name != disk {
		path = filepath.Join(path, name)
		u.write(filepath.Join(path, "partition"), "1\n")
	}
	u.write(filepath.Join(path, "dev"), number+"\n")
	u.write(filepath.Join(path, "size"), "204800\n")
	if err := os.MkdirAll(filepath.Join(u.root, path, "holders"), 0o755); err != nil {
		u.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(u.root, path), filepath.Join(u.root, "class", name)); err != nil {
		u.t.Fatal(err)
	}
	u.write("udev/b"+number, udev)
}

const usbBus = "platform/pcie/usb2/2-1/host0"

func usbVolume(kind, uuid, label string) string {
	return "S:disk/by-id/stick-" + uuid + "\nE:ID_FS_USAGE=filesystem\nE:ID_FS_TYPE=" + kind + "\nE:ID_FS_UUID=" + uuid + "\nE:ID_FS_LABEL_ENC=" + label + "\nE:ID_PART_ENTRY_UUID=p-" + uuid + "\n"
}

// systemStick is a box that starts from a USB stick, as the kernel shows it:
// the root file system appears as /dev/root.
func (u *usbTestTree) systemStick() {
	u.device(usbBus, "sda", "sda", "8:0", "")
	u.device(usbBus, "sda", "sda1", "8:1", usbVolume("vfat", "AAAA-0001", "boot"))
	u.device(usbBus, "sda", "sda2", "8:2", usbVolume("ext4", "root-uuid", "root"))
	u.write("mountinfo", "20 1 8:2 / / rw,noatime shared:1 - ext4 /dev/root rw\n")
}

func (u *usbTestTree) labels() []string {
	u.t.Helper()
	media, err := u.host.list()
	if err != nil {
		u.t.Fatal(err)
	}
	out := []string{}
	for _, medium := range media {
		out = append(out, medium.Label)
	}
	return out
}

func TestUSBNeverOffersTheSystemDisk(t *testing.T) {
	tree := newUSBTestTree(t)
	tree.systemStick()
	if got := tree.labels(); len(got) != 0 {
		t.Fatalf("system stick offered: %v", got)
	}
	tree.device("platform/pcie/usb1/1-2/host1", "sdb", "sdb1", "8:17", usbVolume("vfat", "BBBB-0001", `Kids\x20Musik`))
	tree.device("platform/mmc/mmc0", "mmcblk0", "mmcblk0p1", "179:1", usbVolume("vfat", "CCCC-0001", "sdcard"))
	if got := tree.labels(); !slices.Equal(got, []string{"Kids Musik"}) {
		t.Fatalf("media %v", got)
	}
}

func TestUSBKeepsAwayFromDisksOfTheSystem(t *testing.T) {
	for name, prepare := range map[string]func(*usbTestTree){
		"mounted elsewhere": func(u *usbTestTree) {
			u.write("mountinfo", "50 20 8:18 / /srv/music rw - ext4 /dev/sdb2 rw\n")
		},
		"anonymous device number": func(u *usbTestTree) {
			u.write("mountinfo", "50 20 0:44 / /srv/music rw - btrfs /dev/sdb2 rw\n")
		},
		"swap":          func(u *usbTestTree) { u.write("swaps", "Filename Type\n/dev/sdb2 partition 1 0 -2\n") },
		"fstab uuid":    func(u *usbTestTree) { u.write("fstab", "UUID=\"DATA-UUID\" /mnt/x ext4 noauto 0 0\n") },
		"fstab part":    func(u *usbTestTree) { u.write("fstab", "PARTUUID=p-data-uuid /mnt/x ext4 noauto 0 0\n") },
		"fstab label":   func(u *usbTestTree) { u.write("fstab", "LABEL=My\\040Data /mnt/x ext4 noauto 0 0\n") },
		"fstab by-id":   func(u *usbTestTree) { u.write("fstab", "/dev/disk/by-id/stick-data-uuid /mnt/x ext4 noauto 0 0\n") },
		"fstab device":  func(u *usbTestTree) { u.write("fstab", "/dev/sdb2 /mnt/x ext4 noauto 0 0\n") },
		"device mapper": func(u *usbTestTree) { u.write("devices/"+usbBus+"/block/sdb/sdb2/holders/dm-0", "") },
	} {
		tree := newUSBTestTree(t)
		tree.device(usbBus, "sdb", "sdb", "8:16", "")
		tree.device(usbBus, "sdb", "sdb1", "8:17", usbVolume("vfat", "BBBB-0001", "one"))
		tree.device(usbBus, "sdb", "sdb2", "8:18", usbVolume("ext4", "data-uuid", `My\x20Data`))
		if got := tree.labels(); len(got) != 2 {
			t.Fatalf("%s: before: %v", name, got)
		}
		prepare(tree)
		// The other partition of that disk stays away too.
		if got := tree.labels(); len(got) != 0 {
			t.Errorf("%s: offered %v", name, got)
		}
	}
}

func TestUSBListFailsClosed(t *testing.T) {
	tree := newUSBTestTree(t)
	tree.device(usbBus, "sdb", "sdb1", "8:17", usbVolume("vfat", "BBBB-0001", "one"))
	if err := os.Remove(tree.host.mountinfo); err != nil {
		t.Fatal(err)
	}
	if media, err := tree.host.list(); err == nil {
		t.Fatalf("unknown mounts, still offered %v", media)
	}
}

func TestUSBListDescribesMedia(t *testing.T) {
	tree := newUSBTestTree(t)
	tree.device(usbBus, "sdb", "sdb", "8:16", usbVolume("vfat", "stale", "whole disk"))
	tree.device(usbBus, "sdb", "sdb1", "8:17", strings.Replace(usbVolume("vfat", "EFI-1", "efi"), "E:ID_PART_ENTRY_UUID", "E:ID_PART_ENTRY_TYPE="+efiPartitionType+"\nE:X", 1))
	tree.device(usbBus, "sdb", "sdb2", "8:18", usbVolume("ntfs", "N1", `\x1b[31mB\xc3\xbccher`))
	tree.device(usbBus, "sdb", "sdb3", "8:19", usbVolume("hfsplus", "H1", "mac"))
	tree.device("p/usb1/1-1", "sdc", "sdc", "8:32", usbVolume("exfat", "E1", ""))
	tree.device("p/usb1/1-2", "sdd", "sdd1", "8:49", usbVolume("ntfs", "N1", "copy"))
	media, err := tree.host.list()
	if err != nil || len(media) != 3 {
		t.Fatalf("%v %+v", err, media)
	}
	if media[0].Label != "[31mBücher" || !media[0].Supported || media[0].SizeBytes != 204800*512 || !usbMediaID.MatchString(media[0].ID) {
		t.Errorf("ntfs: %+v", media[0])
	}
	if media[1].Supported {
		t.Errorf("hfsplus: %+v", media[1])
	}
	if media[2].device != "sdc" || !media[2].Supported {
		t.Errorf("disk without partitions: %+v", media[2])
	}
	// The mount counts only with every protection and the right device.
	at := usbMountRoot + "/" + media[2].ID
	for line, want := range map[string]bool{
		"60 20 8:32 / " + at + " ro,nosuid,nodev,noexec - exfat /dev/sdc ro\n": true,
		"60 20 8:32 / " + at + " rw,nosuid,nodev,noexec - exfat /dev/sdc rw\n": false,
		"60 20 8:32 / " + at + " ro,nosuid,nodev - exfat /dev/sdc ro\n":        false,
		"60 20 8:49 / " + at + " ro,nosuid,nodev,noexec - exfat /dev/sdc ro\n": false,
	} {
		tree.write("mountinfo", line)
		media, err := tree.host.list()
		if err != nil || len(media) != 3 || media[2].Mounted != want {
			t.Errorf("%q: %v %+v", line, err, media)
		}
	}
}

func TestUSBMountOptionsStayReadOnly(t *testing.T) {
	for _, filesystem := range []string{"vfat", "exfat", "ntfs", "ext4"} {
		kind, ok := usbMountType(filesystem)
		options := usbMountOptions(kind, 986, 985)
		for _, wanted := range []string{"ro", "nosuid", "nodev", "noexec"} {
			if !ok || !slices.Contains(options, wanted) {
				t.Errorf("%s lacks %s: %v", filesystem, wanted, options)
			}
		}
	}
	if !slices.Contains(usbMountOptions("ext4", 0, 0), "noload") {
		t.Error("ext4 would replay its journal")
	}
	for _, id := range []string{"", "usb-", "usb-../../etc", "usb-0123456789abcdeF", "usb-0123456789abcdef/x"} {
		if err := mountUSB(t.Context(), id); err == nil {
			t.Errorf("accepted %q", id)
		}
		if err := unmountUSB(t.Context(), id); err == nil {
			t.Errorf("unmount accepted %q", id)
		}
	}
}
