package pluginapps

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func testPhotoBytes(t *testing.T, mime string) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 40, 30))
	im.Set(3, 4, color.RGBA{R: 190, B: 100, A: 255})
	var b bytes.Buffer
	var err error
	if mime == "image/png" {
		err = png.Encode(&b, im)
	} else {
		err = jpeg.Encode(&b, im, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPluginPhotosDurableScopedStorage(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	manifest := validSample()
	manifest.Permissions = []string{"photo-save"}
	if _, err := m.Install(sampleArchive(t, manifest, nil), manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	pngData := testPhotoBytes(t, "image/png")
	jpegData := testPhotoBytes(t, "image/jpeg")
	first, err := m.PhotosSave(manifest.ID, pngData, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || first.MIMEType != "image/png" || first.Size != int64(len(pngData)) {
		t.Fatal(first)
	}
	second, err := m.PhotosSave(manifest.ID, jpegData, "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	photos, err := m.PhotosList(manifest.ID)
	if err != nil || len(photos) != 2 || photos[0].ID != second.ID {
		t.Fatalf("list: %+v %v", photos, err)
	}
	meta, got, err := m.PhotosGet(manifest.ID, first.ID)
	if err != nil || meta.ID != first.ID || !bytes.Equal(got, pngData) {
		t.Fatalf("get: %v", err)
	}
	for _, id := range []string{"../etc/passwd", "xx.png", "20261105T160000.000000000Z-1111111111111111.png/../other"} {
		if _, _, err := m.PhotosGet(manifest.ID, id); !errors.Is(err, ErrPhotoNotFound) {
			t.Fatalf("path accepted %s: %v", id, err)
		}
		if err := m.PhotosDelete(manifest.ID, id); !errors.Is(err, ErrPhotoNotFound) {
			t.Fatalf("delete accepted %s: %v", id, err)
		}
	}
	other := validSample()
	other.ID = "community.other"
	other.Permissions = []string{"photo-save"}
	if _, err := m.Install(sampleArchive(t, other, nil), other.Permissions); err != nil {
		t.Fatal(err)
	}
	if list, err := m.PhotosList(other.ID); err != nil || len(list) != 0 {
		t.Fatalf("cross-app list: %+v %v", list, err)
	}
	if _, _, err := m.PhotosGet(other.ID, first.ID); !errors.Is(err, ErrPhotoNotFound) {
		t.Fatalf("cross-app read: %v", err)
	}
	if err := m.PhotosDelete(other.ID, first.ID); !errors.Is(err, ErrPhotoNotFound) {
		t.Fatalf("cross-app delete: %v", err)
	}
	updated := manifest
	updated.Version = "0.2.0"
	if _, err := m.Install(sampleArchive(t, updated, nil), updated.Permissions); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.PhotosGet(manifest.ID, first.ID); err != nil {
		t.Fatalf("image lost after update: %v", err)
	}
	if err := m.Remove(manifest.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.Root, "data", manifest.ID, "photos", first.ID)); err != nil {
		t.Fatalf("image lost after uninstall: %v", err)
	}
	if err := m.PhotosDelete(other.ID, second.ID); !errors.Is(err, ErrPhotoNotFound) {
		t.Fatalf("cross-app delete should fail: %v", err)
	}
	// Reinstall retains original images.
	if _, err := m.Install(sampleArchive(t, manifest, nil), manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	if err := m.PhotosDelete(manifest.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.PhotosGet(manifest.ID, first.ID); !errors.Is(err, ErrPhotoNotFound) {
		t.Fatalf("deleted photo readable: %v", err)
	}
}

func TestPluginPhotosRejectInvalidAndQuota(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	manifest := validSample()
	manifest.Permissions = []string{"photo-save"}
	if _, err := m.Install(sampleArchive(t, manifest, nil), manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	valid := testPhotoBytes(t, "image/png")
	for _, tc := range []struct {
		content []byte
		mime    string
	}{
		{[]byte("not-an-image"), "image/png"},
		{valid, "image/jpeg"},
		{valid, "text/plain"},
		{nil, "image/png"},
		{bytes.Repeat([]byte("x"), int(MaxPhotoBytes)+1), "image/png"},
		{valid[:len(valid)-5], "image/png"},
	} {
		if _, err := m.PhotosSave(manifest.ID, tc.content, tc.mime); !errors.Is(err, ErrPhotoInvalid) {
			t.Fatalf("accepted invalid photo mime=%s size=%d: %v", tc.mime, len(tc.content), err)
		}
	}
	// Sparse file avoids writing a 250 MiB fixture to disk.
	photosDir := m.photosDir(manifest.ID)
	if err := os.MkdirAll(photosDir, 0700); err != nil {
		t.Fatal(err)
	}
	large := filepath.Join(photosDir, "20261105T160000.000000000Z-1111111111111111.png")
	if err := os.WriteFile(large, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(large, MaxPhotoStorageBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PhotosSave(manifest.ID, valid, "image/png"); !errors.Is(err, ErrPhotoQuota) {
		t.Fatalf("quota not enforced: %v", err)
	}
	// Simulate a terminated upload: the temporary file is not a photo but
	// must count against total occupied bytes until cleared.
	if err := os.Remove(large); err != nil {
		t.Fatal(err)
	}
	interrupted := filepath.Join(photosDir, ".photo-interrupted")
	if err := os.WriteFile(interrupted, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(interrupted, MaxPhotoStorageBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PhotosSave(manifest.ID, valid, "image/png"); !errors.Is(err, ErrPhotoQuota) {
		t.Fatalf("abandoned temporary file ignored by quota: %v", err)
	}
}

func TestPhotoBucketsSeparateAndShareQuota(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	manifest := validSample()
	manifest.Permissions = []string{"photo-save"}
	if _, err := m.Install(sampleArchive(t, manifest, nil), manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	raw := testPhotoBytes(t, "image/png")
	orig, err := m.PhotosSave(manifest.ID, raw, "image/png", "originals")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.PhotosSave(manifest.ID, raw, "image/png", "edited"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.PhotosGet(manifest.ID, orig.ID, "edited"); !errors.Is(err, ErrPhotoNotFound) {
		t.Fatal(err)
	}
	if list, err := m.PhotosList(manifest.ID); err != nil || len(list) != 0 {
		t.Fatalf("legacy bucket: %v %v", list, err)
	}
	if _, got, err := m.PhotosGet(manifest.ID, orig.ID, "originals"); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("original changed", err)
	}
	if _, err := m.PhotosSave(manifest.ID, raw, "image/png", "../edited"); !errors.Is(err, ErrPhotoInvalid) {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(m.Root, "data", manifest.ID, "edited", ".quota"))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(MaxPhotoStorageBytes); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := m.PhotosSave(manifest.ID, raw, "image/png", "originals"); !errors.Is(err, ErrPhotoQuota) {
		t.Fatal("quota bypass", err)
	}
}

func TestEditedGalleryCanPublishButOriginalsRemainPrivate(t *testing.T) {
	if !validGalleryDirectory("edited") || !validGalleryDirectory("photos") {
		t.Fatal("edited/legacy gallery rejected")
	}
	for _, name := range []string{"originals", "originals/a", "edited/../originals", "edited/hidden"} {
		if validGalleryDirectory(name) {
			t.Fatal("private gallery exposed", name)
		}
	}
}

func TestPhotoBucketsRejectSymlinkAndKeepOutsideUntouched(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	manifest := validSample()
	manifest.Permissions = []string{"photo-save"}
	if _, err := m.Install(sampleArchive(t, manifest, nil), manifest.Permissions); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	name := "20260101T000000.000000000Z-1111111111111111.png"
	fixture := testPhotoBytes(t, "image/png")
	if err := os.WriteFile(filepath.Join(outside, name), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	dir := m.photosDir(manifest.ID)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PhotosSave(manifest.ID, fixture, "image/png"); err == nil {
		t.Fatal("symlink bucket write")
	}
	if _, err := m.PhotosList(manifest.ID); err == nil {
		t.Fatal("symlink bucket list")
	}
	if _, _, err := m.PhotosGet(manifest.ID, name); err == nil {
		t.Fatal("symlink bucket read")
	}
	if err := m.PhotosDelete(manifest.ID, name); err == nil {
		t.Fatal("symlink bucket delete")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatal("outside directory modified")
	}
}
