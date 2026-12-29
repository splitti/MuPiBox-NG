package rfid

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// DeviceIdentity is a physical-device fingerprint that survives
// /dev/input/eventN renumbering across reboots and USB reconnects (see
// docs "RFID-Geräteidentität stabilisieren" -- persisting a raw eventN
// path is not robust: the kernel is free to hand that same number to a
// completely different device, such as the touchscreen, on the next
// boot).
//
// ByID is the strongest signal when present: it is the basename of a
// /dev/input/by-id/* symlink, which udev already derives from
// vendor+product (and disambiguates a second identical device with a
// numeric suffix) and keeps pointed at the right eventN for us -- no
// matching logic of our own is needed when it hits.
//
// The remaining fields are the fallback used when no by-id symlink exists
// (a reduced udev ruleset, as some minimal DietPi images ship) or when
// ByID itself is absent from what's currently plugged in. Phys is stored
// for the admin/candidate list only -- it encodes the physical USB port,
// which legitimately changes if the very same reader is plugged into a
// different port, so it is deliberately NOT part of the match (that would
// turn a normal "moved to another USB port" reconnect into a false
// "device not found").
type DeviceIdentity struct {
	ByID    string `json:"by_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Product string `json:"product,omitempty"`
	Phys    string `json:"phys,omitempty"`
	Uniq    string `json:"uniq,omitempty"`
}

// Empty reports whether no identifying information is present at all. An
// empty identity must never be treated as "matches everything" -- it
// means "nothing configured yet" (see ResolveDeviceIdentity).
func (d DeviceIdentity) Empty() bool {
	return d == DeviceIdentity{}
}

// ErrAmbiguousReader is returned when more than one currently-present
// device matches the same stored identity. The caller must surface this
// to the admin and refuse to guess (see docs "mehrere passende Geräte
// existieren -> eindeutig behandeln statt blind das erste zu nehmen"),
// never silently open one of them.
var ErrAmbiguousReader = errors.New("rfid: multiple devices match the stored reader identity")

type enumeratedDevice struct {
	DevicePath string
	Identity   DeviceIdentity
}

// enumerateDevices lists every /dev/input/eventN currently present under
// sysfsRoot together with its identity, resolving ByID against byIDRoot
// (pass "/dev/input/by-id" in production; both are test-injectable, same
// pattern as DetectCandidateReaders(sysfsRoot)).
func enumerateDevices(sysfsRoot, byIDRoot string) []enumeratedDevice {
	entries, err := os.ReadDir(sysfsRoot)
	if err != nil {
		return nil
	}
	byID := byIDTargets(byIDRoot)
	var out []enumeratedDevice
	for _, entry := range entries {
		match := eventDeviceName.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		deviceDir := filepath.Join(sysfsRoot, entry.Name())
		out = append(out, enumeratedDevice{
			DevicePath: filepath.Join("/dev/input", entry.Name()),
			Identity: DeviceIdentity{
				ByID:    byID[entry.Name()],
				Name:    strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "name"))),
				Vendor:  strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "id", "vendor"))),
				Product: strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "id", "product"))),
				Phys:    strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "phys"))),
				Uniq:    strings.TrimSpace(readSysfsFile(filepath.Join(deviceDir, "device", "uniq"))),
			},
		})
	}
	return out
}

// byIDTargets maps an eventN name (e.g. "event0") to the /dev/input/by-id
// symlink basename that currently points at it, if any. A missing/absent
// by-id directory (no udev, or a reduced ruleset) simply yields an empty
// map -- never an error, matching detect.go's own "sysfs may be
// incomplete" tolerance.
func byIDTargets(byIDRoot string) map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(byIDRoot)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join(byIDRoot, entry.Name()))
		if err != nil {
			continue
		}
		out[filepath.Base(target)] = entry.Name()
	}
	return out
}

// IdentityForDevicePath computes the current DeviceIdentity for one
// specific /dev/input/eventN, e.g. right after an admin explicitly picks
// a candidate -- that selection is trustworthy by construction (it came
// from DetectCandidateReaders' own live scan), so this simply re-reads
// the same data to persist alongside it. found=false means devicePath is
// not (or no longer) a real device under sysfsRoot.
func IdentityForDevicePath(sysfsRoot, byIDRoot, devicePath string) (identity DeviceIdentity, found bool) {
	for _, d := range enumerateDevices(sysfsRoot, byIDRoot) {
		if d.DevicePath == devicePath {
			return d.Identity, true
		}
	}
	return DeviceIdentity{}, false
}

// ResolveDeviceIdentity finds the current /dev/input/eventN for a
// previously stored DeviceIdentity.
//
// found=false, err=nil means the physical device simply is not present
// right now -- a normal, safe "disconnected" state, never an error (see
// docs "Reader temporär abwesend -> klarer Status, kein Crash"). err !=
// nil (ErrAmbiguousReader) means more than one present device matches;
// the caller must not guess.
//
// An empty want never matches anything (see DeviceIdentity.Empty), so a
// caller with no stored identity at all (a configuration saved before
// this feature existed) gets found=false and is expected to fall back to
// whatever raw device_path it has on record, exactly once, for migration
// -- see internal/server's StartRFIDReaderFromSettings.
//
// Two readers of the same model share one by-id link. taken names devices
// another reader of the box has open: they are out of the question. Of what
// is left, the one at the USB port used last wins.
func ResolveDeviceIdentity(sysfsRoot, byIDRoot string, want DeviceIdentity, taken ...string) (devicePath string, found bool, err error) {
	if want.Empty() {
		return "", false, nil
	}
	devices := slices.DeleteFunc(enumerateDevices(sysfsRoot, byIDRoot), func(d enumeratedDevice) bool {
		return slices.Contains(taken, d.DevicePath)
	})

	if want.ByID != "" {
		if path, ambiguous := matchOne(devices, func(id DeviceIdentity) bool { return id.ByID == want.ByID }); ambiguous {
			return "", false, ErrAmbiguousReader
		} else if path != "" {
			return path, true, nil
		}
		// No by-id hit (it can go missing after a replug under a reduced
		// udev ruleset) -- fall through to the weaker match below rather
		// than giving up.
	}

	path, ambiguous := matchOne(devices, func(id DeviceIdentity) bool { return identityMatches(id, want) })
	if ambiguous && want.Phys != "" {
		path, ambiguous = matchOne(devices, func(id DeviceIdentity) bool { return identityMatches(id, want) && id.Phys == want.Phys })
		ambiguous = ambiguous || path == ""
	}
	if ambiguous {
		return "", false, ErrAmbiguousReader
	}
	if path == "" {
		return "", false, nil
	}
	return path, true, nil
}

// matchOne returns the single device path matching predicate, "" if none
// match, or ambiguous=true if more than one does.
func matchOne(devices []enumeratedDevice, predicate func(DeviceIdentity) bool) (path string, ambiguous bool) {
	for _, d := range devices {
		if predicate(d.Identity) {
			if path != "" {
				return "", true
			}
			path = d.DevicePath
		}
	}
	return path, false
}

// identityMatches is the fallback match used when no by-id hit is
// available: Name must always agree (never open a different device model
// just because a vendor/product string happens to be unset on some
// kernel), Vendor/Product/Uniq must agree whenever want actually recorded
// them. This is intentionally never satisfied by an unrelated device like
// a touchscreen or a plain keyboard -- their Name never matches a
// configured RFID reader's Name.
func identityMatches(have, want DeviceIdentity) bool {
	if want.Name == "" || have.Name != want.Name {
		return false
	}
	if want.Vendor != "" && have.Vendor != want.Vendor {
		return false
	}
	if want.Product != "" && have.Product != want.Product {
		return false
	}
	if want.Uniq != "" && have.Uniq != want.Uniq {
		return false
	}
	return true
}
