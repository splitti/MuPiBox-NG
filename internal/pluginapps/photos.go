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
func (m *Manager) photoBucketDir(id string, bucket []string) (string, error) {
	if !CheckID(id) || len(bucket) > 1 {
		return "", ErrPhotoInvalid
	}
	name := ""
	if len(bucket) == 1 {
		name = bucket[0]
	}
	name, ok := PhotoBucket(name)
	if !ok {
		return "", ErrPhotoInvalid
	}
	root := m.dataDir()
	for _, path := range []string{root, filepath.Join(root, id), filepath.Join(root, id, name)} {
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", ErrPhotoInvalid
		}
	}
	return filepath.Join(root, id, name), nil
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
	dir, err := m.photoBucketDir(id, bucket)
	if err != nil {
		return Photo{}, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Photo{}, err
	}
	// Forbid following an existing local symlink in the storage tree.
	stat, err := os.Lstat(dir)
	if err != nil || !stat.IsDir() || stat.Mode()&os.ModeSymlink != 0 {
		return Photo{}, ErrPhotoInvalid
	}
	var total int64
	count := 0
	for _, name := range []string{"photos", "originals", "edited"} {
		bdir, err := m.photoBucketDir(id, []string{name})
		if err != nil {
			return Photo{}, err
		}
		entries, err := os.ReadDir(bdir)
		if os.IsNotExist(err) {
			continue
		}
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
	temp, err := os.CreateTemp(dir, ".photo-")
	if err != nil {
		return Photo{}, err
	}
	defer os.Remove(temp.Name())
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return Photo{}, err
	}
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
	destination := filepath.Join(dir, filename)
	// The generated random filename is not provided by an app.
	if err := os.Rename(temp.Name(), destination); err != nil {
		return Photo{}, err
	}
	// A rename is atomic but not crash-durable until the directory entry
	// is persisted. A power loss must not silently erase a saved photo.
	if err := syncPhotoDir(dir); err != nil {
		return Photo{}, err
	}
	info, err := os.Stat(destination)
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
	dir, err := m.photoBucketDir(id, bucket)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []Photo{}, nil
	}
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
	dir, err := m.photoBucketDir(id, bucket)
	if err != nil {
		return Photo{}, nil, err
	}
	path := filepath.Join(dir, photoID)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Photo{}, nil, ErrPhotoNotFound
	}
	if err != nil {
		return Photo{}, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxPhotoBytes {
		return Photo{}, nil, ErrPhotoNotFound
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Photo{}, nil, err
	}
	return photoMetadata(photoID, info), raw, nil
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
	dir, err := m.photoBucketDir(id, bucket)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, photoID)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return ErrPhotoNotFound
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrPhotoNotFound
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncPhotoDir(dir)
}

func syncPhotoDir(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
