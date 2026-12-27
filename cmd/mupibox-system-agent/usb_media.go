package main

// Read-only access to USB storage. The core names a medium only by its ID;
// device, file system type and mount options are decided here from what the
// kernel and udev report. A disk the system itself uses is never offered:
// many boxes start from a USB stick or SSD.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// usbMountRoot lies below /run, which only root can write. The directories
// below /var/lib/mupibox-ng belong to the mupibox account, which could swap
// one of them for a link before root mounts there.
const usbMountRoot = "/run/mupibox-usb"

const usbMaxMedia = 8

var usbMediaID = regexp.MustCompile(`^usb-[0-9a-f]{16}$`)
var usbBusDirectory = regexp.MustCompile(`^usb[0-9]+$`)
var blockDeviceName = regexp.MustCompile(`^[a-z0-9]{1,32}$`)

type usbMedium struct {
	ID         string `json:"id"`
	Label      string `json:"label,omitempty"`
	Filesystem string `json:"filesystem"`
	SizeBytes  int64  `json:"size_bytes"`
	Supported  bool   `json:"supported"`
	Mounted    bool   `json:"mounted"`

	disk   string
	device string // kernel name, e.g. sdb1
	number string // major:minor
}

// usbHost is the view of the system; tests point it at a prepared tree.
type usbHost struct {
	sys       string // /sys/class/block
	udev      string // /run/udev/data
	mountinfo string // of PID 1: this service's own view hides /root, /home and /tmp
	swaps     string
	fstab     string
}

var realUSBHost = usbHost{sys: "/sys/class/block", udev: "/run/udev/data", mountinfo: "/proc/1/mountinfo", swaps: "/proc/swaps", fstab: "/etc/fstab"}

// usbMountMu keeps "still unused by the system" true until the mount is done.
var usbMountMu sync.Mutex

type blockDevice struct {
	name, disk, number string
	partition          bool
	size               int64
	properties         map[string]string
	links              []string
}

type mountEntry struct{ number, target, options, filesystem, source string }

func parseMountinfo(raw string) []mountEntry {
	unescape := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	var out []mountEntry
	for _, line := range strings.Split(raw, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		a, b := strings.Fields(left), strings.Fields(right)
		if len(a) < 6 || len(b) < 2 {
			continue
		}
		out = append(out, mountEntry{number: a[2], target: unescape.Replace(a[4]), options: a[5], filesystem: b[0], source: unescape.Replace(b[1])})
	}
	return out
}

// usbDevices returns every block device behind a USB port, system disk included.
func (h usbHost) usbDevices() ([]blockDevice, error) {
	entries, err := os.ReadDir(h.sys)
	if err != nil {
		return nil, err
	}
	var out []blockDevice
	for _, entry := range entries {
		name := entry.Name()
		if !blockDeviceName.MatchString(name) {
			continue
		}
		path, err := filepath.EvalSymlinks(filepath.Join(h.sys, name))
		if err != nil {
			continue // unplugged meanwhile
		}
		if !slices.ContainsFunc(strings.Split(path, "/"), usbBusDirectory.MatchString) {
			continue
		}
		device := blockDevice{name: name, disk: name, number: readTrimmed(filepath.Join(path, "dev")), properties: map[string]string{}}
		if _, err := os.Stat(filepath.Join(path, "partition")); err == nil {
			device.partition, device.disk = true, filepath.Base(filepath.Dir(path))
		}
		if sectors, err := strconv.ParseInt(readTrimmed(filepath.Join(path, "size")), 10, 64); err == nil {
			device.size = sectors * 512
		}
		for _, line := range strings.Split(readTrimmed(filepath.Join(h.udev, "b"+device.number)), "\n") {
			if link, ok := strings.CutPrefix(line, "S:"); ok {
				device.links = append(device.links, "/dev/"+link)
			} else if property, ok := strings.CutPrefix(line, "E:"); ok {
				key, value, _ := strings.Cut(property, "=")
				device.properties[key] = value
			}
		}
		out = append(out, device)
	}
	return out, nil
}

// systemDisks returns the disks with any part in use by the system or meant
// for it in /etc/fstab. An unreadable source is an error, never "unused".
func (h usbHost) systemDisks(devices []blockDevice, mounts []mountEntry) (map[string]bool, error) {
	swaps, err := os.ReadFile(h.swaps)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	table, err := os.ReadFile(h.fstab)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	used := map[string]bool{} // device paths and TAG=value references
	for _, line := range strings.Split(string(swaps), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			used[fields[0]] = true
		}
	}
	for _, line := range strings.Split(string(table), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		used[strings.ToLower(strings.ReplaceAll(fields[0], `"`, ""))] = true
		used[fields[0]] = true
	}
	for _, mount := range mounts {
		if filepath.Dir(mount.target) != usbMountRoot {
			used[mount.number], used[mount.source] = true, true
		}
	}
	system := map[string]bool{}
	for _, device := range devices {
		names := append([]string{device.number, "/dev/" + device.name}, device.links...)
		for tag, property := range map[string]string{"uuid": "ID_FS_UUID", "label": "ID_FS_LABEL", "partuuid": "ID_PART_ENTRY_UUID", "partlabel": "ID_PART_ENTRY_NAME"} {
			for _, value := range []string{device.properties[property], decodeUdev(device.properties[property+"_ENC"]), decodeUdev(device.properties[property])} {
				if value != "" {
					names = append(names, tag+"="+strings.ToLower(value), tag+"="+strings.ToLower(strings.ReplaceAll(value, " ", `\040`)))
				}
			}
		}
		holders, _ := os.ReadDir(filepath.Join(h.sys, device.name, "holders"))
		if len(holders) > 0 || slices.ContainsFunc(names, func(name string) bool { return used[name] || used[strings.ToLower(name)] }) {
			system[device.disk] = true
		}
	}
	return system, nil
}

