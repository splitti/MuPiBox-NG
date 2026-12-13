// Package bootconfig parses and classifies the manufacturer-mandated
// dtparam=/dtoverlay= lines MuPiBox-NG manages inside a Raspberry Pi boot
// config.txt, without ever duplicating or overwriting a line some other
// tool (DietPi's own dietpi-config, or the person setting up the box by
// hand) already wrote outside MuPiBox-NG's own idempotent marker block --
// see cmd/mupibox-system-agent's setMuPiHATAudioBlock for the original,
// single-purpose version of this mechanism this package generalizes.
//
// Pure logic only, no file I/O: callers pass in file content already
// read and split into lines. This lets both the unprivileged
// internal/server (read-only status, no root needed to read config.txt)
// and the root-only mupibox-system-agent (the only process allowed to
// write it) share one conflict-detection implementation instead of two
// that could drift apart.
package bootconfig

import "strings"

const (
	// StatusManaged means the line is present exactly as expected inside
	// MuPiBox-NG's own marker block -- we wrote it and are responsible
	// for it.
	StatusManaged = "managed"
	// StatusSatisfiedExternal means the exact expected line already
	// exists somewhere outside our marker block (e.g. dietpi-config
	// already enabled it) -- nothing to do, and we must never duplicate
	// it into our own block.
	StatusSatisfiedExternal = "satisfied_external"
	// StatusMissing means neither of the above: nothing on this
	// parameter exists anywhere in the file yet.
	StatusMissing = "missing"
	// StatusConflict means a line with the same parameter identity (see
	// Key) exists outside our block, but with a different value/
	// arguments. Never auto-corrected: doing so could silently override
	// a deliberate choice made by DietPi or the person running the box.
	StatusConflict = "conflict"
)

// LineStatus is one manufacturer-mandated config.txt line's classification.
type LineStatus struct {
	// Key is the line's parameter identity (see Key), included so a
	// caller can match a conflict back to a specific setting without
	// re-parsing Expected/Actual itself.
	Key string `json:"key"`
	// Expected is the exact line MuPiBox-NG wants present.
	Expected string `json:"expected"`
	// Actual is the conflicting or satisfying line actually found
	// (StatusConflict/StatusSatisfiedExternal only).
	Actual string `json:"actual,omitempty"`
	Status string `json:"status"`
}

// Key extracts a dtparam=/dtoverlay= directive's identity for conflict
// detection -- the part that must be unique, ignoring its value/
// arguments:
//
//	dtparam=i2c_arm=on                             -> "dtparam:i2c_arm"
//	dtparam=i2c_arm_baudrate=50000                 -> "dtparam:i2c_arm_baudrate"
//	dtoverlay=gpio-poweroff,gpiopin=4,active_low=1 -> "dtoverlay:gpio-poweroff"
//
// Two lines with the same key but different full text describe the same
// setting with conflicting values, not two independent settings. Anything
// that is not a recognizable dtparam=/dtoverlay= directive (comments --
// including a commented-out "#dtparam=..." -- blank lines, or any other
// config.txt directive) returns ok=false and is never matched against.
func Key(line string) (key string, ok bool) {
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "dtparam="):
		rest := strings.TrimPrefix(trimmed, "dtparam=")
		name, _, found := strings.Cut(rest, "=")
		if !found || name == "" {
			return "", false
		}
		return "dtparam:" + name, true
	case strings.HasPrefix(trimmed, "dtoverlay="):
		rest := strings.TrimPrefix(trimmed, "dtoverlay=")
		name, _, _ := strings.Cut(rest, ",")
		if name == "" {
			return "", false
		}
		return "dtoverlay:" + name, true
	default:
		return "", false
	}
}

// FindBlock returns the [begin,end] line indices of a well-formed
// beginMarker/endMarker pair in lines (both present, end after begin), or
// -1,-1 if the pair is absent, incomplete, or out of order.
func FindBlock(lines []string, beginMarker, endMarker string) (begin, end int) {
	begin, end = -1, -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == beginMarker && begin == -1:
			begin = i
		case trimmed == endMarker && begin != -1 && end == -1:
			end = i
		}
	}
	if begin == -1 || end == -1 || end <= begin {
		return -1, -1
	}
	return begin, end
}

// StripBlock returns lines with a well-formed beginMarker/endMarker block
// (markers included) removed, so what remains is only ever "external"
// content for the purposes of ComputeStatus. Returns a copy; lines is
// never modified. A missing/malformed block is a no-op copy.
func StripBlock(lines []string, beginMarker, endMarker string) []string {
	begin, end := FindBlock(lines, beginMarker, endMarker)
	if begin == -1 {
		return append([]string{}, lines...)
	}
	out := make([]string, 0, len(lines)-(end-begin+1))
	out = append(out, lines[:begin]...)
	out = append(out, lines[end+1:]...)
	return out
}

// ComputeStatus classifies each of managedLines against lines. Lines
// strictly between a well-formed beginMarker/endMarker pair are treated
// as "ours" (StatusManaged on an exact match); every other non-comment,
// non-blank line is "external" and may satisfy, conflict with, or be
// unrelated to each managed line (see Key, and the Status* constants).
//
// Pass lines with the caller's own block already removed (StripBlock) to
// force every managed line to classify as satisfied_external/conflict/
// missing only, e.g. to compute what a fresh write needs to add.
func ComputeStatus(lines []string, beginMarker, endMarker string, managedLines []string) []LineStatus {
	begin, end := FindBlock(lines, beginMarker, endMarker)
	inOwnBlock := func(i int) bool { return begin != -1 && i > begin && i < end }
	isMarker := func(i int) bool { return i == begin || i == end }

	statuses := make([]LineStatus, 0, len(managedLines))
	for _, expected := range managedLines {
		expectedKey, _ := Key(expected)
		status := LineStatus{Key: expectedKey, Expected: expected, Status: StatusMissing}

		managed := false
		for i := range lines {
			if !inOwnBlock(i) {
				continue
			}
			if strings.TrimSpace(lines[i]) == expected {
				managed = true
				break
			}
		}
		if managed {
			status.Status = StatusManaged
			statuses = append(statuses, status)
			continue
		}

		for i, line := range lines {
			if inOwnBlock(i) || isMarker(i) {
				continue
			}
			trimmed := strings.TrimSpace(line)
			key, ok := Key(trimmed)
			if !ok || key != expectedKey {
				continue
			}
			status.Actual = trimmed
			if trimmed == expected {
				status.Status = StatusSatisfiedExternal
			} else {
				status.Status = StatusConflict
			}
			break
		}
		statuses = append(statuses, status)
	}
	return statuses
}

// Configured reports whether every classified line is already accounted
// for (managed by us, or already satisfied by something external) -- i.e.
// nothing is missing and nothing conflicts.
func Configured(statuses []LineStatus) bool {
	for _, s := range statuses {
		if s.Status != StatusManaged && s.Status != StatusSatisfiedExternal {
			return false
		}
	}
	return true
}

// Conflicts returns the subset of statuses whose Status is StatusConflict.
func Conflicts(statuses []LineStatus) []LineStatus {
	out := make([]LineStatus, 0)
	for _, s := range statuses {
		if s.Status == StatusConflict {
			out = append(out, s)
		}
	}
	return out
}
