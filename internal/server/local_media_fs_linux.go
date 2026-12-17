package server

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Keep all access on the filesystem of the configured media root and reject
// symlinks, including links in intermediate path components.
//
// The path is resolved one component at a time with openat(O_NOFOLLOW)
// instead of openat2(RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS|RESOLVE_NO_XDEV):
// mupibox-ng.service runs with RestrictSUIDSGID=true, and systemd then
// blocks openat2 entirely with ENOSYS (it cannot inspect the flags in the
// open_how struct). That made the Admin file manager fail on every real box
// while CI, without the sandbox, stayed green. Callers only pass validated
// relative names (no "", "..", leading "/" or dot files), every component
// is opened without following symlinks, a symlink is rejected, and leaving
// the root's mount (for example into a NAS mount) is rejected by mount id.
func openLocalMediaAt(dir *os.File, name string, flags uint64) (*os.File, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name || strings.ContainsAny(name, "\\\x00") {
		return nil, fmt.Errorf("unsafe media path: %w", unix.EXDEV)
	}
	rootMount, err := localMediaMountID(int(dir.Fd()))
	if err != nil {
		return nil, err
	}
	parts := strings.Split(filepath.ToSlash(name), "/")
	current := int(dir.Fd())
	owned := -1
	defer func() {
		if owned >= 0 {
			unix.Close(owned)
		}
	}()
	for i, part := range parts {
		last := i == len(parts)-1
		if part == "" || part == ".." {
			return nil, fmt.Errorf("unsafe media path component %q: %w", part, unix.EXDEV)
		}
		if part == "." && !last {
			continue
		}
		open := unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
		if !last {
			open |= unix.O_DIRECTORY
		} else {
			open = int(flags) | unix.O_NOFOLLOW | unix.O_CLOEXEC
		}
		fd, err := unix.Openat(current, part, open, 0)
		if err != nil {
			return nil, err
		}
		if err := checkLocalMediaEntry(fd, rootMount); err != nil {
			unix.Close(fd)
			return nil, err
		}
		if owned >= 0 {
			unix.Close(owned)
		}
		owned, current = fd, fd
	}
	if owned < 0 { // name was "." only: reopen the directory itself
		fd, err := unix.Openat(current, ".", int(flags)|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		owned = fd
	}
	file := os.NewFile(uintptr(owned), name)
	owned = -1
	return file, nil
}

// checkLocalMediaEntry rejects a symlink (O_PATH|O_NOFOLLOW opens the link
// itself) and any entry on a different mount than the media root.
func checkLocalMediaEntry(fd int, rootMount uint64) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return fmt.Errorf("symbolic link in media path: %w", unix.ELOOP)
	}
	mount, err := localMediaMountID(fd)
	if err != nil {
		return err
	}
	if mount != rootMount {
		return fmt.Errorf("media path leaves the media filesystem: %w", unix.EXDEV)
	}
	return nil
}

// localMediaMountID identifies the mount of fd: the statx mount id where the
// kernel reports it (Linux 5.8+), otherwise the device number.
func localMediaMountID(fd int) (uint64, error) {
	var stx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &stx); err == nil && stx.Mask&unix.STATX_MNT_ID != 0 {
		return stx.Mnt_id, nil
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return 0, err
	}
	return uint64(st.Dev) | 1<<63, nil
}

type localMediaRemoval struct {
	name     string
	info     os.FileInfo
	children []localMediaRemoval
}

func inspectLocalMediaRemoval(dir *os.File, name string, remaining *int, depth int) (localMediaRemoval, error) {
	if *remaining <= 0 || depth > 64 {
		return localMediaRemoval{}, errors.New("Ordner ist zu groß oder zu tief verschachtelt")
	}
	*remaining--
	entry, err := openLocalMediaAt(dir, name, unix.O_PATH)
	if err != nil {
		return localMediaRemoval{}, fmt.Errorf("Geschützter oder geänderter Pfad %q: %w", name, err)
	}
	defer entry.Close()
	info, err := entry.Stat()
	if err != nil {
		return localMediaRemoval{}, err
	}
	plan := localMediaRemoval{name: name, info: info}
	if info.Mode().IsRegular() {
		return plan, nil
	}
	if !info.IsDir() {
		return localMediaRemoval{}, fmt.Errorf("Keine reguläre Datei oder Ordner: %q", name)
	}
	folder, err := openLocalMediaAt(entry, ".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return localMediaRemoval{}, err
	}
	defer folder.Close()
	names, err := folder.Readdirnames(*remaining + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return localMediaRemoval{}, err
	}
	for _, child := range names {
		if strings.HasPrefix(child, ".") && child != nasLocalCopyManifestName {
			return localMediaRemoval{}, fmt.Errorf("Geschützte Datei im Ordner: %q", child)
		}
		part, err := inspectLocalMediaRemoval(folder, child, remaining, depth+1)
		if err != nil {
			return localMediaRemoval{}, err
		}
		if child == nasLocalCopyManifestName && !part.info.Mode().IsRegular() {
			return localMediaRemoval{}, errors.New("Ungültiges NAS-Kopiermanifest")
		}
		plan.children = append(plan.children, part)
	}
	return plan, nil
}

func (p localMediaRemoval) remove(dir *os.File, removed *int) error {
	entry, err := openLocalMediaAt(dir, p.name, unix.O_PATH)
	if err != nil {
		return err
	}
	defer entry.Close()
	info, err := entry.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, p.info) {
		return errors.New("Datei oder Ordner wurde zwischenzeitlich ausgetauscht")
	}
	flags := 0
	if info.IsDir() {
		flags = unix.AT_REMOVEDIR
		for _, child := range p.children {
			if err := child.remove(entry, removed); err != nil {
				return err
			}
		}
	}
	if err := unix.Unlinkat(int(dir.Fd()), p.name, flags); err != nil {
		return err
	}
	*removed++
	return nil
}

func removeLocalMedia(root *os.File, relative string, beforeRemove func() error) (int, error) {
	parent, err := openLocalMediaAt(root, filepath.Dir(relative), unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return 0, err
	}
	defer parent.Close()
	remaining := 20000
	plan, err := inspectLocalMediaRemoval(parent, filepath.Base(relative), &remaining, 0)
	if err != nil {
		return 0, err
	}
	if err := beforeRemove(); err != nil {
		return 0, err
	}
	// Re-open from the root after preflight so an intervening rename or
	// replacement of a parent is detected before any entries are removed.
	current, err := openLocalMediaAt(root, filepath.Dir(relative), unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return 0, err
	}
	defer current.Close()
	parentInfo, err := parent.Stat()
	if err != nil {
		return 0, err
	}
	currentInfo, err := current.Stat()
	if err != nil {
		return 0, err
	}
	if !os.SameFile(parentInfo, currentInfo) {
		return 0, errors.New("Übergeordneter Ordner wurde zwischenzeitlich ausgetauscht")
	}
	removed := 0
	err = plan.remove(current, &removed)
	return removed, err
}

func openLocalMediaDirectory(root *os.File, relative string) (*os.File, error) {
	return openLocalMediaAt(root, relative, unix.O_RDONLY|unix.O_DIRECTORY)
}

func statLocalMediaEntry(dir *os.File, name string) (os.FileInfo, error) {
	entry, err := openLocalMediaAt(dir, name, unix.O_PATH)
	if err != nil {
		return nil, err
	}
	defer entry.Close()
	return entry.Stat()
}
