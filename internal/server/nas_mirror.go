package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/store"
)

// Mirror mode keeps a local NAS copy identical to the NAS. It only touches
// files the copy itself put on the box and nobody changed since. The list of
// these files lies next to the copy. Files gone from the NAS move to a trash
// on the same drive.
const (
	nasCopiedListName   = ".mupibox-nas-files"
	nasCopiedListHeader = "mupibox-nas-files 1"
	nasCopiedListLimit  = 64 << 20
	nasTrashDirName     = ".mupibox-nas-trash"
	nasTrashInfoName    = "info.json"
	nasTrashFilesDir    = "files"
	nasTrashKeep        = 30 * 24 * time.Hour
	nasTrashPurgeEvery  = time.Hour
	nasTrashFolderNames = 5
)

// A paused mirror still copies new files. It only removes nothing.
var (
	errNASMirrorEmpty = errors.New("mirroring paused: the NAS folder is empty, nothing was removed from the box")
	errNASMirrorMany  = errors.New("mirroring paused: more than half of the files are gone from the NAS, nothing was removed from the box")
)

const (
	nasMirrorPausedEmpty = "mirror_paused_empty"
	nasMirrorPausedMany  = "mirror_paused_many"
	nasMirrorManyFiles   = 20
)

func nasMirrorPauseCode(err error) string {
	switch {
	case errors.Is(err, errNASMirrorEmpty):
		return nasMirrorPausedEmpty
	case errors.Is(err, errNASMirrorMany):
		return nasMirrorPausedMany
	}
	return ""
}

// obsoleteNASFiles returns the files the box copied, nobody changed and the
// NAS no longer has.
func obsoleteNASFiles(dir *os.Root, copied, seen nasCopiedFiles) nasCopiedFiles {
	obsolete := nasCopiedFiles{}
	var folded map[string]bool
	for name, file := range copied {
		if _, ok := seen[name]; ok || !nasLocalFileUnchanged(dir, name, file) {
			continue
		}
		// On a drive that ignores case, "Album" and "album" are one file.
		if folded == nil {
			folded = make(map[string]bool, len(seen))
			for other := range seen {
				folded[strings.ToLower(other)] = true
			}
		}
		if folded[strings.ToLower(name)] && nasIgnoresCase(dir, name) {
			continue
		}
		obsolete[name] = file
	}
	return obsolete
}

func nasIgnoresCase(dir *os.Root, name string) bool {
	file, err := dir.Lstat(filepath.FromSlash(name))
	if err != nil {
		return true
	}
	for _, variant := range []string{strings.ToLower(name), strings.ToUpper(name)} {
		if variant == name {
			continue
		}
		if other, err := dir.Lstat(filepath.FromSlash(variant)); err == nil && os.SameFile(file, other) {
			return true
		}
	}
	return false
}

type nasCopiedFile struct {
	Size int64
	Mod  int64 // nanoseconds
}

// nasCopiedFiles maps slash paths below the copy target.
type nasCopiedFiles map[string]nasCopiedFile

