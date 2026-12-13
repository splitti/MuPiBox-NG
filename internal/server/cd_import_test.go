package server

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"mupibox/internal/library"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCDImportSizeAndBoundaries(t *testing.T) {
	d, err := opticalDiscFromFrames("sr0", 1, 1, []int{150}, 225)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cdImportSize(d); err != nil {
		t.Fatal(err)
	}
	d.AudioOnly = false
	if _, err = cdImportSize(d); err == nil {
		t.Fatal("mixed mode allowed")
	}
	d.AudioOnly = true
	d.TrackList[0].Duration = 6000
	if _, err = cdImportSize(d); err == nil {
		t.Fatal("oversize allowed")
	}
	b := &cdImportBoundedWriter{w: io.Discard, remaining: 4}
	if _, err = b.Write([]byte("12345")); err == nil {
		t.Fatal("oversize output allowed")
	}
}
func TestCDImportAtomicAndCleanup(t *testing.T) {
	oldScan, oldRead, oldTrack := scanOpticalDrives, readOpticalDisc, readCDImportTrack
	defer func() { scanOpticalDrives, readOpticalDisc, readCDImportTrack = oldScan, oldRead, oldTrack }()
	scanOpticalDrives = func() []opticalDrive { return []opticalDrive{{ID: "sr0"}} }
	d, err := opticalDiscFromFrames("sr0", 1, 1, []int{150}, 225)
	if err != nil {
		t.Fatal(err)
	}
	readOpticalDisc = func(string) (opticalDiscInfo, error) { return d, nil }
	a := &API{MusicDir: t.TempDir()}
	readCDImportTrack = func(ctx context.Context, device string, track int, w io.Writer) error {
		_, _ = w.Write([]byte("RIFF0000WAVE"))
		return errors.New("read error")
	}
	if _, err = a.importCD(context.Background(), d, defaultCDImportTags(d.Tracks)); err == nil {
		t.Fatal("incomplete rip accepted")
	}
	entries, err := os.ReadDir(filepath.Join(a.MusicDir, "CD-Import"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial files remain: %v %v", entries, err)
	}
	readCDImportTrack = func(ctx context.Context, device string, track int, w io.Writer) error {
		b := make([]byte, 176400+44)
		copy(b, []byte("RIFF0000WAVEfmt "))
		binary.LittleEndian.PutUint32(b[4:8], uint32(len(b)-8))
		binary.LittleEndian.PutUint32(b[16:20], 16)
		binary.LittleEndian.PutUint16(b[20:22], 1)
		binary.LittleEndian.PutUint16(b[22:24], 2)
		binary.LittleEndian.PutUint32(b[24:28], 44100)
		binary.LittleEndian.PutUint32(b[28:32], 176400)
		binary.LittleEndian.PutUint16(b[32:34], 4)
		binary.LittleEndian.PutUint16(b[34:36], 16)
		copy(b[36:], []byte("data"))
		binary.LittleEndian.PutUint32(b[40:44], 176400)
		_, e := w.Write(b)
		return e
	}
	tags := defaultCDImportTags(d.Tracks)
	tags.Album = "Album Test"
	tags.AlbumArtist = "Künstler"
	tags.Tracks[0].Title = "Titel ä"
	tags.Year = "2026"
	tags.Genre = "Rock"
	tags.DiscNumber = 2
	tags.Tracks[0].Artist = "Gast"
	folder, err := a.importCD(context.Background(), d, tags)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(a.MusicDir, folder, "01 - Titel ä.wav")); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(a.MusicDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range lib.Folders {
		for _, tr := range f.Tracks {
			if tr.Title == "Titel ä" {
				m := tr.Metadata
				if m.Album != "Album Test" || m.AlbumArtist != "Künstler" || m.Artist != "Gast" || m.TrackNumber != 1 || m.DiscNumber != 2 || m.Genre != "Rock" {
					t.Fatalf("metadata: %+v", m)
				}
				found = true
			}
		}
	}
	if !found {
		t.Fatal("tagged WAV not indexed")
	}
	if tool, err := exec.LookPath("ffprobe"); err == nil {
		out, e := exec.Command(tool, "-v", "error", "-show_entries", "format_tags", "-of", "json", filepath.Join(a.MusicDir, folder, "01 - Titel ä.wav")).CombinedOutput()
		if e != nil || !strings.Contains(string(out), "Album Test") || !strings.Contains(string(out), "Titel ä") || !strings.Contains(string(out), "Gast") || !strings.Contains(string(out), "2026") {
			t.Fatalf("ffprobe: %s %v", out, e)
		}
	}
}
func TestCDImportAdminAuthentication(t *testing.T) {
	a, _ := newUpdateTestAPI(t)
	h := a.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/cd-import", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 409 {
		t.Fatalf("unprotected: %d", rec.Code)
	}
	session := adminSessionForTest(t, h)
	req = httptest.NewRequest(http.MethodPost, "/api/admin/cd-import/start", strings.NewReader("{}"))
	req.AddCookie(session)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("missing origin: %d", rec.Code)
	}
}

func TestCDImportTagsValidationAndSafeNames(t *testing.T) {
	tags := defaultCDImportTags(2)
	tags.Tracks[0].Title = "A / ../../ B"
	if err := validateCDImportTags(tags, 2); err != nil {
		t.Fatal(err)
	}
	name := cdImportSafeName(tags.Tracks[0].Title)
	if strings.ContainsAny(name, "/\\.") || name == "" {
		t.Fatal(name)
	}
	tags.Tracks[0].Title = "bad\x00title"
	if err := validateCDImportTags(tags, 2); err == nil {
		t.Fatal("control byte accepted")
	}
	tags = defaultCDImportTags(2)
	tags.Year = "not a year"
	if err := validateCDImportTags(tags, 2); err == nil {
		t.Fatal("invalid year accepted")
	}
	if err := validateCDImportTags(defaultCDImportTags(1), 2); err == nil {
		t.Fatal("mismatched tracks accepted")
	}
}
