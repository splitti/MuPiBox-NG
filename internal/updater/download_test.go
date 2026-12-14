package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDownloadFromFileURL(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.bin")
	if err := os.WriteFile(src, []byte("hello world"), 0644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst.bin")
	if err := Download(context.Background(), "file://"+src, dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "hello world" {
		t.Fatalf("unexpected downloaded content: %q err %v", data, err)
	}
}

func TestDownloadFromHTTPServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("artifact-bytes"))
	}))
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "dst.bin")
	if err := Download(context.Background(), server.URL, dst); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(dst)
	if string(data) != "artifact-bytes" {
		t.Fatalf("unexpected content: %q", data)
	}
}

func TestDownloadReportsRealProgress(t *testing.T) {
	payload := []byte("0123456789abcdef")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "16")
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	var seen []struct{ copied, total int64 }
	dst := filepath.Join(t.TempDir(), "dst.bin")
	err := DownloadWithProgress(context.Background(), server.URL, dst, func(copied, total int64) {
		seen = append(seen, struct{ copied, total int64 }{copied, total})
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) < 2 {
		t.Fatalf("expected progress callbacks, got %#v", seen)
	}
	last := seen[len(seen)-1]
	if last.copied != int64(len(payload)) || last.total != int64(len(payload)) {
		t.Fatalf("unexpected final progress: %#v", last)
	}
}

func TestDownloadRejectsNon200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "dst.bin")
	if err := Download(context.Background(), server.URL, dst); err == nil {
		t.Fatal("expected an error for a 404 response")
	}
}

func TestVerifySHA256(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.bin")
	if err := os.WriteFile(path, []byte("checksum me"), 0644); err != nil {
		t.Fatal(err)
	}
	sum := sha256Hex(t, path)
	if err := VerifySHA256(path, sum); err != nil {
		t.Fatalf("expected the correct checksum to be accepted: %v", err)
	}
	if err := VerifySHA256(path, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err == nil {
		t.Fatal("expected an incorrect checksum to be rejected")
	}
}

func sha256Hex(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func buildTarGz(t *testing.T, entries []tarEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		header := &tar.Header{Name: e.name, Typeflag: e.typeflag, Size: int64(len(e.body)), Mode: 0644, Linkname: e.linkname}
		if e.typeflag == tar.TypeDir {
			header.Mode = 0755
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

type tarEntry struct {
	name     string
	typeflag byte
	body     []byte
	linkname string
}

func TestExtractTarGzHappyPath(t *testing.T) {
	archive := buildTarGz(t, []tarEntry{
		{name: "bin/", typeflag: tar.TypeDir},
		{name: "bin/mupibox", typeflag: tar.TypeReg, body: []byte("binary-content")},
		{name: "ui/Main.qml", typeflag: tar.TypeReg, body: []byte("qml-content")},
	})
	dest := t.TempDir()
	if err := ExtractTarGz(archive, dest); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "bin", "mupibox"))
	if err != nil || string(data) != "binary-content" {
		t.Fatalf("unexpected extracted content: %q err %v", data, err)
	}
}

func TestExtractTarGzRejectsPathTraversal(t *testing.T) {
	archive := buildTarGz(t, []tarEntry{
		{name: "../../etc/passwd", typeflag: tar.TypeReg, body: []byte("pwned")},
	})
	dest := t.TempDir()
	if err := ExtractTarGz(archive, dest); err == nil {
		t.Fatal("expected a path-traversal entry to be rejected")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(dest)), "etc", "passwd")); !os.IsNotExist(err) {
		t.Fatal("path traversal entry must never be written to disk")
	}
}

func TestExtractTarGzRejectsAbsolutePath(t *testing.T) {
	archive := buildTarGz(t, []tarEntry{
		{name: "/etc/passwd", typeflag: tar.TypeReg, body: []byte("pwned")},
	})
	dest := t.TempDir()
	if err := ExtractTarGz(archive, dest); err == nil {
		t.Fatal("expected an absolute-path entry to be rejected")
	}
}

func TestExtractTarGzRejectsSymlinks(t *testing.T) {
	archive := buildTarGz(t, []tarEntry{
		{name: "evil-link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
	})
	dest := t.TempDir()
	if err := ExtractTarGz(archive, dest); err == nil {
		t.Fatal("expected a symlink entry to be rejected")
	}
}

// The child process has a private umask; do not change process-wide permissions
// in the test runner or any concurrent tests.
func TestExtractTarGzRestrictiveUmask(t *testing.T) {
	if os.Getenv("MUPI_TEST_EXTRACT_CHILD") == "1" {
		if err := ExtractTarGz(os.Getenv("MUPI_TEST_ARCHIVE"), os.Getenv("MUPI_TEST_DEST")); err != nil {
			t.Fatal(err)
		}
		return
	}
	archive := buildTarGz(t, []tarEntry{
		{name: "release/bin/mupibox", typeflag: tar.TypeReg, body: []byte("fixture")},
	})
	dest := filepath.Join(t.TempDir(), "staged")
	cmd := exec.Command("sh", "-c", `umask 077; exec "$@"`, "sh", os.Args[0], "-test.run=^TestExtractTarGzRestrictiveUmask$")
	cmd.Env = append(os.Environ(), "MUPI_TEST_EXTRACT_CHILD=1", "MUPI_TEST_ARCHIVE="+archive, "MUPI_TEST_DEST="+dest)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("extract child: %v: %s", err, output)
	}
	for path, mode := range map[string]os.FileMode{dest: 0755, filepath.Join(dest, "release"): 0755, filepath.Join(dest, "release/bin"): 0755, filepath.Join(dest, "release/bin/mupibox"): 0644} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%s: mode %o; want %o", path, st.Mode().Perm(), mode)
		}
	}
}

func TestExtractTarGzRejectsDuplicateFile(t *testing.T) {
	archive := buildTarGz(t, []tarEntry{
		{name: "same", typeflag: tar.TypeReg, body: []byte("first")},
		{name: "same", typeflag: tar.TypeReg, body: []byte("second")},
	})
	if err := ExtractTarGz(archive, t.TempDir()); err == nil {
		t.Fatal("duplicate file accepted")
	}
}

func TestExtractTarGzRejectsNonCanonicalMembers(t *testing.T) {
	for _, name := range []string{"folder/../safe", "folder/./safe", "folder//safe", "folder\\safe", "./safe"} {
		t.Run(name, func(t *testing.T) {
			archive := buildTarGz(t, []tarEntry{{name: name, typeflag: tar.TypeReg, body: []byte("fixture")}})
			if err := ExtractTarGz(archive, t.TempDir()); err == nil {
				t.Fatal("unsafe archive member accepted")
			}
		})
	}
}
