// Package library resolves local and mounted media without exposing arbitrary paths to clients.
package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const DefaultCover = "/mupibox-logo.svg"

type Track struct {
	ID string `json:"id"`
	// IndexedRevision detects replacements at the same path after rescans.
	IndexedRevision string        `json:"-"`
	Title           string        `json:"title"`
	Provider        string        `json:"provider,omitempty"`
	AccountID       string        `json:"-"`
	ResumePolicy    string        `json:"resume_policy,omitempty"`
	Path            string        `json:"-"`
	Metadata        MediaMetadata `json:"metadata,omitempty"`
	// Part places one part of a long remote stream inside the whole media;
	// nil for everything else (see StreamPart).
	Part *StreamPart `json:"-"`
	// Seconds is the length the media server names for a stream that does
	// not tell its own (made while it plays); 0 for everything else. Such a
	// stream cannot be searched: a seek asks for it again with "?start=ms".
	Seconds float64 `json:"-"`
	// listed is the 1-based place in the playlist that describes the folder,
	// 0 without one. Kept so the order can change without another scan.
	listed int
}

// StreamPart: a remote stream too long for one player load (an Audible book
// over ~26.5 h) is queued as consecutive parts. Positions and checkpoints
// stay absolute within the whole media.
type StreamPart struct {
	Offset   float64 // seconds into the media where this part starts
	Duration float64 // seconds this part covers
	Total    float64 // seconds of the whole media
}
type Folder struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Relative string `json:"relative"`
	// ModifiedAt is the latest file modification time observed by the scanner.
	// It is not a release date or the time an item was added to MuPiBox.
	ModifiedAt string  `json:"modified_at,omitempty"`
	Source     string  `json:"source,omitempty"`
	Kind       string  `json:"kind,omitempty"`
	Tracks     []Track `json:"tracks"`
	Cover      string  `json:"cover,omitempty"`
	CoverPath  string  `json:"-"`
	// EmbeddedCoverPath is the audio file whose embedded picture serves as
	// cover when the folder has no image file (Cover then is /api/cover/ID).
	EmbeddedCoverPath string `json:"-"`
	// order is the setting Tracks is sorted for (see ApplyTrackOrder).
	order TrackOrder
}
type SourceRoot struct {
	ID       string
	Root     string
	Provider string
	// Relative directories whose entire subtrees are skipped by the scanner.
	ExcludeDirs []string
}

// ScanProgress gives the counts already visited; the total is intentionally
// unknown until the directory walk has finished.
type ScanProgress struct {
	Directories int64 `json:"directories"`
	Files       int64 `json:"files"`
	AudioFiles  int64 `json:"audio_files"`
	// TagsQueued/TagsRead count files whose embedded tags were not cached
	// yet and had to be read (first scan or changed files).
	TagsQueued int64  `json:"tags_queued"`
	TagsRead   int64  `json:"tags_read"`
	Path       string `json:"path,omitempty"`
}

type Library struct {
	Root     string
	Roots    []string
	Folders  []Folder
	Metadata MetadataIndex `json:"-"`
}

func id(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

func Scan(root string) (*Library, error) {
	l, err := scanSource(SourceRoot{Root: root, Provider: "local"}, false, ScanOptions{})
	if err != nil {
		return nil, err
	}
	l.Root = l.Roots[0]
	l.rebuildMetadataIndex()
	return l, nil
}

// ScanWithSources preserves the historic local-library IDs while adding
// separately namespaced, already-mounted external media roots.
func ScanExternal(source SourceRoot) (*Library, error) {
	return ScanExternalWithProgress(source, nil)
}

// ScanExternalWithProgress walks once and emits throttled updates while
// examining the selected external source; no separate pre-count is required.
func ScanExternalWithProgress(source SourceRoot, report func(ScanProgress)) (*Library, error) {
	return scanSource(source, true, ScanOptions{Progress: report})
}

// ScanExternalWithOptions is ScanExternal with progress and partial results.
func ScanExternalWithOptions(source SourceRoot, opts ScanOptions) (*Library, error) {
	return scanSource(source, true, opts)
}

func ScanWithSources(localRoot string, sources []SourceRoot) (*Library, error) {
	base, err := Scan(localRoot)
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		next, scanErr := scanSource(source, true, ScanOptions{})
		if scanErr != nil {
			return nil, fmt.Errorf("scan media source %s: %w", source.ID, scanErr)
		}
		base.Roots = append(base.Roots, next.Roots...)
		base.Folders = append(base.Folders, next.Folders...)
	}
	SortFolders(base.Folders)
	base.rebuildMetadataIndex()
	return base, nil
}

