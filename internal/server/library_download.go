package server

import (
	"archive/zip"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// Parents download an album folder as ZIP, or a single file. Only the local
// library: every path is opened without following links or leaving its mount.

const (
	downloadFileLimit  = 10000
	downloadDepthLimit = 16
)

type downloadFile struct {
	Path string // relative to the library root
	Size int64
}

// downloadFiles lists the regular, visible files below a folder, or the one
// file itself.
func downloadFiles(root *os.File, relative string) ([]downloadFile, error) {
	entry, err := openLocalMediaAt(root, filepath.FromSlash(relative), unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer entry.Close()
	info, err := entry.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() {
		return []downloadFile{{relative, info.Size()}}, nil
	}
	var files []downloadFile
	var walk func(dir *os.File, prefix string, depth int) error
	walk = func(dir *os.File, prefix string, depth int) error {
		names, err := dir.Readdirnames(downloadFileLimit + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		slices.Sort(names)
		for _, name := range names {
			if _, err := localMediaSafeRelative(name, false); err != nil {
				continue // hidden or unusable names stay on the box
			}
			child, err := openLocalMediaAt(dir, name, unix.O_RDONLY|unix.O_NONBLOCK)
			if err != nil {
				continue // links, other mounts and special files
			}
			info, err := child.Stat()
			switch {
			case err != nil:
			case info.Mode().IsRegular():
				files = append(files, downloadFile{path.Join(prefix, name), info.Size()})
			case info.IsDir() && depth < downloadDepthLimit:
				err = walk(child, path.Join(prefix, name), depth+1)
			}
			child.Close()
			if err != nil {
				return err
			}
			if len(files) > downloadFileLimit {
				return errors.New("too many files for one download")
			}
		}
		return nil
	}
	if !info.IsDir() {
		return nil, errors.New("not a file or folder")
	}
	return files, walk(entry, relative, 0)
}

func copyDownload(w io.Writer, root *os.File, file downloadFile) error {
	in, err := openLocalMediaAt(root, filepath.FromSlash(file.Path), unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.CopyN(w, in, file.Size)
	return err
}

func (a *API) registerLibraryDownloadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/library/download", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		root, relative, err := a.openLocalMediaRoot(r.URL.Query().Get("path"), false)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		defer root.Close()
		files, err := downloadFiles(root, relative)
		if err != nil || len(files) == 0 {
			problem(w, http.StatusNotFound, errors.New("Medium nicht mehr vorhanden"))
			return
		}
		single := len(files) == 1 && files[0].Path == relative
		name := path.Base(relative)
		if !single {
			name += ".zip"
		}
		if r.URL.Query().Get("info") != "" {
			var size int64
			for _, f := range files {
				size += f.Size
			}
			jsonResponse(w, http.StatusOK, map[string]any{"name": name, "files": len(files), "bytes": size})
			return
		}
		if !a.downloadBusy.CompareAndSwap(false, true) {
			problem(w, http.StatusConflict, errors.New("Es läuft schon ein Download"))
			return
		}
		defer a.downloadBusy.Store(false)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Content-Type", "application/octet-stream")
		if single {
			_ = copyDownload(w, root, files[0])
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		archive := zip.NewWriter(w)
		for _, f := range files {
			// Audio does not compress: storing keeps the Pi free for playback.
			out, err := archive.CreateHeader(&zip.FileHeader{Name: path.Join(path.Base(relative), f.Path[len(relative)+1:]), Method: zip.Store, Modified: time.Now()})
			if err == nil {
				err = copyDownload(out, root, f)
			}
			if err != nil || r.Context().Err() != nil {
				// A broken transfer must not look like a complete archive.
				panic(http.ErrAbortHandler)
			}
		}
		if err := archive.Close(); err != nil {
			panic(http.ErrAbortHandler)
		}
	})
}
