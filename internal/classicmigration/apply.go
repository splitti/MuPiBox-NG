package classicmigration

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"mupibox/internal/store"
)

// ApplyOffline is for the fresh, stopped NG instance created by the migration
// installer only. Existing files are never overwritten. The caller must keep
// the Classic originals and must not run the NG service concurrently.
func (p Plan) ApplyOffline(workDir, database, mediaRoot string) error {
	// Refuse what cannot be applied before anything is written.
	if _, err := p.profiles(); err != nil {
		return err
	}
	library := p.content
	if p.family != nil {
		library = *p.family
	}
	snapshot := filepath.Join(workDir, "snapshot.db")
	if len(library.Navigation.Categories) > 0 {
		if err := library.write(filepath.Join(workDir, "work.db"), snapshot); err != nil {
			return err
		}
	}
	var needed uint64 = 256 << 20
	for _, m := range p.Media {
		if m.Entry.UncompressedSize64 > (250<<30) || needed > (251<<30)-m.Entry.UncompressedSize64 {
			return errors.New("media exceeds migration size limit")
		}
		needed += m.Entry.UncompressedSize64 + 4096
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(mediaRoot, &stat); err != nil {
		return err
	}
	if needed > stat.Bavail*uint64(stat.Bsize) {
		return errors.New("not enough space for local media")
	}
	root, err := os.OpenRoot(mediaRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	// Reject every destination conflict before changing the database.
	for _, m := range p.Media {
		name := filepath.FromSlash(m.Relative)
		if _, err = root.Lstat(name); err == nil {
			return fmt.Errorf("migration destination already exists")
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	for _, m := range p.Media {
		name := filepath.FromSlash(m.Relative)
		if err = root.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return err
		}
		src, err := m.Entry.Open()
		if err != nil {
			return err
		}
		dst, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			src.Close()
			return err
		}
		_, err = io.Copy(dst, src)
		src.Close()
		if err == nil {
			err = dst.Chmod(0644)
		}
		if err == nil {
			err = dst.Sync()
		}
		closeErr := dst.Close()
		if err != nil || closeErr != nil {
			root.Remove(name)
			if err != nil {
				return err
			}
			return closeErr
		}
	}
	s, err := store.Open(database)
	if err != nil {
		return err
	}
	defer s.Close()
	if len(library.Navigation.Categories) > 0 {
		if err = s.RestoreContentSnapshot(snapshot); err != nil {
			return err
		}
	}
	if err = p.applySettings(s); err != nil {
		return err
	}
	if err = p.applyTags(s); err != nil {
		return err
	}
	profiles, err := p.applyProfiles(s, mediaRoot)
	if err != nil {
		return err
	}
	// Private report preserves unresolved checkpoints with their original user IDs.
	// No raw provider credentials or PINs are copied to the NG database.
	if len(profiles) > 0 {
		f, err := os.OpenFile(filepath.Join(filepath.Dir(database), "classic-profile-migration.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		err = enc.Encode(profiles)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	return nil

}
