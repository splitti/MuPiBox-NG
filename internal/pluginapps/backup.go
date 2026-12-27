package pluginapps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// ErrNotPortable means a backup cannot carry this app as a package. It is no
// read error: the rest of the backup is not affected.
var ErrNotPortable = errors.New("the app cannot be packed for a backup")

// Formats that are compressed already; packing them again only costs time.
var storedExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true,
	".mp3": true, ".ogg": true, ".woff": true, ".woff2": true,
}

// Pack turns an installed app back into a package. A restore puts it through
// Install like any other package. Host markers are left out. Lost Notes needs
// the catalog signature of its original package, which cannot be recreated.
func (m *Manager) Pack(id string) ([]byte, error) {
	if id == NotesID {
		return nil, fmt.Errorf("%w: it installs through the signed catalog only", ErrNotPortable)
	}
	blob, err := m.packInstalled(id)
	if err != nil {
		return nil, err
	}
	manifest, err := Inspect(blob)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotPortable, err)
	}
	if manifest.ID != id {
		return nil, fmt.Errorf("%w: wrong app ID", ErrNotPortable)
	}
	return blob, nil
}

func (m *Manager) packInstalled(id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.Lookup(id); err != nil {
		return nil, err
	}
	base, err := os.OpenRoot(m.appsDir())
	if err != nil {
		return nil, err
	}
	defer base.Close()
	root, err := photoChild(base, id, false)
	if errors.Is(err, ErrPhotoInvalid) {
		return nil, fmt.Errorf("%w: not a directory", ErrNotPortable)
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	var total uint64
	files := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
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
		if !entry.Type().IsRegular() || !validPath(name) {
			return fmt.Errorf("%w: unexpected file %q", ErrNotPortable, name)
		}
		files++
		total += uint64(info.Size())
		if files > MaxFiles || uint64(info.Size()) > MaxFileBytes || total > MaxTotalBytes {
			return fmt.Errorf("%w: too large", ErrNotPortable)
		}
		method := zip.Deflate
		if storedExtensions[strings.ToLower(path.Ext(name))] {
			method = zip.Store
		}
		source, err := root.Open(name)
		if err != nil {
			return err
		}
		defer source.Close()
		target, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			return err
		}
		n, err := io.Copy(target, io.LimitReader(source, info.Size()+1))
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

const (
	appSettingsData = ".admin/settings.json"
	appGrantsData   = ".admin/permission-grants.json"
	maxGrantsBytes  = 4096
	maxStorageValue = 65536
)

// DataLimit returns the size limit of a file in an app's data directory and
// whether it is a photo. Only files the app or its admin page saved belong
// into a backup; ok is false for approvals, temporary files and all else.
func DataLimit(name string) (limit int64, photo, ok bool) {
	switch name {
	case appSettingsData:
		return MaxAppAdminSettingsBytes, false, true
	case appGrantsData:
		return maxGrantsBytes, false, true
	}
	if key, found := strings.CutSuffix(name, ".json"); found && validKey(key) {
		return maxStorageValue, false, true
	}
	if bucket, file, found := strings.Cut(name, "/"); found && bucket != "" {
		if _, known := PhotoBucket(bucket); known && photoIDPattern.MatchString(file) {
			return MaxPhotoBytes, true, true
		}
	}
	return 0, false, false
}

// HoldsGrants names the file with the permissions parents took from an app.
func HoldsGrants(name string) bool { return name == appGrantsData }

// DataIDs lists the apps with saved data, removed apps included.
func (m *Manager) DataIDs() ([]string, error) {
	entries, err := os.ReadDir(m.dataDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, entry := range entries {
		if entry.IsDir() && CheckID(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}

// EachDataFile opens the files of one app that belong into a backup. The
// directory is confined: a link an app may have placed there is not followed.
func (m *Manager) EachDataFile(id string, photos bool, use func(name string, file *os.File) error) error {
	root, err := m.dataRoot(id, false)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrPhotoInvalid) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for _, dir := range []string{".", ".admin", "photos", "originals", "edited"} {
		if err := eachDataFileIn(root, dir, photos, use); err != nil {
			return err
		}
	}
	return nil
}

func eachDataFileIn(root *os.Root, dir string, photos bool, use func(string, *os.File) error) error {
	current := root
	if dir != "." {
		child, err := photoChild(root, dir, false)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrPhotoInvalid) {
			return nil
		}
		if err != nil {
			return err
		}
		defer child.Close()
		current = child
	}
	entries, err := photoEntries(current)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := path.Join(dir, entry.Name())
		limit, photo, ok := DataLimit(name)
		if !ok || photo && !photos || !entry.Type().IsRegular() {
			continue
		}
		file, err := openDataFile(current, entry.Name(), limit)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrPhotoInvalid) {
			continue // deleted meanwhile, or nothing the app could have saved
		}
		if err != nil {
			return err
		}
		err = use(name, file)
		file.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func openDataFile(dir *os.Root, name string, limit int64) (*os.File, error) {
	before, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > limit {
		return nil, ErrPhotoInvalid
	}
	file, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		file.Close()
		return nil, ErrPhotoInvalid
	}
	return file, nil
}

func (m *Manager) dataRoot(id string, create bool) (*os.Root, error) {
	if !CheckID(id) {
		return nil, os.ErrPermission
	}
	if create {
		if err := os.MkdirAll(m.dataDir(), 0700); err != nil {
			return nil, err
		}
	}
	base, err := os.OpenRoot(m.dataDir())
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return photoChild(base, id, create)
}

// RestoreData puts one file of a backup back. The app does not have to be
// installed yet: what parents revoked must be in place before its code is.
func (m *Manager) RestoreData(id, name string, content []byte) error {
	limit, photo, ok := DataLimit(name)
	if !ok || int64(len(content)) > limit {
		return fmt.Errorf("%w: %s", os.ErrPermission, name)
	}
	if photo {
		mime := "image/jpeg"
		if strings.HasSuffix(name, ".png") {
			mime = "image/png"
		}
		if err := checkPhoto(content, mime); err != nil {
			return err
		}
	} else if !json.Valid(content) {
		return errors.New("invalid app data")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	root, err := m.dataRoot(id, true)
	if err != nil {
		return err
	}
	defer root.Close()
	dir := root
	if parent := path.Dir(name); parent != "." {
		child, err := photoChild(root, parent, true)
		if err != nil {
			return err
		}
		defer child.Close()
		dir = child
	}
	if name == appGrantsData {
		if content, err = mergeGrants(dir, content); err != nil {
			return err
		}
	}
	return replaceDataFile(dir, path.Base(name), content)
}

type savedGrants struct {
	Revoked           []string `json:"revoked"`
	ApprovedRecording bool     `json:"approvedRecording,omitempty"`
	ApprovedLibrary   bool     `json:"approvedLibrary,omitempty"`
}

// mergeGrants only ever takes permissions away: what was revoked in the
// backup or on this box stays revoked, and an approval that parents have to
// give expressly is never taken from a file.
func mergeGrants(dir *os.Root, content []byte) ([]byte, error) {
	var restored, current savedGrants
	if err := json.Unmarshal(content, &restored); err != nil {
		return nil, err
	}
	raw, err := dir.ReadFile(path.Base(appGrantsData))
	if err == nil {
		// Unreadable grants already deny everything. Keep it that way.
		err = json.Unmarshal(raw, &current)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	seen := map[string]bool{}
	merged := savedGrants{Revoked: []string{}, ApprovedRecording: current.ApprovedRecording, ApprovedLibrary: current.ApprovedLibrary}
	for _, name := range append(current.Revoked, restored.Revoked...) {
		if !seen[name] {
			seen[name] = true
			merged.Revoked = append(merged.Revoked, name)
		}
	}
	out, err := json.Marshal(merged)
	if err == nil && len(out) > maxGrantsBytes {
		err = errors.New("too many revoked permissions")
	}
	return out, err
}

func replaceDataFile(dir *os.Root, name string, content []byte) error {
	temporary := ".restore-" + name + ".tmp" // never a valid storage key
	if err := dir.Remove(temporary); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := dir.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(temporary)
	_, err = file.Write(content)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return dir.Rename(temporary, name)
}

// WithdrawExpressApprovals takes back what parents approved for the code that
// was installed until now. New code needs their approval again.
func (m *Manager) WithdrawExpressApprovals(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	root, err := m.dataRoot(id, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := photoChild(root, path.Dir(appGrantsData), false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	raw, err := dir.ReadFile(path.Base(appGrantsData))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var grants savedGrants
	if json.Unmarshal(raw, &grants) != nil || !grants.ApprovedRecording && !grants.ApprovedLibrary {
		return nil // unreadable grants deny everything
	}
	grants.ApprovedRecording, grants.ApprovedLibrary = false, false
	if raw, err = json.Marshal(grants); err != nil {
		return err
	}
	return replaceDataFile(dir, path.Base(appGrantsData), raw)
}