// scanTagWorkers bounds the concurrent tag reads of one scan. Reading tags
// is latency bound on a NAS (open, read, close per file); a few parallel
// requests hide that latency without loading a Pi.
const scanTagWorkers = 4

// scanCacheSaveInterval persists newly read tags during a long first scan,
// so an interrupted NAS scan does not start again from zero. Each save
// rewrites the whole shard, so it is kept rare to spare the SD card.
const scanCacheSaveInterval = 5 * time.Minute

// scanPartialInterval paces Partial callbacks: often enough that NAS folders
// become usable while a long scan continues, rarely enough that rebuilding
// Home for each batch stays cheap on a Pi.
var scanPartialInterval = 3 * time.Second

// scanHousekeepingTick paces progress reports and the partial/cache checks.
var scanHousekeepingTick = 250 * time.Millisecond

// readScanTags reads one file's tags for a scan worker (replaceable in tests).
var readScanTags = func(shard *metadataShard, key, path, ext string, info fs.FileInfo) MediaMetadata {
	return shard.read(key, path, ext, info)
}

// ScanOptions configures optional scan callbacks. Both are called from one
// background goroutine, never concurrently with each other.
type ScanOptions struct {
	// Progress receives throttled counters.
	Progress func(ScanProgress)
	// Partial receives folders as soon as they are complete: the walk has
	// left them and all of their tags are read. The final result may still
	// reorder a folder by its playlist and adds playlist folders.
	Partial func(roots []string, folders []Folder)
	// Previous holds the currently published folders of this source by ID.
	// An unchanged folder keeps sharing their track slice, so a rescan does
	// not hold a second copy of 100k+ NAS tracks.
	Previous map[string]Folder
	// Context stops the walk early; nil never does.
	Context context.Context
	// Limits for media of unknown origin; zero means no limit. A walk that
	// reaches one ends there and sets Limited.
	MaxEntries, MaxAudioFiles, MaxDepth int
	Limited                             *bool
}

// scanFolder tracks one folder through the scan: filled by the walker
// while open, then finalized once its tag jobs are done.
type scanFolder struct {
	previous  map[string]Folder
	folder    *Folder
	dir       string
	jobs      []*tagJob
	pending   atomic.Int64
	finalized bool
}

type tagJob struct {
	state *scanFolder
	index int
	key   string // cache key: path relative to the scanned root
	path  string
	ext   string
	info  fs.FileInfo
	meta  MediaMetadata
}

// finalize applies the tags read by the workers, sorts and picks an
// embedded cover when the folder has no image file.
func (st *scanFolder) finalize() {
	f := st.folder
	for _, job := range st.jobs {
		applyTrackMetadata(&f.Tracks[job.index], job.meta)
	}
	st.jobs = nil
	f.order = currentTrackOrder()
	sortFolderTracks(f.Tracks, f.order)
	if previous, ok := st.previous[f.ID]; ok && sameTracks(previous.Tracks, f.Tracks) {
		f.Tracks = previous.Tracks
	} else {
		// Drop append's spare capacity: with 100k+ NAS tracks it is megabytes.
		f.Tracks = append(make([]Track, 0, len(f.Tracks)), f.Tracks...)
	}
	if f.CoverPath == "" {
		if path := firstEmbeddedPicture(f.Tracks); path != "" {
			f.EmbeddedCoverPath = path
			f.Cover = "/api/cover/" + f.ID
		}
	}
	if f.Cover == "" {
		f.Cover = DefaultCover
	}
	st.finalized = true
}

