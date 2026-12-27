package classicmigration

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// WriteBackup creates a new private NG portable backup from a staged database.
// It does not publish partially written archives on error.
func WriteBackup(destination, db string, media []MediaFile) error {
	// Check conservative space before writing a potentially multi-GB archive.
	info, err := os.Stat(db)
	if err != nil {
		return err
	}
	needed := uint64(info.Size()) + (256 << 20)
	for _, m := range media {
		if m.Entry.UncompressedSize64 > (250<<30) || needed > (251<<30)-m.Entry.UncompressedSize64 {
			return errors.New("converted media exceeds size limit")
		}
		needed += m.Entry.UncompressedSize64 + 4096
	}
	var stat syscall.Statfs_t
	if err = syscall.Statfs(filepath.Dir(destination), &stat); err != nil {
		return err
	}
	if needed > stat.Bavail*uint64(stat.Bsize) {
		return errors.New("insufficient free storage for converted backup")
	}
	f, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(destination)
		}
	}()
	z := zip.NewWriter(f)
	manifest, err := z.Create("manifest.json")
	if err != nil {
		return err
	}
	sections := []string{"database"}
	if len(media) > 0 {
		sections = append(sections, "media")
	}
	if err = json.NewEncoder(manifest).Encode(map[string]any{"format": 2, "created_at": time.Now().UTC(), "version": "classic-migration-preview", "contents_only": true, "includes_media": len(media) > 0, "sections": sections}); err != nil {
		return err
	}
	w, err := z.Create("database/mupibox.db")
	if err != nil {
		return err
	}
	src, err := os.Open(db)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, src)
	closeErr := src.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	for _, m := range media {
		header := &zip.FileHeader{Name: "media/" + m.Relative, Method: zip.Store}
		header.SetMode(0644)
		w, err := z.CreateHeader(header)
		if err != nil {
			return err
		}
		r, err := m.Entry.Open()
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		closeErr = r.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if err = z.Close(); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}
