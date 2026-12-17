package pluginapps

// Photos are durable, app-scoped images. Apps may use this service only through
// the trusted host, never by receiving paths or filesystem handles.
import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	MaxPhotoBytes        int64 = 8 << 20
	MaxPhotoStorageBytes int64 = 250 << 20
	MaxPhotoCount              = 1000
	MaxPhotoPixels             = 16_000_000
)

var (
	ErrPhotoInvalid  = errors.New("invalid photo")
	ErrPhotoQuota    = errors.New("photo storage quota exceeded")
	ErrPhotoNotFound = errors.New("photo not found")
	photoIDPattern   = regexp.MustCompile(`^\d{8}T\d{6}\.\d{9}Z-[a-f0-9]{16}\.(png|jpg)$`)
)

type Photo struct {
	ID        string    `json:"id"`
	Filename  string    `json:"filename"`
	MIMEType  string    `json:"mimeType"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

// PhotoBucket keeps legacy storage and two opt-in independent albums.
func PhotoBucket(bucket string) (string, bool) {
	switch bucket {
	case "", "photos":
		return "photos", true
	case "originals", "edited":
		return bucket, true
	default:
		return "", false
	}
}
func (m *Manager) photosDir(id string) string {
	return filepath.Join(m.dataDir(), id, "photos")
}

// Open a single verified directory relative to an already confined root.
// Never treat a symlink as an app or album directory, even if it stays
// within the parent. Compare identity after opening to reject replacement.
func photoChild(parent *os.Root, name string, create bool) (*os.Root, error) {
	if create {
		if err := parent.Mkdir(name, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, ErrPhotoInvalid
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := child.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		child.Close()
		return nil, ErrPhotoInvalid
	}
	return child, nil
}
func (m *Manager) photoBucketRoot(id string, bucket []string, create bool) (*os.Root, error) {
	if !CheckID(id) || len(bucket) > 1 {
		return nil, ErrPhotoInvalid
	}
	name := ""
	if len(bucket) == 1 {
		name = bucket[0]
	}
	name, ok := PhotoBucket(name)
	if !ok {
		return nil, ErrPhotoInvalid
	}
	base, err := os.OpenRoot(m.Root)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	data, err := photoChild(base, "data", create)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	app, err := photoChild(data, id, create)
	if err != nil {
		return nil, err
	}
	defer app.Close()
	return photoChild(app, name, create)
}

func photoEntries(dir *os.Root) ([]os.DirEntry, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func photoMedia(id string) string {
	if strings.HasSuffix(id, ".png") {
		return "image/png"
	}
	return "image/jpeg"
}
func photoMetadata(id string, info os.FileInfo) Photo {
	return Photo{ID: id, Filename: id, MIMEType: photoMedia(id), Size: info.Size(), CreatedAt: info.ModTime().UTC()}
}

// Read image config before decompression; reject malformed, oversized and
// deceptive MIME types. Full decoding ensures corrupted/truncated images never
// enter the durable gallery, while capping decompression memory.
func checkPhoto(data []byte, mime string) error {
	if len(data) == 0 || int64(len(data)) > MaxPhotoBytes {
		return ErrPhotoInvalid
	}
	if mime != "image/jpeg" && mime != "image/png" {
		return ErrPhotoInvalid
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 ||
		int64(config.Width)*int64(config.Height) > MaxPhotoPixels {
		return ErrPhotoInvalid
	}
	if (mime == "image/png" && format != "png") || (mime == "image/jpeg" && format != "jpeg") {
		return ErrPhotoInvalid
	}
	decoded, realFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil || realFormat != format || decoded.Bounds().Dx() != config.Width || decoded.Bounds().Dy() != config.Height {
		return ErrPhotoInvalid
	}
	return nil
}

func (m *Manager) PhotosSave(id string, data []byte, mime string, bucket ...string) (Photo, error) {
	if _, err := m.Lookup(id); err != nil {
		return Photo{}, err
	}
	// Serialize image decoding as well as writes. A Pi must not decompress
	// many untrusted 16-megapixel images concurrently.
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := checkPhoto(data, mime); err != nil {
		return Photo{}, err
	}
	dir, err := m.photoBucketRoot(id, bucket, true)
	if err != nil {
		return Photo{}, err
	}
	defer dir.Close()
	var total int64
	count := 0
	for _, name := range []string{"photos", "originals", "edited"} {
		bdir, err := m.photoBucketRoot(id, []string{name}, false)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return Photo{}, err
		}
		entries, err := photoEntries(bdir)
		bdir.Close()
		if err != nil {
			return Photo{}, err
		}
		for _, entry := range entries {
			// Account for interrupted temporary files too, so repeated failed
			// uploads cannot silently consume the device's free disk space.
			if !entry.Type().IsRegular() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return Photo{}, err
			}
			total += info.Size()
			if photoIDPattern.MatchString(entry.Name()) {
				count++
			}
		}
	}
	if count >= MaxPhotoCount || total+int64(len(data)) > MaxPhotoStorageBytes {
		return Photo{}, ErrPhotoQuota
	}
	random := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, random); err != nil {
		return Photo{}, err
	}
	now := time.Now().UTC()
	ext := ".jpg"
	if mime == "image/png" {
		ext = ".png"
	}
	filename := now.Format("20060102T150405.000000000Z") + "-" + hex.EncodeToString(random) + ext
	if !photoIDPattern.MatchString(filename) {
		return Photo{}, fmt.Errorf("generated invalid photo ID")
	}
	tempName := ".photo-" + hex.EncodeToString(random)
	temp, err := dir.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Photo{}, err
	}
	defer dir.Remove(tempName)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return Photo{}, err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return Photo{}, err
	}
	if err := temp.Close(); err != nil {
		return Photo{}, err
	}
	// Rename within the same open album root, never by an absolute path.
	if err := dir.Rename(tempName, filename); err != nil {
		return Photo{}, err
	}
	if err := syncPhotoDir(dir); err != nil {
		return Photo{}, err
	}
	info, err := dir.Lstat(filename)
	if err != nil {
		return Photo{}, err
	}
	return photoMetadata(filename, info), nil
}

func (m *Manager) PhotosList(id string, bucket ...string) ([]Photo, error) {
	if _, err := m.Lookup(id); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, err := m.photoBucketRoot(id, bucket, false)
	if os.IsNotExist(err) {
		return []Photo{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := photoEntries(dir)
	if err != nil {
		return nil, err
	}
	photos := make([]Photo, 0, len(entries))
	for _, e := range entries {
		if !photoIDPattern.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		photos = append(photos, photoMetadata(e.Name(), info))
	}
	sort.Slice(photos, func(i, j int) bool { return photos[i].ID > photos[j].ID })
	return photos, nil
}

func (m *Manager) PhotosGet(id, photoID string, bucket ...string) (Photo, []byte, error) {
	if _, err := m.Lookup(id); err != nil {
		return Photo{}, nil, err
	}
	if !photoIDPattern.MatchString(photoID) {
		return Photo{}, nil, ErrPhotoNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, err := m.photoBucketRoot(id, bucket, false)
	if os.IsNotExist(err) {
		return Photo{}, nil, ErrPhotoNotFound
	}
	if err != nil {
		return Photo{}, nil, err
	}
	defer dir.Close()
	info, err := dir.Lstat(photoID)
	if os.IsNotExist(err) {
		return Photo{}, nil, ErrPhotoNotFound
	}
	if err != nil {
		return Photo{}, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxPhotoBytes {
		return Photo{}, nil, ErrPhotoNotFound
	}
	file, err := dir.Open(photoID)
	if err != nil {
		return Photo{}, nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) || actual.Size() > MaxPhotoBytes {
		return Photo{}, nil, ErrPhotoNotFound
	}
	raw, err := io.ReadAll(io.LimitReader(file, MaxPhotoBytes+1))
	if err != nil {
		return Photo{}, nil, err
	}
	if int64(len(raw)) > MaxPhotoBytes {
		return Photo{}, nil, ErrPhotoInvalid
	}
	return photoMetadata(photoID, actual), raw, nil
}

func (m *Manager) PhotosDelete(id, photoID string, bucket ...string) error {
	if _, err := m.Lookup(id); err != nil {
		return err
	}
	if !photoIDPattern.MatchString(photoID) {
		return ErrPhotoNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dir, err := m.photoBucketRoot(id, bucket, false)
	if os.IsNotExist(err) {
		return ErrPhotoNotFound
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Lstat(photoID)
	if os.IsNotExist(err) {
		return ErrPhotoNotFound
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrPhotoNotFound
	}
	if err := dir.Remove(photoID); err != nil {
		return err
	}
	return syncPhotoDir(dir)
}

func syncPhotoDir(dir *os.Root) error {
	file, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