func firstEmbeddedPicture(tracks []Track) string {
	for _, track := range tracks {
		if track.Metadata.EmbeddedPicture {
			return track.Path
		}
	}
	return ""
}

// scanCounters are written by the walker/tag workers and read by the
// progress reporter, hence atomic.
type scanCounters struct {
	directories, files, audioFiles, tagsQueued, tagsRead atomic.Int64
	mu                                                   sync.Mutex
	path                                                 string
}

func (c *scanCounters) snapshot(root string) ScanProgress {
	c.mu.Lock()
	last := c.path
	c.mu.Unlock()
	progress := ScanProgress{
		Directories: c.directories.Load(), Files: c.files.Load(), AudioFiles: c.audioFiles.Load(),
		TagsQueued: c.tagsQueued.Load(), TagsRead: c.tagsRead.Load(),
	}
	if relative, err := filepath.Rel(root, last); err == nil {
		progress.Path = filepath.ToSlash(relative)
	}
	return progress
}

func withinDir(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

func scanSource(source SourceRoot, namespaced bool, opts ScanOptions) (*Library, error) {
	abs, err := filepath.Abs(source.Root)
	if err != nil {
		return nil, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("music path is not a directory")
	}
	provider := strings.TrimSpace(source.Provider)
	if provider == "" {
		provider = "local"
	}
	l := &Library{Roots: []string{abs}, Folders: []Folder{}}
	states := map[string]*scanFolder{}
	playlistPaths := []string{}
	playlistModifiedAt := map[string]string{}
	cache := currentMetadataCache()
	shard := cache.acquire(abs)
	defer cache.release(shard)
	seen := map[string]bool{} // cache keys of this walk
	// An excluded directory is pruned before WalkDir lists its contents.
	// Avoid walking huge photo trees over SMB just to discover no audio.
	deny := make(map[string]bool, len(source.ExcludeDirs))
	for _, relative := range source.ExcludeDirs {
		if relative == "" {
			deny[abs] = true
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(relative))
		if clean == "." || filepath.IsAbs(clean) || clean == ".." ||
			strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			continue
		}
		deny[filepath.Join(abs, clean)] = true
	}
	// Directory covers are picked from the names seen by the walk itself;
	// listing every folder a second time cost one extra SMB round trip each.
	covers := directoryCovers{}
	skipped := 0

	// WalkDir finishes a directory's whole subtree before its next sibling,
	// so a folder that is no ancestor of the current path is complete.
	var open []*scanFolder
	var readyMu sync.Mutex
	var walked []*scanFolder // complete in the walk, maybe awaiting tags
	closeFolder := func(st *scanFolder) {
		if coverPath := covers.path(st.dir); coverPath != "" {
			st.folder.Cover = "/api/cover/" + st.folder.ID
			st.folder.CoverPath = coverPath
		}
		readyMu.Lock()
		walked = append(walked, st)
		readyMu.Unlock()
	}
	closeFoldersOutside := func(current string) {
		kept := open[:0]
		for _, st := range open {
			if withinDir(current, st.dir) {
				kept = append(kept, st)
			} else {
				closeFolder(st)
			}
		}
		open = kept
	}

	counters := &scanCounters{path: abs}
	jobs := make(chan *tagJob, 64)
	var workers sync.WaitGroup
	for i := 0; i < scanTagWorkers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for job := range jobs {
				job.meta = readScanTags(shard, job.key, job.path, job.ext, job.info)
				counters.tagsRead.Add(1)
				job.state.pending.Add(-1)
			}
		}()
	}
	// emitPartial runs on the housekeeping goroutine only: it finalizes the
	// folders whose walk and tag reads are done and hands out copies.
	emitPartial := func() {
		readyMu.Lock()
		var ready []*scanFolder
		kept := walked[:0]
		for _, st := range walked {
			if st.pending.Load() == 0 {
				ready = append(ready, st)
			} else {
				kept = append(kept, st)
			}
		}
		walked = kept
		readyMu.Unlock()
		if len(ready) == 0 {
			return
		}
		batch := make([]Folder, 0, len(ready))
		for _, st := range ready {
			st.finalize()
			// The scan never writes into a finalized folder's tracks again (a
			// playlist order replaces the slice), so readers can share them.
			batch = append(batch, *st.folder)
		}
		opts.Partial([]string{abs}, batch)
	}
	stopHousekeeping := make(chan struct{})
	housekeepingDone := make(chan struct{})
	go func() {
		defer close(housekeepingDone)
		progressTicker := time.NewTicker(scanHousekeepingTick)
		defer progressTicker.Stop()
		lastSave, lastPartial := time.Now(), time.Now()
		for {
			select {
			case <-stopHousekeeping:
				return
			case <-progressTicker.C:
				if opts.Progress != nil {
					opts.Progress(counters.snapshot(abs))
				}
				if opts.Partial != nil && time.Since(lastPartial) >= scanPartialInterval {
					emitPartial()
					lastPartial = time.Now()
				}
				if time.Since(lastSave) >= scanCacheSaveInterval {
					_ = shard.Save()
					lastSave = time.Now()
				}
			}
		}
	}()

	entries, limited := 0, false
	err = filepath.WalkDir(abs, func(filePath string, d fs.DirEntry, walkErr error) error {
		if opts.Context != nil && opts.Context.Err() != nil {
			return opts.Context.Err()
		}
		if entries++; opts.MaxEntries > 0 && entries > opts.MaxEntries ||
			opts.MaxAudioFiles > 0 && counters.audioFiles.Load() >= int64(opts.MaxAudioFiles) {
			limited = true
			return filepath.SkipAll
		}
		if walkErr != nil {
			// One unreadable folder or vanished file on a NAS must not discard
			// the whole source (and every tag read so far) with it.
			if !namespaced || filePath == abs || d == nil {
				return walkErr
			}
			skipped++
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			counters.directories.Add(1)
			closeFoldersOutside(filePath)
		} else {
			counters.files.Add(1)
			closeFoldersOutside(filepath.Dir(filePath))
		}
		counters.mu.Lock()
		counters.path = filePath
		counters.mu.Unlock()
		if !d.IsDir() && isNoMediaMarker(d.Name()) && filepath.Dir(filePath) != abs {
			// Skips the rest of this directory, subdirectories included.
			// Dot names sort first, so little of it was visited before.
			return filepath.SkipDir
		}
		if d.IsDir() && deny[filePath] {
			return filepath.SkipDir
		}
		if opts.MaxDepth > 0 && d.IsDir() && filePath != abs &&
			strings.Count(strings.TrimPrefix(filePath, abs), string(filepath.Separator)) > opts.MaxDepth {
			limited = true
			return filepath.SkipDir
		}
		if filePath != abs && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && filePath != abs && isStorageSystemDirectory(d.Name()) {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		// Skip irrelevant file extensions before the extra SMB stat request.
		ext := strings.ToLower(filepath.Ext(filePath))
		if isDirectoryCoverExtension(ext) {
			covers.add(filepath.Dir(filePath), d.Name())
			return nil
		}
		if !isPlaylistExtension(ext) && !isAudioExtension(ext) {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			if namespaced {
				skipped++
				return nil
			}
			return infoErr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if isPlaylistExtension(ext) {
			playlistPaths = append(playlistPaths, filePath)
			playlistModifiedAt[filePath] = info.ModTime().UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
			return nil
		}
		dir := filepath.Dir(filePath)
		rel, _ := filepath.Rel(abs, dir)
		rel = filepath.ToSlash(rel)
		folderKey := rel
		trackRel, _ := filepath.Rel(abs, filePath)
		trackKey := filepath.ToSlash(trackRel)
		if namespaced {
			folderKey = source.ID + "\x00" + rel
			trackKey = source.ID + "\x00" + trackKey
		}
		st := states[rel]
		if st == nil {
			st = &scanFolder{previous: opts.Previous, dir: dir, folder: &Folder{ID: id(folderKey), Name: filepath.Base(dir), Relative: rel, Source: source.ID, Tracks: []Track{}}}
			states[rel] = st
			open = append(open, st)
		}
		f := st.folder
		if modified := info.ModTime().UTC().Format("2006-01-02T15:04:05.000000000Z07:00"); modified > f.ModifiedAt {
			f.ModifiedAt = modified
		}
		seen[trackRel] = true
		counters.audioFiles.Add(1)
		track := Track{ID: id(trackKey), IndexedRevision: id(fmt.Sprintf("%s\x00%d\x00%d", trackKey, info.Size(), info.ModTime().UnixNano())), Title: strings.TrimSuffix(d.Name(), filepath.Ext(filePath)), Provider: provider, AccountID: source.ID, ResumePolicy: "position", Path: filePath}
		if meta, ok := shard.cached(trackRel, info); ok {
			applyTrackMetadata(&track, meta)
		} else {
			job := &tagJob{state: st, index: len(f.Tracks), key: trackRel, path: filePath, ext: ext, info: info}
			st.jobs = append(st.jobs, job)
			st.pending.Add(1)
			counters.tagsQueued.Add(1)
			jobs <- job
		}
		f.Tracks = append(f.Tracks, track)
		return nil
	})
	close(jobs)
	workers.Wait()
	close(stopHousekeeping)
	<-housekeepingDone
	for _, st := range open {
		closeFolder(st)
	}
	open = nil
	for _, st := range states {
		if !st.finalized {
			st.finalize()
		}
	}
	if opts.Progress != nil {
		opts.Progress(counters.snapshot(abs))
	}
	if err != nil {
		return nil, err // release keeps the tags already read for the next attempt
	}
	if opts.Limited != nil {
		*opts.Limited = limited
	}
	if limited {
		log.Printf("library: %s: stopped at the size limit", source.ID)
	} else if skipped > 0 {
		log.Printf("library: %s: skipped %d unreadable entries", source.ID, skipped)
	} else {
		// Only a complete walk proves that unseen cache entries are gone.
		shard.forgetMissing(seen)
	}
	// The source root was canonicalized once, WalkDir never descends
	// through symlinks and symlink entries are skipped above. These
	// paths are already canonical; resolving each audio file again
	// incurred costly extra SMB round-trips on large NAS libraries.
	knownTracks := map[string]Track{}
	for _, st := range states {
		for _, track := range st.folder.Tracks {
			knownTracks[track.Path] = track
		}
	}

	// Playlists are parsed only after all local tracks are indexed, so entries
	// can reference files in any sibling/parent directory while still being
	// constrained to this media root and to known audio files.
	sort.SliceStable(playlistPaths, func(i, j int) bool { return naturalLess(playlistPaths[i], playlistPaths[j]) })
	playlistFolders := []Folder{}
	orderedDirs := map[string]bool{}
	for _, playlistPath := range playlistPaths {
		tracks := parseLocalPlaylist(playlistPath, abs, knownTracks)
		if len(tracks) == 0 {
			continue
		}
		dirRel, _ := filepath.Rel(abs, filepath.Dir(playlistPath))
		dirRel = filepath.ToSlash(dirRel)
		if st := states[dirRel]; st != nil && playlistStaysInDir(tracks, filepath.Dir(playlistPath)) {
			f := st.folder
			// A playlist that only lists files of its own folder (as written by
			// Mp3tag, Winamp or CD rippers) describes that folder's order; it is
			// not a second album next to the folder. The first one wins.
			if !orderedDirs[dirRel] {
				f.Tracks = applyPlaylistOrder(f.Tracks, tracks, f.order)
				orderedDirs[dirRel] = true
			}
			continue
		}
		rel, _ := filepath.Rel(abs, playlistPath)
		rel = filepath.ToSlash(rel)
		playlistKey := rel
		if namespaced {
			playlistKey = source.ID + "\x00playlist\x00" + rel
		}
		playlistID := id("playlist\x00" + playlistKey)
		cover := DefaultCover
		coverPath := covers.path(filepath.Dir(playlistPath))
		if coverPath == "" && len(tracks) > 0 {
			coverPath = covers.path(filepath.Dir(tracks[0].Path))
		}
		embedded := ""
		if coverPath == "" {
			embedded = firstEmbeddedPicture(tracks)
		}
		if coverPath != "" || embedded != "" {
			cover = "/api/cover/" + playlistID
		}
		playlistFolders = append(playlistFolders, Folder{
			ID: playlistID, Name: strings.TrimSuffix(filepath.Base(playlistPath), filepath.Ext(playlistPath)),
			Relative: rel, Source: source.ID, Kind: "playlist", Tracks: tracks, Cover: cover, CoverPath: coverPath,
			ModifiedAt:        playlistModifiedAt[playlistPath],
			EmbeddedCoverPath: embedded,
		})
	}

	for _, st := range states {
		l.Folders = append(l.Folders, *st.folder)
	}
	l.Folders = append(l.Folders, playlistFolders...)
	sort.Slice(l.Folders, func(i, j int) bool { return naturalLess(l.Folders[i].Relative, l.Folders[j].Relative) })
	return l, nil
}

// SortFolders orders folders like a full scan: by source, then naturally by
// relative path.
func SortFolders(folders []Folder) {
	sort.SliceStable(folders, func(i, j int) bool {
		if folders[i].Source != folders[j].Source {
			return naturalLess(folders[i].Source, folders[j].Source)
		}
		return naturalLess(folders[i].Relative, folders[j].Relative)
	})
}

func applyTrackMetadata(track *Track, meta MediaMetadata) {
	track.Metadata = meta
	if title := strings.TrimSpace(meta.Title); title != "" {
		track.Title = title
	}
}

// storageSystemDirectories are recycle bins, snapshots and thumbnail caches
// that NAS systems and Windows create inside shares. They never hold media
// for the box (a recycle bin holds deleted files), and Synology's @eaDir
// exists in every folder, doubling the directories a scan has to list.
var storageSystemDirectories = map[string]bool{
	"@eadir": true, "@recycle": true, "#recycle": true, "#snapshot": true,
	"@recently-snapshot": true, "@__thumb": true, "@sharebin": true, "@tmp": true,
	"$recycle.bin": true, "system volume information": true, "lost+found": true,
}

func isStorageSystemDirectory(name string) bool {
	return storageSystemDirectories[strings.ToLower(name)]
}

// IsStorageSystemDirectory lets other folder scanners (the photo gallery)
// skip the same recycle bins, snapshots and thumbnail caches.
func IsStorageSystemDirectory(name string) bool { return isStorageSystemDirectory(name) }

// IsNoMediaMarker reports whether name excludes its directory tree.
func IsNoMediaMarker(name string) bool { return isNoMediaMarker(name) }

// isNoMediaMarker reports marker files that exclude their directory tree:
// ".nomedia" (the Android convention, usable for any folder) and ".immich",
// which Immich writes into each of its storage folders (thumbnails, encoded
// videos, uploads: often tens of thousands of hashed subdirectories).
func isNoMediaMarker(name string) bool {
	name = strings.ToLower(name)
	return name == ".nomedia" || name == ".immich"
}

func isAudioExtension(ext string) bool {
	return strings.Contains("|.mp3|.flac|.ogg|.opus|.wav|.m4a|.m4b|.aac|", "|"+ext+"|")
}

func isDirectoryCoverExtension(ext string) bool {
	return ext == ".jpg" || ext == ".jpeg" || ext == ".png"
}

var preferredDirectoryCovers = []string{"cover.jpg", "cover.jpeg", "cover.png", "folder.jpg", "folder.jpeg", "folder.png"}

// directoryCover incrementally picks a folder image: a preferred name wins,
// otherwise the naturally first image.
type directoryCover struct {
	preferred string
	rank      int
	first     string
}

func (c *directoryCover) add(name string) {
	lower := strings.ToLower(name)
	for rank, candidate := range preferredDirectoryCovers {
		if lower == candidate {
			if c.preferred == "" || rank <= c.rank {
				c.preferred, c.rank = name, rank
			}
			break
		}
	}
	if c.first == "" || naturalLess(name, c.first) {
		c.first = name
	}
}

func (c *directoryCover) name() string {
	if c.preferred != "" {
		return c.preferred
	}
	return c.first
}

type directoryCovers map[string]*directoryCover

func (m directoryCovers) add(dir, name string) {
	c := m[dir]
	if c == nil {
		c = &directoryCover{}
		m[dir] = c
	}
	c.add(name)
}

func (m directoryCovers) path(dir string) string {
	if c := m[filepath.Clean(dir)]; c != nil && c.name() != "" {
		return filepath.Join(dir, c.name())
	}
	return ""
}

func FindDirectoryCover(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var cover directoryCover
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if isDirectoryCoverExtension(strings.ToLower(filepath.Ext(entry.Name()))) {
			cover.add(entry.Name())
		}
	}
	if name := cover.name(); name != "" {
		return filepath.Join(dir, name)
	}
	return ""
}

