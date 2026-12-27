package themepacks

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
)

// ErrNotPortable means a backup cannot carry this theme as a package.
var ErrNotPortable = errors.New("the theme cannot be packed for a backup")

// Pack turns an installed theme back into a package. A restore puts it
// through Install like any other package.
func (m *Manager) Pack(id string) ([]byte, error) {
	blob, err := m.packInstalled(id)
	if err != nil {
		return nil, err
	}
	pack, err := Inspect(blob)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotPortable, err)
	}
	if pack.ID != id {
		return nil, fmt.Errorf("%w: wrong theme ID", ErrNotPortable)
	}
	return blob, nil
}

func (m *Manager) packInstalled(id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	root, err := m.openTheme(id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	files, total := 0, uint64(0)
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		size := uint64(max(info.Size(), 0))
		files++
		total += size
		if !entry.Type().IsRegular() || files > maxFiles || size > maxAssetBytes || total > maxTotalBytes {
			return fmt.Errorf("%w: unexpected or too large file %q", ErrNotPortable, name)
		}
		file, _, err := openThemeRegular(root, name, int64(maxAssetBytes))
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("%w: unexpected file %q", ErrNotPortable, name)
		}
		if err != nil {
			return err
		}
		defer file.Close()
		method := zip.Store // images are compressed already
		switch strings.ToLower(path.Ext(name)) {
		case ".ttf", ".otf":
			method = zip.Deflate
		}
		target, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			return err
		}
		n, err := io.Copy(target, io.LimitReader(file, info.Size()+1))
		if err == nil && n != info.Size() {
			err = fmt.Errorf("%s changed while it was read", name)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
