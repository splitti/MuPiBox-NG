package library

import (
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

// TrackOrder selects what decides the playing order inside a media folder.
type TrackOrder uint32

const (
	// orderUnknown marks folders restored from an index snapshot of an older
	// version: it does not say which tracks a folder playlist had listed.
	orderUnknown TrackOrder = iota
	// OrderByTags follows a playlist in the folder, then the disc, track and
	// episode number of the tags, then the file name.
	OrderByTags
	// OrderByFileName follows only the file name, like MuPiBox Classic.
	OrderByFileName
)

// ParseTrackOrder maps the stored setting; anything unknown is the default.
func ParseTrackOrder(value string) TrackOrder {
	if value == "filename" {
		return OrderByFileName
	}
	return OrderByTags
}

// activeTrackOrder is box-wide, like the metadata cache: every scan and every
// publication of the library has to agree on it.
var activeTrackOrder atomic.Uint32

// SetTrackOrder changes the order used from now on and reports whether it
// differs from before. Published folders follow with ApplyTrackOrder.
func SetTrackOrder(order TrackOrder) bool {
	if order != OrderByFileName {
		order = OrderByTags
	}
	old := TrackOrder(activeTrackOrder.Swap(uint32(order)))
	return old != order && (old != orderUnknown || order != OrderByTags)
}

func currentTrackOrder() TrackOrder {
	if order := TrackOrder(activeTrackOrder.Load()); order != orderUnknown {
		return order
	}
	return OrderByTags
}

// ApplyTrackOrder sorts the folders that were sorted for another setting. The
// tracks are copied first because a published slice is shared with readers.
// Nothing is read from disk, so this also works for a NAS that is asleep.
func ApplyTrackOrder(folders []Folder) {
	order := currentTrackOrder()
	for i := range folders {
		f := &folders[i]
		if f.Kind != "" || f.order == order || (f.order == orderUnknown && order == OrderByTags) {
			continue
		}
		f.Tracks = append(make([]Track, 0, len(f.Tracks)), f.Tracks...)
		sortFolderTracks(f.Tracks, order)
		f.order = order
	}
}

func sortFolderTracks(tracks []Track, order TrackOrder) {
	if order == OrderByFileName {
		keys := sortableTracks(tracks)
		sort.Stable(keys)
		return
	}
	sortMetadataTracks(tracks)
	sort.SliceStable(tracks, func(i, j int) bool {
		a, b := tracks[i].listed, tracks[j].listed
		return a != b && a != 0 && (b == 0 || a < b)
	})
}

// fileKey splits a path once; comparing the extension too would put
// "Part 1 b.mp3" before "Part 1.mp3".
type fileKey struct{ dir, name string }

func newFileKey(path string) fileKey {
	base := filepath.Base(path)
	return fileKey{dir: filepath.Dir(path), name: strings.TrimSuffix(base, filepath.Ext(base))}
}

func (a fileKey) less(b fileKey) bool {
	if a.dir != b.dir {
		return naturalLess(a.dir, b.dir)
	}
	return a.name != b.name && naturalLess(a.name, b.name)
}

type tracksByFile struct {
	tracks []Track
	keys   []fileKey
}

func sortableTracks(tracks []Track) tracksByFile {
	keys := make([]fileKey, len(tracks))
	for i := range tracks {
		keys[i] = newFileKey(tracks[i].Path)
	}
	return tracksByFile{tracks: tracks, keys: keys}
}

func (s tracksByFile) Len() int           { return len(s.tracks) }
func (s tracksByFile) Less(i, j int) bool { return s.keys[i].less(s.keys[j]) }
func (s tracksByFile) Swap(i, j int) {
	s.tracks[i], s.tracks[j] = s.tracks[j], s.tracks[i]
	s.keys[i], s.keys[j] = s.keys[j], s.keys[i]
}

// LegacyTrackID returns the track that stood at index before file names
// replaced the title as the last criterion. Favourites saved by early versions
// hold only that index; they must keep starting the same track.
func LegacyTrackID(f Folder, index int) (string, bool) {
	if index < 0 || index >= len(f.Tracks) {
		return "", false
	}
	if f.Kind != "" || f.order == orderUnknown {
		return f.Tracks[index].ID, true
	}
	tracks := append([]Track(nil), f.Tracks...)
	// The walk visited files in plain byte order; it decided between equals.
	sort.SliceStable(tracks, func(i, j int) bool { return tracks[i].Path < tracks[j].Path })
	sort.SliceStable(tracks, func(i, j int) bool {
		a, b := tracks[i], tracks[j]
		if a.listed != b.listed {
			return a.listed != 0 && (b.listed == 0 || a.listed < b.listed)
		}
		if less, decided := tagNumbersLess(a.Metadata, b.Metadata); decided {
			return less
		}
		return naturalLess(a.Title, b.Title)
	})
	return tracks[index].ID, true
}