// decodeUdev undoes the \x20 style escapes of the *_ENC properties.
func decodeUdev(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+3 < len(value) && value[i+1] == 'x' {
			if b, err := hex.DecodeString(value[i+2 : i+4]); err == nil {
				out.WriteByte(b[0])
				i += 3
				continue
			}
		}
		out.WriteByte(value[i])
	}
	return out.String()
}

// usbLabel makes a volume name from an unknown stick safe to display.
func usbLabel(device blockDevice) string {
	label := decodeUdev(device.properties["ID_FS_LABEL_ENC"])
	if !utf8.ValidString(label) {
		return ""
	}
	label = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, label))
	if runes := []rune(label); len(runes) > 48 {
		label = string(runes[:48])
	}
	return label
}

// usbMountType maps udev's file system name to the kernel driver.
func usbMountType(filesystem string) (string, bool) {
	switch filesystem {
	case "vfat", "exfat", "ext4":
		return filesystem, true
	case "ntfs":
		return "ntfs3", true
	}
	return "", false
}

const efiPartitionType = "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"

func (h usbHost) list() ([]usbMedium, error) {
	raw, err := os.ReadFile(h.mountinfo)
	if err != nil {
		return nil, err
	}
	mounts := parseMountinfo(string(raw))
	devices, err := h.usbDevices()
	if err != nil {
		return nil, err
	}
	system, err := h.systemDisks(devices, mounts)
	if err != nil {
		return nil, err
	}
	partitioned := map[string]bool{}
	for _, device := range devices {
		if device.partition {
			partitioned[device.disk] = true
		}
	}
	media, known := []usbMedium{}, map[string]bool{}
	for _, device := range devices {
		filesystem := device.properties["ID_FS_TYPE"]
		if system[device.disk] || (!device.partition && partitioned[device.disk]) || device.size <= 0 || device.number == "" ||
			device.properties["ID_FS_USAGE"] != "filesystem" || strings.EqualFold(device.properties["ID_PART_ENTRY_TYPE"], efiPartitionType) {
			continue
		}
		identity := "uuid\x00" + filesystem + "\x00" + device.properties["ID_FS_UUID"]
		if device.properties["ID_FS_UUID"] == "" {
			// Some old sticks have no volume ID; the hardware's serial number stays the same.
			if device.properties["ID_SERIAL"] == "" {
				continue
			}
			identity = "serial\x00" + device.properties["ID_SERIAL"] + "\x00" + device.properties["ID_PART_ENTRY_NUMBER"]
		}
		sum := sha256.Sum256([]byte(identity))
		medium := usbMedium{ID: "usb-" + hex.EncodeToString(sum[:8]), Label: usbLabel(device), Filesystem: filesystem,
			SizeBytes: device.size, disk: device.disk, device: device.name, number: device.number}
		if known[medium.ID] || len(media) >= usbMaxMedia {
			continue // of two identical copies only the first is offered
		}
		known[medium.ID] = true
		_, medium.Supported = usbMountType(filesystem)
		medium.Mounted = usbMountValid(mounts, medium)
		media = append(media, medium)
	}
	return media, nil
}

// usbMountValid reports whether exactly this medium, and nothing on top of
// it, is mounted at its place with every protection in force.
func usbMountValid(mounts []mountEntry, medium usbMedium) bool {
	found := false
	for _, mount := range mounts {
		if mount.target != filepath.Join(usbMountRoot, medium.ID) {
			continue
		}
		options := strings.Split(mount.options, ",")
		for _, wanted := range []string{"ro", "nosuid", "nodev", "noexec"} {
			if !slices.Contains(options, wanted) {
				return false
			}
		}
		kind, _ := usbMountType(medium.Filesystem)
		if found || mount.number != medium.number || mount.filesystem != kind {
			return false
		}
		found = true
	}
	return found
}

