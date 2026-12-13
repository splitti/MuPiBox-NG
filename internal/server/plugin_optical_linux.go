//go:build linux

package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	cdromReadTOCHDR   = 0x5305
	cdromReadTOCEntry = 0x5306
	cdromStop         = 0x5307
	cdromEject        = 0x5309
	cdromCloseTray    = 0x5319
	cdromDriveStatus  = 0x5326
	cdromDiscStatus   = 0x5327
	cdromLBA          = 0x01
	cdromLeadout      = 0xAA
	cdromDataTrack    = 0x04
	cdAudio           = 100
	cdMixed           = 105
	cdsNoInfo         = 0
	cdsNoDisc         = 1
	cdsTrayOpen       = 2
	cdsDriveNotReady  = 3
	cdsDiscOK         = 4
)

func opticalOpenDevice(id string) (int, error) {
	if !opticalIDPattern.MatchString(id) {
		return -1, errors.New("invalid USB drive")
	}
	return syscall.Open("/dev/"+id, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
}
func opticalIOCTL(fd int, code uintptr, arg uintptr) (uintptr, error) {
	v, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), code, arg)
	if errno != 0 {
		return 0, errno
	}
	return v, nil
}
func opticalDeviceStatus(id string) string {
	fd, err := opticalOpenDevice(id)
	if err != nil {
		return "unavailable"
	}
	defer syscall.Close(fd)
	v, err := opticalIOCTL(fd, cdromDriveStatus, 0)
	if err != nil {
		return "unknown"
	}
	switch v {
	case cdsNoDisc:
		return "empty"
	case cdsTrayOpen:
		return "tray-open"
	case cdsDriveNotReady:
		return "not-ready"
	case cdsDiscOK:
		return "ready"
	default:
		return "unknown"
	}
}
func opticalDiscDetails(id string) (opticalDiscInfo, error) {
	var zero opticalDiscInfo
	fd, err := opticalOpenDevice(id)
	if err != nil {
		return zero, err
	}
	defer syscall.Close(fd)
	disc, err := opticalIOCTL(fd, cdromDiscStatus, 0)
	if err != nil {
		return zero, fmt.Errorf("CD status: %w", err)
	}
	if disc != cdAudio && disc != cdMixed {
		return zero, errors.New("no readable audio CD")
	}
	var hdr [2]byte
	_, err = opticalIOCTL(fd, cdromReadTOCHDR, uintptr(unsafe.Pointer(&hdr[0])))
	if err != nil {
		return zero, fmt.Errorf("read TOC header: %w", err)
	}
	first, last := int(hdr[0]), int(hdr[1])
	if first < 1 || last > 99 || first > last {
		return zero, errors.New("invalid CD TOC header")
	}
	offsets := make([]int, 0, last-first+1)
	readEntry := func(track byte) (int, bool, error) {
		// Linux struct cdrom_tocentry: track, adr/ctrl, format, pad, 4-byte
		// LBA, datamode, tail padding (12 bytes). Verified with linux/cdrom.h.
		var entry [12]byte
		entry[0] = track
		entry[2] = cdromLBA
		_, e := opticalIOCTL(fd, cdromReadTOCEntry, uintptr(unsafe.Pointer(&entry[0])))
		if e != nil {
			return 0, false, e
		}
		lba := int(int32(binary.NativeEndian.Uint32(entry[4:8])))
		return lba + 150, entry[1]&(cdromDataTrack<<4) != 0, nil
	}
	audioLast := last
	firstDataStart := 0
	for t := first; t <= last; t++ {
		lba, data, e := readEntry(byte(t))
		if e != nil {
			return zero, fmt.Errorf("CD track %d TOC: %w", t, e)
		}
		if data {
			// Only standard CD-Extra with exactly one *trailing* data
			// session is supported. Others cannot safely use audio CDDA.
			if t != last || t == first || firstDataStart != 0 {
				return zero, errors.New("unsupported mixed-mode CD track layout")
			}
			audioLast = t - 1
			firstDataStart = lba
			continue
		}
		if firstDataStart != 0 {
			return zero, errors.New("audio after data track not supported")
		}
		offsets = append(offsets, lba)
	}
	end, _, err := readEntry(cdromLeadout)
	if err != nil {
		return zero, fmt.Errorf("CD lead-out: %w", err)
	}
	if firstDataStart != 0 {
		// MusicBrainz specification: a CD-Extra has a second-session
		// inter-session gap of 11,400 sectors before the data track.
		// The audio lead-out is therefore data-track-start - 11400.
		end = firstDataStart - 11400
		if end <= offsets[len(offsets)-1] {
			return zero, errors.New("invalid CD-Extra session lead-out")
		}
	}
	info, err := opticalDiscFromFrames(id, first, audioLast, offsets, end)
	info.AudioOnly = disc == cdAudio && firstDataStart == 0
	return info, err
}
func opticalDeviceControl(id, action string) error {
	fd, err := opticalOpenDevice(id)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	var code uintptr
	switch action {
	case "eject":
		code = cdromEject
	case "close":
		code = cdromCloseTray
	case "spindown":
		code = cdromStop
	default:
		return errors.New("unsupported optical device action")
	}
	_, err = opticalIOCTL(fd, code, 0)
	return err
}
