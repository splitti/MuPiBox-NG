package classicmigration

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func sortResume(records []map[string]any) {
	sort.SliceStable(records, func(i, j int) bool { return resumeTime(records[i]).Before(resumeTime(records[j])) })
}
func (p Plan) resumeTrackLists() map[string][]string {
	lists := map[string][]string{}
	for _, f := range p.Media {
		if isAudio(f.Relative) {
			d := path.Dir(f.Relative)
			lists[d] = append(lists[d], f.Relative)
		}
	}
	for k, tracks := range lists {
		sort.Strings(tracks)
		natural := append([]string(nil), tracks...)
		sort.SliceStable(natural, func(i, j int) bool { return library.NaturalLess(natural[i], natural[j]) })
		for i := range tracks {
			if tracks[i] != natural[i] {
				delete(lists, k)
				break
			}
		}
	}
	return lists
}
func (p Plan) localResume(m map[string]any, mediaRoot string, trackLists map[string][]string, durations map[string]int64) (store.Progress, bool) {
	var result store.Progress
	if val(m, "type") != "library" {
		return result, false
	}
	folder := val(m, "libraryPath")
	if folder == "" {
		// Older Classic records use category/artist/title.
		a, b, c := first(val(m, "resumelocalalbum"), val(m, "category")), val(m, "artist"), val(m, "title")
		if a == "" || b == "" || c == "" || strings.ContainsAny(a+b+c, "/\\") {
			return result, false
		}
		folder = path.Join(a, b, c)
	}
	if !safePath(folder) {
		return result, false
	}
	tracks := trackLists[folder]
	if len(tracks) == 0 {
		return result, false
	}
	n, ok := bounded(m, "resumelocalcurrentTracknr", 1, len(tracks))
	if !ok {
		return result, false
	}
	var pct float64
	switch x := m["resumelocalprogressTime"].(type) {
	case float64:
		pct = x
	case string:
		var err error
		pct, err = strconv.ParseFloat(x, 64)
		if err != nil {
			return result, false
		}
	default:
		return result, false
	}
	if math.IsNaN(pct) || math.IsInf(pct, 0) || pct < 0 || pct > 100 {
		return result, false
	}
	duration, cached := durations[tracks[n-1]]
	if !cached {
		duration, _ = probeDuration(mediaRoot, tracks[n-1])
		durations[tracks[n-1]] = duration
	}
	if duration <= 0 {
		return result, false
	}
	result = store.Progress{Provider: "local", MediaID: localID(tracks[n-1]), ContextID: localID(folder), ItemIndex: n - 1, DurationMS: duration, PositionMS: int64(math.Round(float64(duration) * pct / 100)), Title: strings.TrimSuffix(path.Base(tracks[n-1]), path.Ext(tracks[n-1])), ContextTitle: first(val(m, "title"), path.Base(folder)), UpdatedAt: resumeTime(m)}
	return result, true
}

// ffprobe sees only an inherited regular-file descriptor. Drop root privileges,
// disallow network protocols and bound runtime. No shell is involved.
func probeDuration(mediaRoot, relative string) (int64, bool) {
	root, err := os.OpenRoot(mediaRoot)
	if err != nil {
		return 0, false
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(relative))
	if err != nil {
		return 0, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	binary, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-v", "error", "-protocol_whitelist", "file", "-format_whitelist", "mp3,wav,flac,ogg,mov,aac,asf", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", "/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	if os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534, Groups: []uint32{}}}
	}
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || seconds > 30*86400 {
		return 0, false
	}
	return int64(math.Round(seconds * 1000)), true
}
