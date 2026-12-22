package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// maxArtifactBytes bounds a single download -- generous for a Pi-class
// release tarball (binaries + QML + web assets), but not unbounded, so a
// misconfigured/compromised manifest can't make the engine stream an
// arbitrarily large response onto a small root filesystem.
const maxArtifactBytes int64 = 512 << 20 // 512 MiB

// downloadStallTimeout aborts an HTTP download that delivers no byte for
// this long, including a server that never sends response headers. A
// stalled connection otherwise holds the update, and the touchscreen UI
// that is already stopped for it, until the 20-minute install context
// expires. Slow but progressing downloads are unaffected.
var downloadStallTimeout = 60 * time.Second

var errDownloadStalled = errors.New("download stalled")

// ProgressFunc reports copied and total bytes. total is 0 when the source
// does not expose a trustworthy size; callers must then show an
// indeterminate progress indicator instead of fabricating a percentage.
type ProgressFunc func(copied, total int64)

// Download keeps the simple call surface used by tests and existing callers.
func Download(ctx context.Context, sourceURL, destPath string) error {
	return DownloadWithProgress(ctx, sourceURL, destPath, nil)
}

// DownloadWithProgress fetches an artifact to destPath and optionally reports
// real byte progress for file:// and HTTP(S) sources with a known size.
func DownloadWithProgress(ctx context.Context, sourceURL, destPath string, progress ProgressFunc) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return err
	}
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer out.Close()

	copySource := func(src io.Reader, total int64, onData func()) error {
		if total > maxArtifactBytes {
			return fmt.Errorf("artifact exceeds %d byte limit", maxArtifactBytes)
		}
		if progress != nil {
			progress(0, total)
		}
		var copied int64
		buf := make([]byte, 64*1024)
		for {
			n, readErr := src.Read(buf)
			if n > 0 {
				if onData != nil {
					onData()
				}
				copied += int64(n)
				if copied > maxArtifactBytes {
					return fmt.Errorf("artifact exceeds %d byte limit", maxArtifactBytes)
				}
				if _, err := out.Write(buf[:n]); err != nil {
					return err
				}
				if progress != nil {
					progress(copied, total)
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}

	if strings.HasPrefix(sourceURL, "file://") {
		src, err := os.Open(strings.TrimPrefix(sourceURL, "file://"))
		if err != nil {
			return err
		}
		defer src.Close()
		var total int64
		if info, statErr := src.Stat(); statErr == nil {
			total = info.Size()
		}
		return copySource(src, total, nil)
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(downloadStallTimeout, func() {
		cancel(fmt.Errorf("%w: no data received for %s", errDownloadStalled, downloadStallTimeout))
	})
	defer stall.Stop()
	stalledCause := func(err error) error {
		if err != nil && errors.Is(context.Cause(ctx), errDownloadStalled) {
			return context.Cause(ctx)
		}
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return stalledCause(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", sourceURL, resp.StatusCode)
	}
	total := resp.ContentLength
	if total < 0 {
		total = 0
	}
	return stalledCause(copySource(resp.Body, total, func() { stall.Reset(downloadStallTimeout) }))
}

// VerifySHA256 hashes the file at path and compares it against the
// expected (lowercase or uppercase) hex digest, constant-time-insensitive
// since this isn't an authentication secret -- just data-integrity, same
// as scripts/install-go-librespot.sh's shell equivalent.
func VerifySHA256(path, expected string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", strings.ToLower(expected), actual)
	}
	return nil
}

// ExtractTarGz unpacks a .tar.gz archive into destDir, refusing anything
// that could escape it: absolute paths, ".." path segments, and symlinks
// (whose target could point anywhere) are all rejected outright rather
// than "sanitized" -- a manifest-supplied artifact is untrusted-enough
// content that "reject and fail the update" is the only safe response to
// a malformed entry, matching the same fail-closed posture as the SHA-256
// check above and the existing ZIP restore path in maintenance.go.
func ExtractTarGz(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()

	if err := os.MkdirAll(destDir, 0700); err != nil {
		return err
	}
	cleanDest := filepath.Clean(destDir)
	info, err := os.Lstat(cleanDest)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("extraction root is not a real directory")
	}
	entries, err := os.ReadDir(cleanDest)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("extraction root must be empty")
	}
	root, err := os.OpenRoot(cleanDest)
	if err != nil {
		return err
	}
	defer root.Close()
	var total int64
	var count int

	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			// Publish only an entirely extracted tree. Explicit runtime modes
			// prevent a restrictive calling umask from blocking service users.
			// The root remains private until every child directory is ready.
			if err := filepath.WalkDir(cleanDest, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if path != cleanDest && d.IsDir() {
					return os.Chmod(path, 0755)
				}
				return nil
			}); err != nil {
				return err
			}
			return os.Chmod(cleanDest, 0755)
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		count++
		if count > 10000 || header.Size < 0 || header.Size > maxArtifactBytes || total > 2*maxArtifactBytes-header.Size {
			return fmt.Errorf("artifact expansion limit exceeded")
		}
		total += header.Size
		if header.Typeflag == tar.TypeSymlink || header.Typeflag == tar.TypeLink {
			return fmt.Errorf("artifact contains a link entry %q, refusing to extract", header.Name)
		}
		name := strings.TrimSuffix(header.Name, "/")
		if name == "." || !fs.ValidPath(name) || strings.Contains(name, "\\") {
			return fmt.Errorf("unsafe artifact entry %q", header.Name)
		}
		target, err := filepath.Localize(name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(target, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := root.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return err
			}
			mode := header.FileInfo().Mode().Perm() &^ 0022
			out, err := root.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			written, copyErr := io.Copy(out, io.LimitReader(tr, maxArtifactBytes+1))
			if copyErr == nil && written != header.Size {
				copyErr = io.ErrUnexpectedEOF
			}
			if copyErr == nil {
				copyErr = out.Chmod(mode)
			}
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return fmt.Errorf("unsupported artifact entry type: %q", header.Name)
		}
	}
}
