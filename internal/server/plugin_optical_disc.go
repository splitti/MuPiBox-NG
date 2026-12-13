package server

import (
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// A snapshot is derived solely from the kernel CD TOC. Audio samples are never
// read by the SDK, nor are unrestricted device paths returned to an app.
type opticalTrackInfo struct {
	Number       int     `json:"number"`
	StartSeconds float64 `json:"start"`
	Duration     float64 `json:"duration"`
}
type opticalDiscInfo struct {
	AudioOnly bool               `json:"audioOnly"`
	Device    string             `json:"device"`
	First     int                `json:"first"`
	Last      int                `json:"last"`
	Tracks    int                `json:"tracks"`
	DiscID    string             `json:"discId"`
	TrackList []opticalTrackInfo `json:"trackList"`
}

func opticalDiscFromFrames(device string, first, last int, offsets []int, leadout int) (opticalDiscInfo, error) {
	var out opticalDiscInfo
	if !opticalIDPattern.MatchString(device) || first < 1 || last > 99 || last < first ||
		len(offsets) != last-first+1 || leadout < 150 || leadout > 1000000 {
		return out, errors.New("invalid audio CD TOC")
	}
	for i, v := range offsets {
		if v < 150 || v >= leadout || (i > 0 && v <= offsets[i-1]) {
			return out, errors.New("invalid CD track offsets")
		}
	}
	var sb strings.Builder
	sb.Grow(804)
	fmt.Fprintf(&sb, "%02X%02X%08X", first, last, leadout)
	for i := 1; i <= 99; i++ {
		var v int
		if i >= first && i <= last {
			v = offsets[i-first]
		}
		fmt.Fprintf(&sb, "%08X", v)
	}
	checksum := sha1.Sum([]byte(sb.String()))
	id := base64.StdEncoding.EncodeToString(checksum[:])
	id = strings.NewReplacer("+", ".", "/", "_", "=", "-").Replace(id)
	out = opticalDiscInfo{AudioOnly: true, Device: device, First: first, Last: last, Tracks: last - first + 1, DiscID: id,
		TrackList: make([]opticalTrackInfo, 0, len(offsets))}
	for i, v := range offsets {
		end := leadout
		if i+1 < len(offsets) {
			end = offsets[i+1]
		}
		out.TrackList = append(out.TrackList, opticalTrackInfo{
			Number: first + i, StartSeconds: float64(v-offsets[0]) / 75,
			Duration: float64(end-v) / 75,
		})
	}
	return out, nil
}