func (l *Library) Folder(id string) (Folder, bool) {
	for _, f := range l.Folders {
		if f.ID == id {
			return f, true
		}
	}
	if l.Metadata.Playable != nil {
		if f, ok := l.Metadata.Playable[id]; ok {
			return f, true
		}
	}
	return Folder{}, false
}

// Resolve again at use time: a symlink introduced after scanning cannot escape
// any configured local/NAS media root.
func (l *Library) Validate(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("invalid media path")
	}
	roots := l.Roots
	if len(roots) == 0 && l.Root != "" {
		roots = []string{l.Root}
	}
	for _, base := range roots {
		rel, err := filepath.Rel(base, path)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			continue
		}
		root, err := os.OpenRoot(base)
		if err != nil {
			continue
		}
		info, err := root.Stat(rel)
		root.Close()
		if err == nil && info.Mode().IsRegular() {
			return nil
		}
	}
	return fmt.Errorf("media outside configured music directories or not a regular file")
}

// NaturalLess compares names case-insensitively and treats digit runs as
// numbers (so "Folge 2" comes before "Folge 10").
func NaturalLess(a, b string) bool { return naturalLess(a, b) }

func naturalLess(a, b string) bool {
	aa, bb := strings.ToLower(a), strings.ToLower(b)
	for i, j := 0, 0; i < len(aa) && j < len(bb); {
		if aa[i] >= '0' && aa[i] <= '9' && bb[j] >= '0' && bb[j] <= '9' {
			x, y := i, j
			for i < len(aa) && aa[i] >= '0' && aa[i] <= '9' {
				i++
			}
			for j < len(bb) && bb[j] >= '0' && bb[j] <= '9' {
				j++
			}
			an, bn := strings.TrimLeft(aa[x:i], "0"), strings.TrimLeft(bb[y:j], "0")
			if len(an) != len(bn) {
				return len(an) < len(bn)
			}
			if an != bn {
				return an < bn
			}
		} else {
			if aa[i] != bb[j] {
				return aa[i] < bb[j]
			}
			i++
			j++
		}
	}
	if len(aa) != len(bb) {
		return len(aa) < len(bb)
	}
	return a < b
}
