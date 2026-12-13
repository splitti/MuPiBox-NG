package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/library"
)

var embeddedTestJPEG = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{7}, 1024)...)

func writeMP3WithPicture(t *testing.T, path string, picture []byte) {
	t.Helper()
	frame := func(id string, payload []byte) []byte {
		header := make([]byte, 10)
		copy(header, id)
		binary.BigEndian.PutUint32(header[4:8], uint32(len(payload)))
		return append(header, payload...)
	}
	var body bytes.Buffer
	body.Write(frame("TIT2", append([]byte{3}, "Titel"...)))
	if picture != nil {
		body.Write(frame("APIC", append([]byte("\x00image/jpeg\x00\x03\x00"), picture...)))
	}
	n := body.Len()
	header := []byte{'I', 'D', '3', 3, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	if err := os.WriteFile(path, append(header, body.Bytes()...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func coverRequest(t *testing.T, api *API, id string) *httptest.ResponseRecorder {
	t.Helper()
	res := httptest.NewRecorder()
	api.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/cover/"+id, nil))
	return res
}

func TestCoverEndpointServesEmbeddedPictureOnDemandAndCachesIt(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Album"), 0o755); err != nil {
		t.Fatal(err)
	}
	track := filepath.Join(root, "Album", "01.mp3")
	writeMP3WithPicture(t, track, embeddedTestJPEG)
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	folder := lib.Folders[0]
	if folder.EmbeddedCoverPath != track || folder.Cover != "/api/cover/"+folder.ID {
		t.Fatalf("scan did not mark the embedded cover: %+v", folder)
	}
	api := &API{Library: lib, ArtworkCache: artwork.New(t.TempDir())}
	res := coverRequest(t, api, folder.ID)
	if res.Code != http.StatusOK || !bytes.Equal(res.Body.Bytes(), embeddedTestJPEG) {
		t.Fatalf("status %d, %d bytes", res.Code, res.Body.Len())
	}
	// The second request comes from the artwork cache, even without the file.
	cached, err := api.embeddedCover(context.Background(), lib, track)
	if err != nil || cached.path == "" || cached.done != nil {
		t.Fatalf("expected an artwork cache hit, got %+v err=%v", cached, err)
	}
}

func TestCoverEndpointRemembersFilesWithoutUsablePicture(t *testing.T) {
	root := t.TempDir()
	track := filepath.Join(root, "01.mp3")
	// Detected as picture frame, but not a JPEG/PNG the UI can decode.
	unsupported := append([]byte("GIF89a"), make([]byte, len(embeddedTestJPEG)-6)...)
	writeMP3WithPicture(t, track, unsupported)
	info, err := os.Stat(track)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	folder := lib.Folders[0]
	if folder.EmbeddedCoverPath == "" {
		t.Fatalf("picture frame not detected: %+v", folder)
	}
	api := &API{Library: lib, ArtworkCache: artwork.New(t.TempDir())}
	// The default cover stands in, so the UI stops asking.
	if res := coverRequest(t, api, folder.ID); res.Code != http.StatusFound || res.Header().Get("Location") != library.DefaultCover {
		t.Fatalf("status %d location %q", res.Code, res.Header().Get("Location"))
	}
	// Same file version (size, mtime) but now readable: the UI's retries
	// are answered from the failure memory instead of reading the NAS again.
	writeMP3WithPicture(t, track, embeddedTestJPEG)
	if err := os.Chtimes(track, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if res := coverRequest(t, api, folder.ID); res.Code != http.StatusFound {
		t.Fatalf("file was read again: status %d", res.Code)
	}
}

// One unreadable picture does not cost the folder its cover: the next
// track with a picture is used.
func TestCoverEndpointTriesTheNextTrackWithAPicture(t *testing.T) {
	root := t.TempDir()
	unsupported := append([]byte("GIF89a"), make([]byte, len(embeddedTestJPEG)-6)...)
	writeMP3WithPicture(t, filepath.Join(root, "01.mp3"), unsupported)
	writeMP3WithPicture(t, filepath.Join(root, "02.mp3"), embeddedTestJPEG)
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib, ArtworkCache: artwork.New(t.TempDir())}
	res := coverRequest(t, api, lib.Folders[0].ID)
	if res.Code != http.StatusOK || !bytes.Equal(res.Body.Bytes(), embeddedTestJPEG) {
		t.Fatalf("status %d, %d bytes", res.Code, res.Body.Len())
	}
}

func TestNASPartialPublisherReplacesOnlyRescannedFolders(t *testing.T) {
	local := library.Folder{ID: "local", Relative: "Lokal"}
	oldKept := library.Folder{ID: "nas-b", Source: "nas:x", Relative: "B", Name: "alt B"}
	oldReplaced := library.Folder{ID: "nas-a", Source: "nas:x", Relative: "A", Name: "alt A"}
	api := &API{Library: &library.Library{Root: "/music", Roots: []string{"/music"}, Folders: []library.Folder{local, oldReplaced, oldKept}}}
	publisher := &nasPartialPublisher{api: api, folders: map[string]library.Folder{}}
	publisher.add([]string{"/mnt/nas/x"}, []library.Folder{
		{ID: "nas-a", Source: "nas:x", Relative: "A", Name: "neu A"},
		{ID: "nas-c", Source: "nas:x", Relative: "C", Name: "neu C"},
	})
	lib := api.librarySnapshot()
	names := []string{}
	for _, folder := range lib.Folders {
		names = append(names, folder.ID+"="+folder.Name)
	}
	want := []string{"local=", "nas-a=neu A", "nas-b=alt B", "nas-c=neu C"}
	if len(names) != len(want) {
		t.Fatalf("folders=%v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("folders=%v want %v", names, want)
		}
	}
	if len(lib.Roots) != 2 || lib.Roots[1] != "/mnt/nas/x" {
		t.Fatalf("roots=%v", lib.Roots)
	}
}

func TestEmbeddedCoverPrefetchWaitsForRunningNASScan(t *testing.T) {
	root := t.TempDir()
	track := filepath.Join(root, "01.mp3")
	writeMP3WithPicture(t, track, embeddedTestJPEG)
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib, ArtworkCache: artwork.New(t.TempDir())}
	api.writeNASScan(func(status *NASScanStatus) { status.State = "scanning" })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { api.prefetchEmbeddedCovers(ctx); close(done) }()
	time.Sleep(100 * time.Millisecond)
	if generation := api.ArtworkCache.Generation(); generation != 0 {
		t.Fatalf("prefetch ran during a NAS scan (generation %d)", generation)
	}
	api.writeNASScan(func(status *NASScanStatus) { status.State = "complete" })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("prefetch did not finish after the scan")
	}
	if api.ArtworkCache.Generation() == 0 {
		t.Fatal("cover was not prefetched after the scan")
	}
}
