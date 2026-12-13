package pluginapps

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPresentationSettingsAndGalleryDirectoryValidation(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	a := validSample()
	a.Permissions = []string{"storage", "photo-save"}
	a.Category = "creative"
	hide := false
	a.Display.ShowBackButton = &hide
	a.Display.FullScreen = true
	a.GalleryDirectories = []GalleryDirectory{{Path: "photos", Name: "FotoSpaß"}}
	if _, err := m.Install(sampleArchive(t, a, nil), a.Permissions); err != nil {
		t.Fatal(err)
	}
	got, err := m.Lookup(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Settings.Category != "creative" || got.Settings.ShowBackButton || !got.Settings.ShowSystemInfo || !got.Settings.FullScreen || got.Settings.GalleryPhotos {
		t.Fatalf("bad defaults: %+v", got.Settings)
	}
	requested := got.Settings
	requested.Category = "learning"
	requested.GalleryPhotos = true
	requested.Background = "app"
	if _, err := m.SetSettings(a.ID, requested); err != nil {
		t.Fatal(err)
	}
	fetched, err := m.Settings(a.ID)
	if err != nil || fetched != requested {
		t.Fatalf("settings mismatch %+v %v", fetched, err)
	}
	updated := a
	updated.Version = "0.2.0"
	if _, err := m.Install(sampleArchive(t, updated, nil), updated.Permissions); err != nil {
		t.Fatal(err)
	}
	got, err = m.Lookup(a.ID)
	if err != nil || got.Version != "0.2.0" || got.Settings != requested {
		t.Fatalf("update discarded host settings: %+v %v", got, err)
	}
	listed, err := m.List()
	if err != nil || len(listed) != 1 || listed[0].Settings != requested {
		t.Fatalf("admin list missing settings: %+v %v", listed, err)
	}
	for _, bad := range []Presentation{
		{Category: "other", Background: "https://evil.example"},
		{Category: "../../system", Background: "system"},
	} {
		if _, err := m.SetSettings(a.ID, bad); err == nil {
			t.Fatalf("accepted invalid host setting %+v", bad)
		}
	}
	photoFree := validSample()
	if _, err := m.Install(sampleArchive(t, photoFree, nil), photoFree.Permissions); err != nil {
		// validSample uses the same app id: installation is deliberately allowed.
		t.Fatal(err)
	}
	denied := DefaultPresentation(photoFree)
	denied.GalleryPhotos = true
	if _, err := m.SetSettings(photoFree.ID, denied); err == nil {
		t.Fatal("photo gallery without permission allowed")
	}
	for _, path := range []string{"photos/..", "photos/../../secrets", "../etc", "/tmp/photos", "photos/.", "photos/foo\\evil", "photos//x"} {
		modified := a
		modified.GalleryDirectories = []GalleryDirectory{{Path: path}}
		if _, err := Inspect(sampleArchive(t, modified, nil)); err == nil {
			t.Errorf("unsafe gallery directory accepted: %q", path)
		}
	}
	unprivileged := validSample()
	unprivileged.GalleryDirectories = []GalleryDirectory{{Path: "photos"}}
	if _, err := Inspect(sampleArchive(t, unprivileged, nil)); err == nil {
		t.Fatal("gallery registration without photo-save allowed")
	}
	if _, err := os.Stat(filepath.Join(m.Root, "host-settings", a.ID+".json")); err != nil {
		t.Fatal(err)
	}
}

func TestGalleryRootRejectsSymlinkedSegments(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	base := filepath.Join(m.Root, "data", "community.photos")
	if err := os.MkdirAll(filepath.Join(base, "photos"), 0700); err != nil {
		t.Fatal(err)
	}
	if root, ok := m.GalleryRoot("community.photos", "photos"); !ok || root != filepath.Join(base, "photos") {
		t.Fatalf("safe gallery rejected: %q %v", root, ok)
	}
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "content"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "photos", "redirect")); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.GalleryRoot("community.photos", "photos/redirect"); ok {
		t.Fatal("symlinked album path allowed")
	}
	if _, ok := m.GalleryRoot("community.photos", "photos/../../etc"); ok {
		t.Fatal("traversal allowed")
	}
}