func readNASCopiedFiles(dir *os.Root) (nasCopiedFiles, error) {
	info, err := dir.Lstat(nasCopiedListName)
	if os.IsNotExist(err) {
		return nasCopiedFiles{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > nasCopiedListLimit {
		return nil, errors.New("unusable list of copied NAS files")
	}
	f, err := dir.Open(nasCopiedListName)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lines := bufio.NewScanner(io.LimitReader(f, nasCopiedListLimit))
	lines.Buffer(nil, 1<<20)
	if !lines.Scan() || lines.Text() != nasCopiedListHeader {
		return nil, errors.New("unusable list of copied NAS files")
	}
	files := nasCopiedFiles{}
	for lines.Scan() {
		fields := strings.SplitN(lines.Text(), " ", 3)
		if len(fields) != 3 {
			return nil, errors.New("damaged list of copied NAS files")
		}
		size, sizeErr := strconv.ParseInt(fields[0], 10, 64)
		mod, modErr := strconv.ParseInt(fields[1], 10, 64)
		name, nameErr := strconv.Unquote(fields[2])
		if sizeErr != nil || modErr != nil || nameErr != nil || !validNASCopiedPath(name) {
			return nil, errors.New("damaged list of copied NAS files")
		}
		files[name] = nasCopiedFile{Size: size, Mod: mod}
	}
	return files, lines.Err()
}

func validNASCopiedPath(name string) bool { return name != "." && fs.ValidPath(name) }

func writeNASCopiedFiles(dir *os.Root, files nasCopiedFiles) error {
	tmp, err := nasTempName(".files-")
	if err != nil {
		return err
	}
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	defer f.Close()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	out := bufio.NewWriter(f)
	fmt.Fprintln(out, nasCopiedListHeader)
	for _, name := range names {
		fmt.Fprintf(out, "%d %d %s\n", files[name].Size, files[name].Mod, strconv.Quote(name))
	}
	if err = out.Flush(); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return dir.Rename(tmp, nasCopiedListName)
}

func sameNASCopiedFiles(a, b nasCopiedFiles) bool {
	if len(a) != len(b) {
		return false
	}
	for name, file := range a {
		if other, ok := b[name]; !ok || other != file {
			return false
		}
	}
	return true
}

// nasLocalFileUnchanged reports whether the box still holds the file exactly
// as the copy left it.
func nasLocalFileUnchanged(dir *os.Root, name string, want nasCopiedFile) bool {
	local := filepath.FromSlash(name)
	parent, err := nasOpenDir(dir, filepath.Dir(local), false)
	if err != nil {
		return false
	}
	defer parent.Close()
	info, err := parent.Lstat(filepath.Base(local))
	return err == nil && info.Mode().IsRegular() && info.Size() == want.Size && info.ModTime().UnixNano() == want.Mod
}

func nasLocalFileMissing(dir *os.Root, name string) bool {
	local := filepath.FromSlash(name)
	parent, err := nasOpenDir(dir, filepath.Dir(local), false)
	if err != nil {
		return os.IsNotExist(err)
	}
	defer parent.Close()
	_, err = parent.Lstat(filepath.Base(local))
	return os.IsNotExist(err)
}

// moveNASLocalFile moves within one drive and refuses an existing target. The
// callers hold the locks that keep other writers of the box away.
func moveNASLocalFile(from *os.Root, name string, to *os.Root, target string) error {
	src, dst := filepath.FromSlash(name), filepath.FromSlash(target)
	srcDir, err := nasOpenDir(from, filepath.Dir(src), false)
	if err != nil {
		return err
	}
	defer srcDir.Close()
	dstDir, err := nasOpenDir(to, filepath.Dir(dst), true)
	if err != nil {
		return err
	}
	defer dstDir.Close()
	if info, err := srcDir.Lstat(filepath.Base(src)); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	if _, err := dstDir.Lstat(filepath.Base(dst)); err == nil {
		return fs.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	return renameBetweenRoots(srcDir, filepath.Base(src), dstDir, filepath.Base(dst))
}

func renameBetweenRoots(from *os.Root, name string, to *os.Root, target string) error {
	src, err := from.Open(".")
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := to.Open(".")
	if err != nil {
		return err
	}
	defer dst.Close()
	if err := syscall.Renameat(int(src.Fd()), name, int(dst.Fd()), target); err != nil {
		return fmt.Errorf("move %s: %w", name, err)
	}
	return nil
}

// removeEmptyNASDirs removes the folders the moved files leave empty.
func removeEmptyNASDirs(dir *os.Root, moved []string) {
	folders := map[string]bool{}
	for _, name := range moved {
		for folder := path.Dir(name); folder != "."; folder = path.Dir(folder) {
			folders[folder] = true
		}
	}
	list := make([]string, 0, len(folders))
	for folder := range folders {
		list = append(list, folder)
	}
	// Children sort behind their parents.
	sort.Sort(sort.Reverse(sort.StringSlice(list)))
	for _, folder := range list {
		local := filepath.FromSlash(folder)
		parent, err := nasOpenDir(dir, filepath.Dir(local), false)
		if err != nil {
			continue
		}
		_ = parent.Remove(filepath.Base(local)) // fails unless empty
		parent.Close()
	}
}

// mirrorNASRenames moves local files whose NAS file has a new name or folder,
// so they are not copied again. Only a match by size and modification time
// that is unique on both sides counts. It returns the tasks still to copy.
func mirrorNASRenames(dir *os.Root, tasks []nasLocalCopyTask, obsolete nasCopiedFiles) ([]nasLocalCopyTask, []string, error) {
	oldNames := map[nasCopiedFile][]string{}
	for name, file := range obsolete {
		if file.Size > 0 {
			oldNames[file] = append(oldNames[file], name)
		}
	}
	wanted := map[nasCopiedFile]int{}
	for _, task := range tasks {
		wanted[nasCopiedFile{task.Size, task.Mod.UnixNano()}]++
	}
	var left []nasLocalCopyTask
	var moved []string
	for _, task := range tasks {
		file := nasCopiedFile{task.Size, task.Mod.UnixNano()}
		target := filepath.ToSlash(task.Relative)
		if len(oldNames[file]) != 1 || wanted[file] != 1 || !nasLocalFileMissing(dir, target) {
			left = append(left, task)
			continue
		}
		name := oldNames[file][0]
		if err := moveNASLocalFile(dir, name, dir, target); err != nil {
			return nil, moved, err
		}
		delete(obsolete, name)
		moved = append(moved, name)
	}
	return left, moved, nil
}

// NASTrashEntry is one run of the mirror that removed files.
type NASTrashEntry struct {
	ID        string   `json:"id"`
	MountID   string   `json:"mount_id"`
	Name      string   `json:"name"`
	Target    string   `json:"target"`
	DeletedAt string   `json:"deleted_at"`
	Files     int      `json:"files"`
	Bytes     int64    `json:"bytes"`
	Folders   []string `json:"folders,omitempty"`
}

func validNASTrashID(id string) bool {
	if len(id) < 10 || len(id) > 60 {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func (a *API) openNASTrash(create bool) (*os.Root, error) {
	if strings.TrimSpace(a.MusicDir) == "" {
		return nil, fs.ErrNotExist
	}
	root, err := os.OpenRoot(a.MusicDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return nasOpenDir(root, nasTrashDirName, create)
}

// trashNASFiles moves obsolete files to a new trash entry. Callers hold
// nasTrashMu.
func (a *API) trashNASFiles(dir *os.Root, mount store.NASMount, copy store.NASLocalCopy, obsolete nasCopiedFiles) error {
	trash, err := a.openNASTrash(true)
	if err != nil {
		return err
	}
	defer trash.Close()
	id, err := nasTempName(time.Now().UTC().Format("20060102-150405-"))
	if err != nil {
		return err
	}
	entry := NASTrashEntry{ID: id, MountID: mount.ID, Name: mount.Name, Target: copy.Target,
		DeletedAt: a.removedAt(time.Now()), Files: len(obsolete)}
	names := make([]string, 0, len(obsolete))
	folders := map[string]bool{}
	for name, file := range obsolete {
		names = append(names, name)
		entry.Bytes += file.Size
		folders[path.Base(path.Join(copy.Target, path.Dir(name)))] = true
	}
	sort.Strings(names)
	for folder := range folders {
		entry.Folders = append(entry.Folders, strings.ToValidUTF8(folder, "?"))
	}
	sort.Strings(entry.Folders)
	if len(entry.Folders) > nasTrashFolderNames {
		entry.Folders = entry.Folders[:nasTrashFolderNames]
	}
	files, err := nasOpenDir(trash, path.Join(id, nasTrashFilesDir), true)
	if err != nil {
		return err
	}
	defer files.Close()
	if err := writeNASTrashInfo(trash, entry); err != nil {
		return err
	}
	var moved []string
	for _, name := range names {
		if err = moveNASLocalFile(dir, name, files, name); err != nil {
			break
		}
		moved = append(moved, name)
	}
	removeEmptyNASDirs(dir, moved)
	log.Printf("NAS mirror: moved %d of %d files to the trash", len(moved), len(names))
	if err != nil && len(moved) == 0 {
		// Nothing arrived. The next run would leave another empty entry.
		_ = removeNASTrashEntry(trash, id)
	} else if err != nil {
		entry.Files, entry.Bytes = len(moved), 0
		for _, name := range moved {
			entry.Bytes += obsolete[name].Size
		}
		_ = writeNASTrashInfo(trash, entry)
	}
	return err
}

func writeNASTrashInfo(trash *os.Root, entry NASTrashEntry) error {
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	dir, err := nasOpenDir(trash, entry.ID, false)
	if err != nil {
		return err
	}
	defer dir.Close()
	tmp, err := nasTempName(".info-")
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	if err := dir.WriteFile(tmp, raw, 0640); err != nil {
		return err
	}
	return dir.Rename(tmp, nasTrashInfoName)
}

func readNASTrashEntry(trash *os.Root, id string) (NASTrashEntry, error) {
	var entry NASTrashEntry
	if !validNASTrashID(id) {
		return entry, errors.New("invalid trash entry")
	}
	dir, err := nasOpenDir(trash, id, false)
	if err != nil {
		return entry, err
	}
	defer dir.Close()
	info, err := dir.Lstat(nasTrashInfoName)
	if err != nil {
		return entry, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return entry, errors.New("damaged trash entry")
	}
	raw, err := dir.ReadFile(nasTrashInfoName)
	if err != nil {
		return entry, err
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		return entry, err
	}
	if entry.ID != id || !store.ValidNASLocalCopyTarget(entry.Target) {
		return entry, errors.New("damaged trash entry")
	}
	return entry, nil
}

// nasTrashEntries lists the trash, newest first.
func (a *API) nasTrashEntries() ([]NASTrashEntry, error) {
	entries := []NASTrashEntry{}
	trash, err := a.openNASTrash(false)
	if os.IsNotExist(err) {
		return entries, nil
	}
	if err != nil {
		return entries, err
	}
	defer trash.Close()
	names, err := fs.ReadDir(trash.FS(), ".")
	if err != nil {
		return entries, err
	}
	for _, name := range names {
		if entry, err := readNASTrashEntry(trash, name.Name()); err == nil {
			entries = append(entries, entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID > entries[j].ID })
	return entries, nil
}

func removeNASTrashEntry(trash *os.Root, id string) error {
	if !validNASTrashID(id) {
		return errors.New("invalid trash entry")
	}
	return trash.RemoveAll(id)
}

// emptyNASTrash deletes one entry, or all with an empty id.
func (a *API) emptyNASTrash(id string) error {
	a.nasTrashMu.Lock()
	defer a.nasTrashMu.Unlock()
	entries, err := a.nasTrashEntries()
	if err != nil || len(entries) == 0 {
		return err
	}
	trash, err := a.openNASTrash(false)
	if err != nil {
		return err
	}
	defer trash.Close()
	found := id == ""
	for _, entry := range entries {
		if id == "" || entry.ID == id {
			found = true
			if err := removeNASTrashEntry(trash, entry.ID); err != nil {
				return err
			}
		}
	}
	if !found {
		return fs.ErrNotExist
	}
	return nil
}

// purgeNASTrash deletes entries older than nasTrashKeep. Without a trusted
// clock nothing is deleted. An entry without a date (the box did not know the
// time) starts its 30 days now.
func (a *API) purgeNASTrash(now time.Time, trusted bool) {
	if !trusted {
		return
	}
	a.nasTrashMu.Lock()
	defer a.nasTrashMu.Unlock()
	entries, err := a.nasTrashEntries()
	if err != nil || len(entries) == 0 {
		return
	}
	trash, err := a.openNASTrash(false)
	if err != nil {
		return
	}
	defer trash.Close()
	for _, entry := range entries {
		deleted, err := time.Parse(time.RFC3339, entry.DeletedAt)
		if err != nil || deleted.After(now.Add(24*time.Hour)) {
			entry.DeletedAt = now.UTC().Format(time.RFC3339)
			_ = writeNASTrashInfo(trash, entry)
			continue
		}
		if now.Sub(deleted) > nasTrashKeep {
			if err := removeNASTrashEntry(trash, entry.ID); err != nil {
				log.Printf("NAS mirror: trash entry not removed: %v", err)
			}
		}
	}
}

func (a *API) maybePurgeNASTrash() {
	now := time.Now()
	last := a.nasTrashPurged.Load()
	if last != 0 && now.Sub(time.Unix(0, last)).Abs() < nasTrashPurgeEvery {
		return
	}
	if !a.nasTrashPurged.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	a.runBackground(func(context.Context) { a.purgeNASTrash(now, a.clockTrusted(now)) })
}

// makeRoomFromNASTrash deletes the oldest trash entries until a copy fits. It
// deletes nothing if even an empty trash would not be enough. Callers hold
// nasTrashMu.
func (a *API) makeRoomFromNASTrash(required int64) error {
	err := ensureNASLocalCapacity(a.MusicDir, required)
	if err == nil {
		return nil
	}
	entries, listErr := a.nasTrashEntries()
	if listErr != nil || len(entries) == 0 {
		return err
	}
	var trashed int64
	for _, entry := range entries {
		trashed += entry.Bytes
	}
	if ensureNASLocalCapacity(a.MusicDir, max(required-trashed, 0)) != nil {
		return err
	}
	trash, openErr := a.openNASTrash(false)
	if openErr != nil {
		return err
	}
	defer trash.Close()
	for i := len(entries) - 1; i >= 0 && err != nil; i-- {
		if removeErr := removeNASTrashEntry(trash, entries[i].ID); removeErr != nil {
			return removeErr
		}
		err = ensureNASLocalCapacity(a.MusicDir, required)
	}
	return err
}

// restoreNASTrash moves the files of an entry back. Files whose name is taken
// again stay in the trash. A restored file counts as the user's own: the
// mirror does not remove it again.
func (a *API) restoreNASTrash(id string) (restored, kept int, err error) {
	a.nasMediaWrites.RLock()
	defer a.nasMediaWrites.RUnlock()
	a.nasTrashMu.Lock()
	defer a.nasTrashMu.Unlock()
	trash, err := a.openNASTrash(false)
	if err != nil {
		return 0, 0, err
	}
	defer trash.Close()
	entry, err := readNASTrashEntry(trash, id)
	if err != nil {
		return 0, 0, err
	}
	files, err := nasOpenDir(trash, path.Join(id, nasTrashFilesDir), false)
	if err != nil {
		return 0, 0, err
	}
	defer files.Close()
	target, err := a.nasOpenTarget(store.NASLocalCopy{Target: entry.Target}, true)
	if err != nil {
		return 0, 0, err
	}
	defer target.Close()
	var names []string
	var bytes int64
	if err = fs.WalkDir(files.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || !d.Type().IsRegular() {
			return walkErr
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		names = append(names, name)
		bytes += info.Size()
		return nil
	}); err != nil {
		return 0, 0, err
	}
	for _, name := range names {
		info, statErr := files.Lstat(filepath.FromSlash(name))
		moveErr := moveNASLocalFile(files, name, target, name)
		if errors.Is(moveErr, fs.ErrExist) {
			kept++
			continue
		}
		if moveErr != nil {
			return restored, kept, moveErr
		}
		restored++
		if statErr == nil {
			bytes -= info.Size()
		}
	}
	if kept > 0 {
		entry.Files, entry.Bytes = kept, bytes
		return restored, kept, writeNASTrashInfo(trash, entry)
	}
	return restored, 0, removeNASTrashEntry(trash, id)
}

func (a *API) registerNASTrashRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/nas-trash", func(w http.ResponseWriter, r *http.Request) {
		a.maybePurgeNASTrash()
		entries, err := a.nasTrashEntries()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"entries": entries, "keep_days": int(nasTrashKeep / (24 * time.Hour))})
	})
	mux.HandleFunc("POST /api/admin/nas-trash/{id}/restore", func(w http.ResponseWriter, r *http.Request) {
		restored, kept, err := a.restoreNASTrash(r.PathValue("id"))
		if restored > 0 {
			if scanErr := a.rescanLibrary(); scanErr != nil && err == nil {
				err = scanErr
			}
		}
		if err != nil {
			nasTrashProblem(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"restored": restored, "kept": kept})
	})
	remove := func(w http.ResponseWriter, r *http.Request) {
		if err := a.emptyNASTrash(r.PathValue("id")); err != nil {
			nasTrashProblem(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
	}
	mux.HandleFunc("DELETE /api/admin/nas-trash/{id}", remove)
	mux.HandleFunc("DELETE /api/admin/nas-trash", remove)
}

func nasTrashProblem(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if os.IsNotExist(err) {
		status = http.StatusNotFound
	}
	problem(w, status, err)
}
