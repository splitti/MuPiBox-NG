package classicmigration

// This package converts Classic library metadata into a new NG database.
// Never extract a Classic archive to the root filesystem or use its settings as
// an NG database. Unknown data is reported, not silently interpreted.
import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"mupibox/internal/store"
)

const configEntry = "etc/mupibox/mupiboxconfig.json"
const oldLibrary = "home/dietpi/.mupibox/Sonos-Kids-Controller-master/server/config/data.json"
const newLibrary = "home/dietpi/.mupibox/data/library/data.json"
const maxJSON = 32 << 20

type Report struct {
	Entries       int            `json:"entries"`
	Converted     int            `json:"converted"`
	Categories    int            `json:"categories"`
	MediaFiles    int            `json:"media_files_in_archive"`
	Profiles      int            `json:"profiles_offline"`
	ResumeEntries int            `json:"resume_entries"`
	RFIDBindings  int            `json:"rfid_bindings_offline"`
	Skipped       map[string]int `json:"skipped"`
	OtherUsers    map[string]int `json:"other_users,omitempty"`
	Manual        []string       `json:"manual_steps"`
}

// Portable is what an import into a running box takes over: the active user's
// library. It carries no notes, they describe the offline migration.
func (r Report) Portable() map[string]int {
	skipped := 0
	for reason, n := range r.Skipped {
		if !strings.HasPrefix(reason, "resume_") && !strings.HasPrefix(reason, "rfid_") {
			skipped += n
		}
	}
	return map[string]int{"entries": r.Entries, "converted": r.Converted, "categories": r.Categories, "media_files": r.MediaFiles, "skipped": skipped}
}

type MediaFile struct {
	Relative string
	Entry    *zip.File
}

// Plan holds the active user's content (embedded) and, if several users share
// the box, the content of all of them with an allowlist per user.
type Plan struct {
	content
	Media  []MediaFile
	Report Report
	config map[string]any
	tags   []classicTag
	users  []userPlan
	family *content
	// touchSwitch is NG's way of changing the profile on the display.
	touchSwitch string
}

var jellyfinID = regexp.MustCompile("^[0-9A-Fa-f]{32}$|^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$")
var tidalNumeric = regexp.MustCompile("^[0-9]{1,15}$")
var tidalPlaylist = regexp.MustCompile("^[A-Za-z0-9_-]{1,120}$")
var spotifyID = regexp.MustCompile("^[A-Za-z0-9]{22}$")
var mediaExt = map[string]bool{".mp3": true, ".flac": true, ".wav": true, ".wma": true, ".ogg": true, ".opus": true, ".m4a": true, ".aac": true, ".m3u": true, ".m3u8": true, ".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

func IsClassic(a *zip.Reader) bool {
	for _, f := range a.File {
		if f.Name == configEntry {
			return true
		}
	}
	return false
}

func readJSON(f *zip.File, target any) error {
	if f == nil {
		return errors.New("required Classic file missing")
	}
	if f.UncompressedSize64 > maxJSON {
		return errors.New("Classic JSON exceeds limit")
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, maxJSON+1))
	if err != nil {
		return err
	}
	if len(data) > maxJSON {
		return errors.New("Classic JSON exceeds limit")
	}
	if err = json.Unmarshal(data, target); err != nil {
		return errors.New("invalid Classic JSON")
	}
	return nil
}
func val(m map[string]any, k string) string { s, _ := m[k].(string); return strings.TrimSpace(s) }
func first(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
func label(s string) map[string]string {
	for len(s) > 160 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return map[string]string{"de": s, "en": s}
}
func safePath(s string) bool {
	return s != "" && s != "." && path.Clean(s) == s && !path.IsAbs(s) && s != ".." && !strings.HasPrefix(s, "../") && !strings.ContainsAny(s, "\\\x00")
}
func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && len(s) <= 2048
}