func usbMountOptions(kind string, uid, gid int) []string {
	// device-bound: systemd takes the mount away with the stick.
	options := []string{"ro", "nosuid", "nodev", "noexec", "x-systemd.device-bound=yes"}
	owner := []string{fmt.Sprintf("uid=%d", uid), fmt.Sprintf("gid=%d", gid), "fmask=0337", "dmask=0227"}
	switch kind {
	case "vfat":
		options = append(append(options, owner...), "utf8", "errors=remount-ro")
	case "exfat":
		options = append(append(options, owner...), "iocharset=utf8", "errors=remount-ro")
	case "ntfs3":
		options = append(append(options, owner...), "iocharset=utf8")
	case "ext4":
		// noload: an unclean journal is not replayed. An unknown disk must
		// not choose errors=panic either.
		options = append(options, "noload", "errors=remount-ro")
	}
	return options
}

// claimUSBDisk asks the kernel itself whether anything on the disk is in use:
// an exclusive open fails for every mounted, swap or mapped volume, in
// whatever namespace. Volumes mounted here are left out.
func claimUSBDisk(medium usbMedium) error {
	devices, err := realUSBHost.usbDevices()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(realUSBHost.mountinfo)
	if err != nil {
		return err
	}
	ours := map[string]bool{}
	for _, mount := range parseMountinfo(string(raw)) {
		if filepath.Dir(mount.target) == usbMountRoot {
			ours[mount.number] = true
		}
	}
	for _, device := range devices {
		if device.disk != medium.disk || ours[device.number] || !device.partition && device.name != medium.device {
			continue
		}
		file, err := os.OpenFile("/dev/"+device.name, os.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_EXCL, 0)
		if err != nil {
			return fmt.Errorf("USB disk is in use: %w", err)
		}
		file.Close()
	}
	return nil
}

// lockBlockDevice makes the kernel refuse every write to the medium, whatever
// a file system driver wants to repair.
func lockBlockDevice(device, number string) error {
	file, err := os.OpenFile("/dev/"+device, os.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFBLK || fmt.Sprintf("%d:%d", unix.Major(stat.Rdev), unix.Minor(stat.Rdev)) != number {
		return errors.New("USB medium changed")
	}
	if err := unix.IoctlSetPointerInt(int(file.Fd()), unix.BLKROSET, 1); err != nil {
		return fmt.Errorf("write protection: %w", err)
	}
	readOnly, err := unix.IoctlGetInt(int(file.Fd()), unix.BLKROGET)
	if err != nil || readOnly != 1 {
		return errors.New("write protection could not be confirmed")
	}
	return nil
}

func findUSBMedium(id string) (usbMedium, error) {
	if !usbMediaID.MatchString(id) {
		return usbMedium{}, errors.New("invalid USB medium")
	}
	media, err := realUSBHost.list()
	if err != nil {
		return usbMedium{}, err
	}
	for _, medium := range media {
		if medium.ID == id {
			return medium, nil
		}
	}
	return usbMedium{}, errors.New("USB medium not found")
}

func mountUSB(ctx context.Context, id string) error {
	usbMountMu.Lock()
	defer usbMountMu.Unlock()
	medium, err := findUSBMedium(id)
	if err != nil {
		return err
	}
	if medium.Mounted {
		return nil
	}
	kind, ok := usbMountType(medium.Filesystem)
	if !ok {
		return errors.New("USB file system is not supported")
	}
	target := filepath.Join(usbMountRoot, id)
	if hostMountPoint(target) { // left over from a stick pulled out
		if err := detachUSB(ctx, id); err != nil {
			return err
		}
	}
	account, err := user.Lookup("mupibox")
	if err != nil {
		return fmt.Errorf("lookup mupibox account: %w", err)
	}
	uid, uidErr := strconv.Atoi(account.Uid)
	gid, gidErr := strconv.Atoi(account.Gid)
	if err := errors.Join(uidErr, gidErr); err != nil {
		return err
	}
	if err := claimUSBDisk(medium); err != nil {
		return err
	}
	if err := lockBlockDevice(medium.device, medium.number); err != nil {
		return err
	}
	// systemd creates the directory and mounts in the host's namespace.
	if err := runCommand(ctx, "systemd-mount", "--quiet", "--collect", "--fsck=no", "--type="+kind,
		"--property=LazyUnmount=yes", "--property=TimeoutSec=20s",
		"--options="+strings.Join(usbMountOptions(kind, uid, gid), ","), "/dev/"+medium.device, target); err != nil {
		return fmt.Errorf("mount USB medium: %w", err)
	}
	if raw, err := os.ReadFile(realUSBHost.mountinfo); err != nil || !usbMountValid(parseMountinfo(string(raw)), medium) {
		_ = detachUSB(ctx, id)
		return errors.New("USB mount is not protected as required")
	}
	return nil
}

func detachUSB(ctx context.Context, id string) error {
	return runHostCommand(ctx, "mupibox-usb-unmount-"+id+".service", 10, "umount", "-l", "--", filepath.Join(usbMountRoot, id))
}

// unmountUSB also works after the stick is gone and udev forgot it.
func unmountUSB(ctx context.Context, id string) error {
	usbMountMu.Lock()
	defer usbMountMu.Unlock()
	if !usbMediaID.MatchString(id) {
		return errors.New("invalid USB medium")
	}
	if !hostMountPoint(filepath.Join(usbMountRoot, id)) {
		return nil
	}
	return detachUSB(ctx, id)
}
