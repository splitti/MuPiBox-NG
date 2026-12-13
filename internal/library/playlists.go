package library

import (
	"bufio"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func isPlaylistExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".m3u", ".m3u8", ".pls":
		return true
	default:
		return false
	}
}

func parseLocalPlaylist(path, root string, known map[string]Track) []Track {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(raw) >= 3 && raw[0] == 0xef && raw[1] == 0xbb && raw[2] == 0xbf {
		raw = raw[3:]
	}
	text := decodePlaylistText(raw)
	entries := []string{}
	if strings.EqualFold(filepath.Ext(path), ".pls") {
		type plsEntry struct {
			index int
			path  string
		}
		ordered := []plsEntry{}
		scanner := bufio.NewScanner(strings.NewReader(text))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			key, value, ok := strings.Cut(line, "=")
			if !ok || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(key)), "file") {
				continue
			}
			n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(key)), "file"))
			if err != nil || strings.TrimSpace(value) == "" {
				continue
			}
			ordered = append(ordered, plsEntry{index: n, path: strings.TrimSpace(value)})
		}
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].index < ordered[j].index })
		for _, item := range ordered {
			entries = append(entries, item.path)
		}
	} else {
		scanner := bufio.NewScanner(strings.NewReader(text))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			entries = append(entries, line)
		}
	}

	out := make([]Track, 0, len(entries))
	for _, entry := range entries {
		resolved, ok := resolveLocalPlaylistEntry(path, root, entry)
		if !ok {
			continue
		}
		if track, exists := known[resolved]; exists {
			// Preserve duplicates and playlist order deliberately; both can be
			// meaningful in hand-authored children's playlists.
			out = append(out, track)
		}
	}
	return out
}

func resolveLocalPlaylistEntry(playlistPath, root, entry string) (string, bool) {
	entry = strings.TrimSpace(strings.Trim(entry, `"`))
	if entry == "" {
		return "", false
	}
	windowsDrive := len(entry) > 2 && entry[1] == ':' && (entry[2] == '\\' || entry[2] == '/') &&
		(entry[0]|0x20 >= 'a' && entry[0]|0x20 <= 'z')
	if !windowsDrive {
		if parsed, err := url.Parse(entry); err == nil && parsed.Scheme != "" {
			if parsed.Scheme != "file" {
				return "", false // local playlists never become an internet-stream bypass
			}
			entry = parsed.Path
		}
	}
	// Windows tools write backslashes; a backslash in a real file name is rare
	// enough that treating it as a separator is the better guess.
	entry = strings.ReplaceAll(entry, `\`, "/")
	if windowsDrive {
		entry = entry[2:]
	}
	if resolved, ok := resolvePlaylistPathInsideRoot(playlistPath, root, entry); ok {
		return resolved, true
	}
	// A playlist copied from another computer carries that computer's absolute
	// paths; the file itself usually sits right next to the list.
	if strings.HasPrefix(entry, "/") {
		if base := path.Base(entry); base != "/" && base != "." {
			return resolvePlaylistPathInsideRoot(playlistPath, root, base)
		}
	}
	return "", false
}

func resolvePlaylistPathInsideRoot(playlistPath, root, entry string) (string, bool) {
	candidate := filepath.FromSlash(entry)
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(filepath.Dir(playlistPath), candidate)
	}
	candidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", false
	}
	candidate, err = filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", false
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(realRoot, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return candidate, true
}

// playlistStaysInDir reports whether every resolved playlist entry is a file of
// dir itself, i.e. the list only describes the order of that one folder.
func playlistStaysInDir(tracks []Track, dir string) bool {
	for _, track := range tracks {
		if filepath.Dir(track.Path) != dir {
			return false
		}
	}
	return len(tracks) > 0
}

// applyPlaylistOrder puts the folder's tracks into playlist order. Tracks the
// playlist does not mention (or that it lists under a name that cannot be
// resolved) keep their usual order behind the listed ones, so a stale or
// partly unreadable playlist never hides an episode.
func applyPlaylistOrder(folderTracks, playlist []Track) []Track {
	inFolder := make(map[string]bool, len(folderTracks))
	for _, track := range folderTracks {
		inFolder[track.ID] = true
	}
	used := make(map[string]bool, len(folderTracks))
	out := make([]Track, 0, len(folderTracks))
	for _, track := range playlist {
		if inFolder[track.ID] && !used[track.ID] {
			used[track.ID] = true
			out = append(out, track)
		}
	}
	for _, track := range folderTracks {
		if !used[track.ID] {
			out = append(out, track)
		}
	}
	return out
}

// decodePlaylistText returns the playlist as UTF-8. Windows tools such as
// Mp3tag or Winamp usually write .m3u files in Windows-1252, which would
// otherwise break every entry whose file name contains an umlaut.
func decodePlaylistText(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	var b strings.Builder
	b.Grow(len(raw) + len(raw)/8)
	for _, c := range raw {
		if c >= 0x80 && c <= 0x9f {
			if r := windows1252High[c-0x80]; r != 0 {
				b.WriteRune(r)
				continue
			}
		}
		b.WriteRune(rune(c))
	}
	return b.String()
}

// windows1252High maps 0x80–0x9F; every other byte equals its Latin-1 code point.
var windows1252High = [32]rune{
	0x20AC, 0, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0, 0x017D, 0,
	0, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0, 0x017E, 0x0178,
}
