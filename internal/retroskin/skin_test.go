package retroskin

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func bitmap(w, h int) []byte {
	b := make([]byte, 30)
	b[0], b[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(b[18:], uint32(int32(w)))
	binary.LittleEndian.PutUint32(b[22:], uint32(int32(h)))
	return b
}

func archive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, data := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestInstallKeepsOnlyKnownPictures(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "skin")
	meta, err := Install(dir, "My Skin.wsz", archive(t, map[string][]byte{
		"Folder/MAIN.BMP": bitmap(275, 116), `a\cbuttons.bmp`: bitmap(136, 36),
		"../../evil.sh": []byte("rm"), "readme.txt": []byte("x"), "posbar.bmp": []byte("no bitmap"),
		"pledit.txt": []byte("[Text]\r\nNormal=#112233\r\nNormalBG=445566\r\n"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "My Skin" || len(meta.Files) != 2 || meta.Playlist.Normal != "#112233" || meta.Playlist.Background != "#445566" {
		t.Fatalf("meta: %+v", meta)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Fatalf("files: %v", entries)
	}
	if all, _ := os.ReadDir(root); len(all) != 1 {
		t.Fatalf("something was left beside the skin: %v", all)
	}
	if loaded, ok := Load(dir); !ok || loaded.Version != meta.Version {
		t.Fatal("skin did not load")
	}
}

func TestBrokenSkinLeavesTheOldOne(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skin")
	good := map[string][]byte{"main.bmp": bitmap(275, 116), "cbuttons.bmp": bitmap(136, 36)}
	if _, err := Install(dir, "one.wsz", archive(t, good)); err != nil {
		t.Fatal(err)
	}
	huge := append(bitmap(275, 116), make([]byte, maxFile)...)
	for name, blob := range map[string][]byte{
		"no zip":       []byte("hello"),
		"no main":      archive(t, map[string][]byte{"cbuttons.bmp": bitmap(136, 36)}),
		"absurd size":  archive(t, map[string][]byte{"main.bmp": bitmap(5000, 116), "cbuttons.bmp": bitmap(136, 36)}),
		"unpacks huge": archive(t, map[string][]byte{"main.bmp": huge, "cbuttons.bmp": bitmap(136, 36)}),
	} {
		if _, err := Install(dir, "two.wsz", blob); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	if meta, ok := Load(dir); !ok || meta.Name != "one" {
		t.Fatal("the old skin is gone")
	}
	if err := Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := Load(dir); ok {
		t.Fatal("skin still there")
	}
}