// Read plans a conversion without modifying the running box. Archive paths
// are checked even for ignored entries, and all imported JSON is CRC checked.
func Read(a *zip.Reader) (Plan, error) {
	p := Plan{Report: Report{Skipped: map[string]int{}, Manual: []string{
		"Offline migration imports compatible volume, idle timers and parental settings; provider logins and hardware settings require review",
		"Portable Restore imports only the active user's navigation and supported media; profiles, NFC, settings and progress are offline-only",
		"Offline migration creates an NG profile for every user of a shared box and imports resolvable local progress and NFC bindings; unresolved checkpoints, artwork and extensions are retained for review",
		"Audible/Jellyfin/TIDAL references are migrated only for compatible IDs; reconnect the same provider/server. TIDAL tiles play once the community app MuPi TIDAL is installed and signed in",
		"Local files are optional; only audiobook, music and other folders are eligible; custom cover cache and playlists need manual review",
	}}}
	if len(a.File) > 200000 {
		return p, errors.New("too many archive entries")
	}
	entries := map[string]*zip.File{}
	var mediaBytes uint64
	for _, f := range a.File {
		n := strings.TrimSuffix(f.Name, "/")
		if !safePath(n) {
			return p, errors.New("unsafe Classic archive path")
		}
		if _, ok := entries[n]; ok {
			return p, errors.New("duplicate Classic archive path")
		}
		entries[n] = f
		if !f.Mode().IsRegular() && !f.Mode().IsDir() {
			return p, errors.New("unsupported Classic archive file type")
		}
		if relative, ok := strings.CutPrefix(n, "home/dietpi/MuPiBox/media/"); ok && f.Mode().IsRegular() {
			top, _, nested := strings.Cut(relative, "/")
			if nested && (top == "audiobook" || top == "music" || top == "other") && mediaExt[strings.ToLower(path.Ext(relative))] && strings.ToLower(path.Ext(relative)) != ".m3u" && strings.ToLower(path.Ext(relative)) != ".m3u8" {
				if f.UncompressedSize64 > (250<<30)-mediaBytes {
					return p, errors.New("Classic media exceeds restore size limit")
				}
				mediaBytes += f.UncompressedSize64
				p.Media = append(p.Media, MediaFile{Relative: relative, Entry: f})
				p.Report.MediaFiles++
			}
		}
	}
	var config map[string]any
	if err := readJSON(entries[configEntry], &config); err != nil {
		return p, err
	}
	p.config = config
	if _, ok := config["mupibox"].(map[string]any); !ok {
		return p, errors.New("not a recognized Classic configuration")
	}
	lib := entries[oldLibrary]
	if entries[newLibrary] != nil {
		if lib != nil {
			return p, errors.New("ambiguous Classic library paths")
		}
		lib = entries[newLibrary]
	}
	var data []map[string]any
	if err := readJSON(lib, &data); err != nil {
		return p, err
	}
	if data == nil {
		return p, errors.New("Classic library must be a JSON array")
	}
	p.Report.Entries = len(data)
	for n := range entries {
		switch {
		case n == "home/dietpi/.mupibox/data/users/users.json":
			// Validated below by readUsers.
		case strings.HasSuffix(n, "/resume.json"):
			p.Report.Skipped["resume_files"]++
		case strings.HasSuffix(n, "/tag-assignments.json"):
			p.Report.Skipped["rfid_files"]++
		}
	}
	local := localRoots(p.Media)
	_, p.Report.Converted = p.add(data, "", "", nil, p.Report.Skipped)
	for _, top := range local {
		p.addLocalRow(top)
	}
	p.Report.Categories = len(p.Navigation.Categories)
	if err := p.readUsers(entries, lib, data, local); err != nil {
		return p, err
	}
	p.readTags(entries)
	if err := store.ValidateNavigation(p.Navigation); err != nil {
		return p, err
	}
	return p, nil
}

// WriteDatabase writes a portable contents snapshot to a new file. Only a
// private staging database is changed; live settings and secrets stay intact.
func (p Plan) WriteDatabase(workDB, destination string) error {
	if len(p.Navigation.Categories) == 0 {
		return errors.New("no supported Classic entries for portable restore")
	}

	return p.content.write(workDB, destination)
}

func (c content) write(workDB, destination string) error {
	s, err := store.Open(workDB)
	if err != nil {
		return err
	}
	defer s.Close()
	if err = s.SaveNavigation(c.Navigation); err != nil {
		return err
	}
	for _, sp := range c.spotify {
		if _, err = s.InsertSpotifyContentItem(sp); err != nil {
			return err
		}
	}
	for _, r := range c.radios {
		if _, err = s.InsertRadioStation(r.RowID, r); err != nil {
			return err
		}
	}
	for _, item := range c.external {
		if _, err = s.InsertExternalContentItem(item); err != nil {
			return err
		}
	}
	return s.SnapshotContentOnly(destination)
}
