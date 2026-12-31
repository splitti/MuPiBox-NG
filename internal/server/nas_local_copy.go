package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"

	"mupibox/internal/connectivity"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

const (
	nasLocalCopyManifestName = ".mupibox-nas-copy.json"
	nasLocalSyncInterval     = 30 * time.Minute
	nasLocalMinimumFreePct   = 5.0
)

type NASLocalCopyManifest struct {
	MountID    string `json:"mount_id"`
	SourcePath string `json:"source_path"`
	Target     string `json:"target"`
	Mode       string `json:"mode"`
	LastCopy   string `json:"last_copy"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	SourceName string `json:"source_name,omitempty"`
}

type NASLocalCopyStatus struct {
	Path        string `json:"path"`
	Mode        string `json:"mode,omitempty"`
	State       string `json:"state"`
	Progress    int    `json:"progress,omitempty"`
	CopiedBytes int64  `json:"copied_bytes,omitempty"`
	TotalBytes  int64  `json:"total_bytes,omitempty"`
	CopiedFiles int    `json:"copied_files,omitempty"`
	TotalFiles  int    `json:"total_files,omitempty"`
	LocalBytes  int64  `json:"local_bytes,omitempty"`
	LastCopy    string `json:"last_copy,omitempty"`
	Target      string `json:"target,omitempty"`
	Error       string `json:"error,omitempty"`
	Code        string `json:"code,omitempty"`
}

type NASLocalCopySummary struct {
	Selected   int                  `json:"selected"`
	State      string               `json:"state"`
	LocalBytes int64                `json:"local_bytes"`
	LastCopy   string               `json:"last_copy,omitempty"`
	Error      string               `json:"error,omitempty"`
	Copies     []NASLocalCopyStatus `json:"copies,omitempty"`
}

type nasLocalCopyTask struct {
	Source                           string
	Target                           string
	SourceRoot, TargetRoot, Relative string
	Size                             int64
	Mod                              time.Time
}

var (
	nasLocalCopyMounted    = connectivity.NASMounted
	nasLocalCopySourcePath = nasPathWithinMount
)

func nasLocalCopyJobKey(id, relative string) string {
	return id + "\x00" + relative
}

func sanitizeNASLocalName(value, fallback string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	lastUnderscore := false
	for _, r := range value {
		ok := unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' || r == '.'
		if !ok {
			if !lastUnderscore {
				b.WriteRune('_')
				lastUnderscore = true
			}
			continue
		}
		b.WriteRune(r)
		lastUnderscore = false
	}
	value = strings.Trim(b.String(), " .")
	if value == "" {
		value = fallback
	}
	runes := []rune(value)
	if len(runes) > 80 {
		value = string(runes[:80])
	}
	return value
}

func nasLocalCopyByPath(mount store.NASMount, relative string) (store.NASLocalCopy, bool) {
	for _, copy := range mount.LocalCopies {
		if copy.Path == relative {
			return copy, true
		}
	}
	return store.NASLocalCopy{}, false
}

func nasLocalCopyCoverage(mount store.NASMount, relative string) (copy store.NASLocalCopy, exact, inherited bool) {
	if direct, ok := nasLocalCopyByPath(mount, relative); ok {
		return direct, true, false
	}
	bestLen := -1
	for _, candidate := range mount.LocalCopies {
		if candidate.Path == "" || strings.HasPrefix(relative, candidate.Path+"/") {
			if len(candidate.Path) > bestLen {
				bestLen = len(candidate.Path)
				copy = candidate
				inherited = true
			}
		}
	}
	return copy, false, inherited
}

func (a *API) nasLocalImportsDir() string {
	return filepath.Join(filepath.Clean(a.MusicDir), "NAS")
}

func (a *API) nasLocalCopyTargetDir(copy store.NASLocalCopy) (string, error) {
	root := filepath.Clean(a.MusicDir)
	if root == "." || root == "" {
		return "", errors.New("local music root unavailable")
	}
	if !store.ValidNASLocalCopyTarget(copy.Target) {
		return "", errors.New("invalid NAS import target")
	}
	return filepath.Join(root, filepath.FromSlash(copy.Target)), nil
}

// Use a fixed directory handle and reject symlinks in every child component.
// The configured music root itself may be a deliberately mounted filesystem.
func nasOpenDir(parent *os.Root, relative string, create bool) (*os.Root, error) {
	if relative == "." {
		return parent.OpenRoot(".")
	}
	if !fs.ValidPath(filepath.ToSlash(relative)) {
		return nil, errors.New("unsafe NAS directory")
	}
	current, err := parent.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(filepath.ToSlash(relative), "/") {
		if create {
			if e := current.Mkdir(part, 0755); e != nil && !os.IsExist(e) {
				current.Close()
				return nil, e
			}
		}
		before, e := current.Lstat(part)
		if e != nil {
			current.Close()
			return nil, e
		}
		if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
			current.Close()
			return nil, errors.New("symlink or non-directory in NAS copy path")
		}
		next, e := current.OpenRoot(part)
		current.Close()
		if e != nil {
			return nil, e
		}
		after, e := next.Stat(".")
		if e != nil || !os.SameFile(before, after) {
			next.Close()
			return nil, errors.New("NAS copy directory changed")
		}
		current = next
	}
	return current, nil
}
func (a *API) nasOpenTarget(copy store.NASLocalCopy, create bool) (*os.Root, error) {
	if _, err := a.nasLocalCopyTargetDir(copy); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(a.MusicDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return nasOpenDir(root, filepath.FromSlash(copy.Target), create)
}
func readNASLocalCopyManifest(dir *os.Root, copy store.NASLocalCopy) (NASLocalCopyManifest, bool) {
	var manifest NASLocalCopyManifest
	before, err := dir.Lstat(nasLocalCopyManifestName)
	if err != nil || !before.Mode().IsRegular() || before.Size() > 1<<20 {
		return manifest, false
	}
	f, err := dir.Open(nasLocalCopyManifestName)
	if err != nil {
		return manifest, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) {
		return manifest, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &manifest) != nil || manifest.Target != copy.Target || manifest.SourcePath != copy.Path {
		return NASLocalCopyManifest{}, false
	}
	return manifest, true
}
func (a *API) loadNASLocalCopyManifest(copy store.NASLocalCopy) (NASLocalCopyManifest, bool) {
	dir, err := a.nasOpenTarget(copy, false)
	if err != nil {
		return NASLocalCopyManifest{}, false
	}
	defer dir.Close()
	return readNASLocalCopyManifest(dir, copy)
}
func nasTempName(prefix string) (string, error) {
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(random[:]), nil
}
func writeNASLocalCopyManifest(dir *os.Root, manifest NASLocalCopyManifest) error {
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	tmp, err := nasTempName(".manifest-")
	if err != nil {
		return err
	}
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	if _, err = f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return dir.Rename(tmp, nasLocalCopyManifestName)
}

func (a *API) defaultNASLocalCopyTarget(mount store.NASMount, relative string) string {
	name := sanitizeNASLocalName(mount.Name, mount.ID)
	base := filepath.ToSlash(filepath.Join("NAS", name))
	if relative == "" {
		return base
	}
	return filepath.ToSlash(filepath.Join(base, filepath.FromSlash(relative)))
}

func (a *API) uniqueNASLocalCopyTarget(mount store.NASMount, relative string) string {
	candidate := a.defaultNASLocalCopyTarget(mount, relative)
	probe := store.NASLocalCopy{Path: relative, Mode: "once", Target: candidate}
	target, err := a.nasLocalCopyTargetDir(probe)
	if err == nil {
		if _, statErr := os.Stat(target); os.IsNotExist(statErr) {
			return candidate
		}
		if manifest, ok := a.loadNASLocalCopyManifest(probe); ok && manifest.MountID == mount.ID {
			return candidate
		}
	}
	suffix := mount.ID
	if len(suffix) > 6 {
		suffix = suffix[len(suffix)-6:]
	}
	name := sanitizeNASLocalName(mount.Name, mount.ID) + " [" + suffix + "]"
	base := filepath.ToSlash(filepath.Join("NAS", name))
	if relative == "" {
		return base
	}
	return filepath.ToSlash(filepath.Join(base, filepath.FromSlash(relative)))
}

func collectNASLocalCopyTasks(ctx context.Context, source, target string) ([]nasLocalCopyTask, int, int64, error) {
	src, err := os.OpenRoot(source)
	if err != nil {
		return nil, 0, 0, err
	}
	defer src.Close()
	dst, err := os.OpenRoot(target)
	if err != nil {
		return nil, 0, 0, err
	}
	defer dst.Close()
	return collectNASLocalCopyTasksAt(ctx, src, dst, source, target)
}
func collectNASLocalCopyTasksAt(ctx context.Context, src, dst *os.Root, source, target string) ([]nasLocalCopyTask, int, int64, error) {
	return scanNASLocalCopy(ctx, src, dst, source, target, nil)
}

// scanNASLocalCopy fails unless it read the whole folder. seen, if set,
// receives every file of the NAS.
func scanNASLocalCopy(ctx context.Context, src, dst *os.Root, source, target string, seen nasCopiedFiles) ([]nasLocalCopyTask, int, int64, error) {
	tasks := []nasLocalCopyTask{}
	totalFiles := 0
	var totalBytes int64
	err := fs.WalkDir(src.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if path != "." && strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Localize(path)
		if err != nil {
			return err
		}
		totalFiles++
		totalBytes += info.Size()
		if seen != nil {
			seen[path] = nasCopiedFile{Size: info.Size(), Mod: info.ModTime().UnixNano()}
		}
		if parent, e := nasOpenDir(dst, filepath.Dir(rel), false); e == nil {
			existing, statErr := parent.Lstat(filepath.Base(rel))
			parent.Close()
			if statErr == nil && existing.Mode().IsRegular() && existing.Size() == info.Size() && existing.ModTime().Equal(info.ModTime()) {
				return nil
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		tasks = append(tasks, nasLocalCopyTask{Source: filepath.Join(source, rel), Target: filepath.Join(target, rel), SourceRoot: source, TargetRoot: target, Relative: rel, Size: info.Size(), Mod: info.ModTime()})
		return nil
	})
	return tasks, totalFiles, totalBytes, err
}

func nasLocalFilesystemSpace(path string) (total, free uint64, err error) {
	if err = os.MkdirAll(path, 0755); err != nil {
		return 0, 0, err
	}
	var stat syscall.Statfs_t
	if err = syscall.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	return stat.Blocks * uint64(stat.Bsize), stat.Bavail * uint64(stat.Bsize), nil
}

func ensureNASLocalCapacity(path string, required int64) error {
	total, free, err := nasLocalFilesystemSpace(path)
	if err != nil {
		return err
	}
	if total == 0 {
		return errors.New("storage size unavailable")
	}
	minFree := uint64(float64(total) * nasLocalMinimumFreePct / 100)
	if free <= minFree {
		return errors.New("NAS copy paused: less than 5% free storage")
	}
	if required > 0 && uint64(required) > free-minFree {
		return errors.New("NAS copy does not fit while preserving 5% free storage")
	}
	return nil
}

func copyNASLocalFile(ctx context.Context, task nasLocalCopyTask) error {
	src, err := os.OpenRoot(task.SourceRoot)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenRoot(task.TargetRoot)
	if err != nil {
		return err
	}
	defer dst.Close()
	return copyNASLocalFileAt(ctx, src, dst, task)
}

type nasContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r nasContextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}
func copyNASLocalFileAt(ctx context.Context, srcRoot, dstRoot *os.Root, task nasLocalCopyTask) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if task.Relative == "" || task.Relative == "." || !fs.ValidPath(filepath.ToSlash(task.Relative)) {
		return errors.New("invalid copy file path")
	}
	parent, name := filepath.Dir(task.Relative), filepath.Base(task.Relative)
	src, err := nasOpenDir(srcRoot, parent, false)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := nasOpenDir(dstRoot, parent, true)
	if err != nil {
		return err
	}
	defer dst.Close()
	before, err := src.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() != task.Size || !before.ModTime().Equal(task.Mod) {
		return errors.New("NAS source changed")
	}
	in, err := src.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	actual, err := in.Stat()
	if err != nil || !os.SameFile(before, actual) || !actual.Mode().IsRegular() {
		return errors.New("NAS source replaced")
	}
	if old, e := dst.Lstat(name); e == nil && !old.Mode().IsRegular() {
		return errors.New("unsafe NAS copy destination")
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	temp, err := nasTempName(".copy-part-")
	if err != nil {
		return err
	}
	out, err := dst.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer dst.Remove(temp)
	defer out.Close()
	n, err := io.Copy(out, io.LimitReader(nasContextReader{ctx, in}, task.Size+1))
	if err != nil {
		return err
	}
	if n != task.Size {
		return errors.New("NAS source size changed")
	}
	if actual, err = in.Stat(); err != nil || actual.Size() != task.Size || !actual.ModTime().Equal(task.Mod) {
		return errors.New("NAS source changed during copy")
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if err = dst.Chtimes(temp, task.Mod, task.Mod); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return dst.Rename(temp, name)
}

func (a *API) setNASLocalCopyJob(id, relative string, status NASLocalCopyStatus) {
	status.Path = relative
	if status.TotalBytes > 0 {
		status.Progress = int(status.CopiedBytes * 100 / status.TotalBytes)
		if status.Progress > 100 {
			status.Progress = 100
		}
	}
	a.nasLocalCopyMu.Lock()
	if a.nasLocalCopyJobs == nil {
		a.nasLocalCopyJobs = map[string]NASLocalCopyStatus{}
	}
	a.nasLocalCopyJobs[nasLocalCopyJobKey(id, relative)] = status
	a.nasLocalCopyMu.Unlock()
}

func (a *API) nasLocalCopyJob(id, relative string) (NASLocalCopyStatus, bool) {
	a.nasLocalCopyMu.Lock()
	defer a.nasLocalCopyMu.Unlock()
	status, ok := a.nasLocalCopyJobs[nasLocalCopyJobKey(id, relative)]
	return status, ok
}

func (a *API) cancelNASLocalCopyJob(id, relative string) {
	key := nasLocalCopyJobKey(id, relative)
	a.nasLocalCopyMu.Lock()
	cancel := a.nasLocalCopyCancels[key]
	delete(a.nasLocalCopyCancels, key)
	delete(a.nasLocalCopyJobs, key)
	delete(a.nasLocalCopyLastScheduled, key)
	a.nasLocalCopyMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *API) cancelAllNASLocalCopyJobs(id string) {
	a.nasLocalCopyMu.Lock()
	keys := make([]string, 0)
	cancels := make([]context.CancelFunc, 0)
	prefix := id + "\x00"
	for key, cancel := range a.nasLocalCopyCancels {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
			if cancel != nil {
				cancels = append(cancels, cancel)
			}
		}
	}
	for _, key := range keys {
		delete(a.nasLocalCopyCancels, key)
		delete(a.nasLocalCopyJobs, key)
		delete(a.nasLocalCopyLastScheduled, key)
	}
	a.nasLocalCopyMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (a *API) nasLocalCopyStatus(mount store.NASMount, copy store.NASLocalCopy) NASLocalCopyStatus {
	if status, ok := a.nasLocalCopyJob(mount.ID, copy.Path); ok &&
		(status.State == "queued" || status.State == "scanning" || status.State == "copying" || status.State == "error") {
		status.Mode = copy.ModeName()
		status.Target = copy.Target
		if manifest, exists := a.loadNASLocalCopyManifest(copy); exists {
			status.LocalBytes = manifest.Bytes
			status.LastCopy = manifest.LastCopy
		}
		return status
	}
	if manifest, ok := a.loadNASLocalCopyManifest(copy); ok {
		return NASLocalCopyStatus{
			Path: copy.Path, Mode: copy.ModeName(), State: "copied", Progress: 100,
			LocalBytes: manifest.Bytes, TotalFiles: manifest.Files,
			LastCopy: manifest.LastCopy, Target: copy.Target,
		}
	}
	return NASLocalCopyStatus{Path: copy.Path, Mode: copy.ModeName(), State: "waiting", Target: copy.Target}
}

func (a *API) nasLocalCopySummary(mount store.NASMount) NASLocalCopySummary {
	summary := NASLocalCopySummary{Selected: len(mount.LocalCopies), State: "off", Copies: []NASLocalCopyStatus{}}
	if len(mount.LocalCopies) == 0 {
		return summary
	}
	summary.State = "waiting"
	for _, copy := range mount.LocalCopies {
		status := a.nasLocalCopyStatus(mount, copy)
		summary.Copies = append(summary.Copies, status)
		summary.LocalBytes += status.LocalBytes
		if status.LastCopy > summary.LastCopy {
			summary.LastCopy = status.LastCopy
		}
		switch status.State {
		case "copying", "scanning", "queued":
			summary.State = status.State
		case "error":
			if summary.State != "copying" && summary.State != "scanning" && summary.State != "queued" {
				summary.State = "error"
			}
			if summary.Error == "" {
				summary.Error = status.Error
			}
		case "copied":
			if summary.State == "waiting" {
				summary.State = "copied"
			}
		}
	}
	return summary
}

// performNASLocalCopy runs one copy. confirmed: a person started it, so mirror
// mode may also remove a large part of the files.
func (a *API) performNASLocalCopy(ctx context.Context, mount store.NASMount, copy store.NASLocalCopy, confirmed bool) (manifest NASLocalCopyManifest, err error) {
	if mounted, _ := nasLocalCopyMounted(mount.ID); !mounted {
		return manifest, errors.New("NAS share is not mounted")
	}
	source, err := nasLocalCopySourcePath(mount.ID, copy.Path)
	if err != nil {
		return manifest, err
	}
	target, err := a.nasLocalCopyTargetDir(copy)
	if err != nil {
		return manifest, err
	}
	srcRoot, err := os.OpenRoot(source)
	if err != nil {
		return manifest, err
	}
	defer srcRoot.Close()
	dstRoot, err := a.nasOpenTarget(copy, true)
	if err != nil {
		return manifest, err
	}
	defer dstRoot.Close()
	a.setNASLocalCopyJob(mount.ID, copy.Path, NASLocalCopyStatus{
		Path: copy.Path, Mode: copy.ModeName(), State: "scanning", Target: copy.Target,
	})
	seen := nasCopiedFiles{}
	tasks, totalFiles, sourceBytes, err := scanNASLocalCopy(ctx, srcRoot, dstRoot, source, target, seen)
	if err != nil {
		return manifest, err
	}
	// Without a usable list nothing counts as copied by the box: it starts
	// again with the files that are on the NAS now.
	copied, listErr := readNASCopiedFiles(dstRoot)
	if listErr != nil {
		log.Printf("NAS copy: %v; starting a new list", listErr)
	}
	obsolete := obsoleteNASFiles(dstRoot, copied, seen)
	var paused error
	if copy.Mirror && len(obsolete) > 0 {
		if err = a.nasSourceStillThere(mount.ID, source, srcRoot); err != nil {
			return manifest, err
		}
		var renamed []string
		if tasks, renamed, err = mirrorNASRenames(dstRoot, tasks, obsolete); err != nil {
			return manifest, err
		}
		removeEmptyNASDirs(dstRoot, renamed)
		if totalFiles == 0 {
			paused = errNASMirrorEmpty
		} else if !confirmed && len(obsolete) >= nasMirrorManyFiles && len(obsolete) > len(copied)/2 {
			paused = errNASMirrorMany
		}
	}
	var required int64
	for _, task := range tasks {
		required += task.Size
	}
	a.nasTrashMu.Lock()
	err = a.makeRoomFromNASTrash(required)
	a.nasTrashMu.Unlock()
	if err != nil {
		return manifest, err
	}
	status := NASLocalCopyStatus{
		Path: copy.Path, Mode: copy.ModeName(), State: "copying", Target: copy.Target,
		TotalBytes: required, TotalFiles: len(tasks),
	}
	a.setNASLocalCopyJob(mount.ID, copy.Path, status)
	for _, task := range tasks {
		if err = ensureNASLocalCapacity(a.MusicDir, task.Size); err != nil {
			return manifest, err
		}
		if err = copyNASLocalFileAt(ctx, srcRoot, dstRoot, task); err != nil {
			return manifest, err
		}
		status.CopiedBytes += task.Size
		status.CopiedFiles++
		a.setNASLocalCopyJob(mount.ID, copy.Path, status)
	}
	if copy.Mirror && paused == nil && len(obsolete) > 0 {
		// Copying may have taken long. Ask again before removing anything.
		if err = a.nasSourceStillThere(mount.ID, source, srcRoot); err != nil {
			return manifest, err
		}
		if err = ctx.Err(); err != nil {
			return manifest, err
		}
		a.nasTrashMu.Lock()
		err = a.trashNASFiles(dstRoot, mount, copy, obsolete)
		a.nasTrashMu.Unlock()
		if err != nil {
			return manifest, err
		}
	} else {
		// Kept, but still known as copied: mirror mode may remove them later.
		for name, file := range obsolete {
			seen[name] = file
		}
	}
	if listErr != nil || !sameNASCopiedFiles(copied, seen) {
		if err = writeNASCopiedFiles(dstRoot, seen); err != nil {
			return manifest, err
		}
	}
	manifest = NASLocalCopyManifest{
		MountID: mount.ID, SourcePath: copy.Path, Target: copy.Target, Mode: copy.ModeName(),
		LastCopy: time.Now().UTC().Format(time.RFC3339), Files: totalFiles, Bytes: sourceBytes, SourceName: mount.Name,
	}
	if err = writeNASLocalCopyManifest(dstRoot, manifest); err != nil {
		return manifest, err
	}
	if paused != nil {
		return manifest, paused
	}
	a.setNASLocalCopyJob(mount.ID, copy.Path, NASLocalCopyStatus{
		Path: copy.Path, Mode: copy.ModeName(), State: "copied", Progress: 100,
		LocalBytes: sourceBytes, TotalFiles: totalFiles, LastCopy: manifest.LastCopy, Target: copy.Target,
	})
	return manifest, nil
}

// nasSourceStillThere makes sure that the folder read is still the share. A
// lost connection must not look like deleted files.
func (a *API) nasSourceStillThere(id, source string, opened *os.Root) error {
	mounted, err := nasLocalCopyMounted(id)
	if err != nil {
		return err
	}
	if !mounted {
		return errors.New("NAS share is not mounted")
	}
	before, err := opened.Stat(".")
	if err != nil {
		return err
	}
	now, err := os.Stat(source)
	if err != nil {
		return err
	}
	// Inode numbers of network shares are not reliable, the device is.
	then, thenOK := before.Sys().(*syscall.Stat_t)
	current, currentOK := now.Sys().(*syscall.Stat_t)
	if !thenOK || !currentOK || then.Dev != current.Dev {
		return errors.New("NAS connection changed during the copy")
	}
	return nil
}

func (a *API) queueNASLocalCopy(mount store.NASMount, copy store.NASLocalCopy, force bool) {
	if mounted, _ := nasLocalCopyMounted(mount.ID); !mounted {
		a.setNASLocalCopyJob(mount.ID, copy.Path, NASLocalCopyStatus{
			Path: copy.Path, Mode: copy.ModeName(), State: "waiting", Target: copy.Target, Error: "NAS share is not mounted",
		})
		return
	}
	key := nasLocalCopyJobKey(mount.ID, copy.Path)
	a.nasLocalCopyMu.Lock()
	if a.nasLocalCopyJobs == nil {
		a.nasLocalCopyJobs = map[string]NASLocalCopyStatus{}
	}
	if a.nasLocalCopyLastScheduled == nil {
		a.nasLocalCopyLastScheduled = map[string]time.Time{}
	}
	if a.nasLocalCopyCancels == nil {
		a.nasLocalCopyCancels = map[string]context.CancelFunc{}
	}
	if current, ok := a.nasLocalCopyJobs[key]; ok && (current.State == "queued" || current.State == "scanning" || current.State == "copying") {
		a.nasLocalCopyMu.Unlock()
		return
	}
	if !force {
		if copy.Mode != "sync" {
			a.nasLocalCopyMu.Unlock()
			return
		}
		if manifest, ok := a.loadNASLocalCopyManifest(copy); ok {
			if when, parseErr := time.Parse(time.RFC3339, manifest.LastCopy); parseErr == nil && time.Since(when) < nasLocalSyncInterval {
				a.nasLocalCopyMu.Unlock()
				return
			}
		}
		if last := a.nasLocalCopyLastScheduled[key]; !last.IsZero() && time.Since(last) < time.Minute {
			a.nasLocalCopyMu.Unlock()
			return
		}
	}
	a.nasLocalCopyLastScheduled[key] = time.Now()
	jobCtx, cancel := context.WithCancel(a.backgroundContext())
	a.nasLocalCopyCancels[key] = cancel
	a.nasLocalCopyJobs[key] = NASLocalCopyStatus{Path: copy.Path, Mode: copy.ModeName(), State: "queued", Target: copy.Target}
	a.nasLocalCopyMu.Unlock()

	a.runBackground(func(_ context.Context) {
		manifest, copyErr := func() (NASLocalCopyManifest, error) {
			a.nasMediaWrites.RLock()
			defer a.nasMediaWrites.RUnlock()
			if err := jobCtx.Err(); err != nil {
				return NASLocalCopyManifest{}, err
			}
			mounts, err := a.Store.LoadNASMounts()
			if err != nil {
				return NASLocalCopyManifest{}, err
			}
			_, current, found := findNASMount(mounts, mount.ID)
			spec, exists := nasLocalCopyByPath(current, copy.Path)
			if !found || !current.Enabled || !exists || spec != copy {
				return NASLocalCopyManifest{}, context.Canceled
			}
			return a.performNASLocalCopy(jobCtx, current, spec, force)
		}()
		if copyErr != nil {
			if errors.Is(jobCtx.Err(), context.Canceled) || errors.Is(copyErr, context.Canceled) {
				return
			}
			code := nasMirrorPauseCode(copyErr)
			if code != "" {
				_ = a.rescanLibrary() // new files were copied
			}
			a.setNASLocalCopyJob(mount.ID, copy.Path, NASLocalCopyStatus{
				Path: copy.Path, Mode: copy.ModeName(), State: "error", Target: copy.Target, Error: copyErr.Error(), Code: code,
			})
			return
		}
		if err := a.rescanLibrary(); err != nil {
			a.setNASLocalCopyJob(mount.ID, copy.Path, NASLocalCopyStatus{
				Path: copy.Path, Mode: copy.ModeName(), State: "error", Target: copy.Target,
				LocalBytes: manifest.Bytes, LastCopy: manifest.LastCopy, Error: err.Error(),
			})
		}
	})
}

func (a *API) maybeScheduleNASLocalCopies(mount store.NASMount) {
	for _, copy := range mount.LocalCopies {
		if copy.Mode == "sync" {
			a.queueNASLocalCopy(mount, copy, false)
		}
	}
}

// replaceNASLocalCopiesWithMediaPaths implements the bulk workflow shown in
// the NAS browser: the checked NAS media folders become the exact set of
// folders copied into the local music library. This prevents the ambiguous
// old workflow where checking three folders and then changing the root copy
// selector could accidentally schedule the entire share.
func (a *API) replaceNASLocalCopiesWithMediaPaths(id, mode string) (store.NASMount, error) {
	a.nasMediaConfigMu.Lock()
	defer a.nasMediaConfigMu.Unlock()
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "once" && mode != "sync" && mode != "mirror" {
		return store.NASMount{}, errors.New("copy mode must be once, sync or mirror")
	}
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return store.NASMount{}, err
	}
	index, mount, ok := findNASMount(mounts, id)
	if !ok {
		return store.NASMount{}, errors.New("NAS share not found")
	}
	if len(mount.MediaPaths) == 0 {
		return store.NASMount{}, errors.New("no NAS media folders are selected")
	}

	existingTargets := make(map[string]string, len(mount.LocalCopies))
	for _, copy := range mount.LocalCopies {
		existingTargets[copy.Path] = copy.Target
	}
	a.cancelAllNASLocalCopyJobs(mount.ID)

	next := make([]store.NASLocalCopy, 0, len(mount.MediaPaths))
	for _, relative := range mount.MediaPaths {
		clean, err := safeNASRelative(relative)
		if err != nil {
			return store.NASMount{}, err
		}
		target := existingTargets[clean]
		if target == "" {
			target = a.uniqueNASLocalCopyTarget(mount, clean)
		}
		entry := store.NASLocalCopy{Path: clean, Target: target}
		if err := entry.SetMode(mode); err != nil {
			return store.NASMount{}, err
		}
		next = append(next, entry)
	}
	sortNASLocalCopies(next)
	mount.LocalCopies = next
	mounts[index] = mount
	if err := a.Store.SaveNASMounts(mounts); err != nil {
		return store.NASMount{}, err
	}
	mounts, err = a.Store.LoadNASMounts()
	if err != nil {
		return store.NASMount{}, err
	}
	_, mount, _ = findNASMount(mounts, id)
	for _, copy := range mount.LocalCopies {
		a.queueNASLocalCopy(mount, copy, true)
	}
	return mount, nil
}

func (a *API) updateNASLocalCopy(id, relative, mode string, deleteLocal bool) (store.NASMount, error) {
	a.nasMediaConfigMu.Lock()
	defer a.nasMediaConfigMu.Unlock()
	relative, err := safeNASRelative(relative)
	if err != nil {
		return store.NASMount{}, err
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "" && mode != "off" && mode != "once" && mode != "sync" && mode != "mirror" {
		return store.NASMount{}, errors.New("copy mode must be off, once, sync or mirror")
	}
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return store.NASMount{}, err
	}
	index, mount, ok := findNASMount(mounts, id)
	if !ok {
		return store.NASMount{}, errors.New("NAS share not found")
	}
	existing, found := nasLocalCopyByPath(mount, relative)
	if mode == "" || mode == "off" {
		if found {
			a.cancelNASLocalCopyJob(mount.ID, relative)
			next := make([]store.NASLocalCopy, 0, len(mount.LocalCopies)-1)
			for _, copy := range mount.LocalCopies {
				if copy.Path != relative {
					next = append(next, copy)
				}
			}
			mount.LocalCopies = next
			if deleteLocal {
				dir, e := a.nasOpenTarget(existing, false)
				if e != nil && !os.IsNotExist(e) {
					return store.NASMount{}, e
				}
				if e == nil {
					receipt, ok := readNASLocalCopyManifest(dir, existing)
					info, statErr := dir.Stat(".")
					dir.Close()
					if !ok || receipt.MountID != mount.ID || statErr != nil {
						return store.NASMount{}, errors.New("refusing deletion of an unverified NAS copy directory")
					}
					root, e := os.OpenRoot(a.MusicDir)
					if e != nil {
						return store.NASMount{}, e
					}
					target := filepath.FromSlash(existing.Target)
					parent, e := nasOpenDir(root, filepath.Dir(target), false)
					root.Close()
					if e != nil {
						return store.NASMount{}, e
					}
					leaf := filepath.Base(target)
					current, e := parent.Lstat(leaf)
					if e != nil || !current.IsDir() || !os.SameFile(info, current) {
						parent.Close()
						return store.NASMount{}, errors.New("NAS copy directory changed before deletion")
					}
					e = parent.RemoveAll(leaf)
					parent.Close()
					if e != nil {
						return store.NASMount{}, e
					}
				}
			}
		}
	} else {
		if parent, exact, inherited := nasLocalCopyCoverage(mount, relative); inherited && !exact {
			return store.NASMount{}, fmt.Errorf("folder is already covered by local copy %q", parent.Path)
		}
		if !found {
			existing = store.NASLocalCopy{Path: relative, Target: a.uniqueNASLocalCopyTarget(mount, relative)}
			mount.LocalCopies = append(mount.LocalCopies, existing)
		}
		for i := range mount.LocalCopies {
			if mount.LocalCopies[i].Path == relative {
				if err := mount.LocalCopies[i].SetMode(mode); err != nil {
					return store.NASMount{}, err
				}
			}
		}
		filtered := make([]store.NASLocalCopy, 0, len(mount.LocalCopies))
		for _, copy := range mount.LocalCopies {
			if copy.Path != relative && (relative == "" || strings.HasPrefix(copy.Path, relative+"/")) {
				continue
			}
			filtered = append(filtered, copy)
		}
		mount.LocalCopies = filtered
	}
	mounts[index] = mount
	if err := a.Store.SaveNASMounts(mounts); err != nil {
		return store.NASMount{}, err
	}
	mounts, err = a.Store.LoadNASMounts()
	if err != nil {
		return store.NASMount{}, err
	}
	_, mount, _ = findNASMount(mounts, id)
	if mode == "" || mode == "off" {
		if deleteLocal {
			_ = a.rescanLibrary()
		}
		return mount, nil
	}
	if copy, ok := nasLocalCopyByPath(mount, relative); ok {
		a.queueNASLocalCopy(mount, copy, true)
	}
	return mount, nil
}

func (a *API) nasLocalCopyStatusForPath(mount store.NASMount, relative string) (NASLocalCopyStatus, bool, bool) {
	copy, exact, inherited := nasLocalCopyCoverage(mount, relative)
	if exact || inherited {
		status := a.nasLocalCopyStatus(mount, copy)
		status.Path = relative
		return status, exact, inherited
	}
	return NASLocalCopyStatus{Path: relative, State: "none"}, false, false
}

func (a *API) nasLocalCopyStorageBytes() int64 {
	return directorySize(a.nasLocalImportsDir())
}

// Compute relative skips inside a selected music root. Excluding a
// parent of that root also skips the entire root, without scanning files.
func nasMusicScanExcludedDirs(mediaPath string, excludes []string) []string {
	var paths []string
	for _, folder := range excludes {
		if mediaPath == "" {
			paths = append(paths, folder)
		} else if folder == mediaPath || strings.HasPrefix(mediaPath, folder+"/") {
			paths = append(paths, "")
		} else if strings.HasPrefix(folder, mediaPath+"/") {
			paths = append(paths, strings.TrimPrefix(folder, mediaPath+"/"))
		}
	}
	return paths
}

func (a *API) scanNASMediaSource(mount store.NASMount, mediaPath string, mounted bool) (*library.Library, error) {
	return a.scanNASMediaSourceWithOptions(mount, mediaPath, mounted, library.ScanOptions{})
}

func (a *API) scanNASMediaSourceWithOptions(mount store.NASMount, mediaPath string, mounted bool, opts library.ScanOptions) (*library.Library, error) {
	if !mounted {
		return nil, nil
	}
	ref, err := store.NASSourceRef(mount.ID, mediaPath)
	if err != nil {
		return nil, err
	}
	root, err := nasPathWithinMount(mount.ID, mediaPath)
	if err != nil {
		return nil, err
	}
	excluded := nasMusicScanExcludedDirs(mediaPath, mount.MusicExcludePaths)
	return library.ScanExternalWithOptions(library.SourceRoot{
		ID: ref, Root: root, Provider: "nas", ExcludeDirs: excluded,
	}, opts)
}

func sortNASLocalCopies(copies []store.NASLocalCopy) {
	sort.SliceStable(copies, func(i, j int) bool { return copies[i].Path < copies[j].Path })
}
