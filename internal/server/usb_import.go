package server

// Copying a stick into the own library is an explicit act of the admin. Only
// audio files and covers are copied, nothing is ever overwritten, and the
// stick is only read.
import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var usbImportImages = map[string]bool{".jpg": true, ".jpeg": true, ".png": true}

type usbImportStatus struct {
	ID      string `json:"id"`
	State   string `json:"state"` // copying, done, cancelled, error
	Copied  int    `json:"copied"`
	Total   int    `json:"total"`
	Skipped int    `json:"skipped"` // folders or files that could not be read
	Folder  string `json:"folder"`
	Error   string `json:"error,omitempty"`
}

// cancelUSBImport stops the copy of one medium; "" stops whatever runs.
func (a *API) cancelUSBImport(id string) {
	state := a.usbInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.importCancel != nil && (id == "" || state.importStatus.ID == id) {
		state.importCancel()
	}
}

func (a *API) usbImportSnapshot() *usbImportStatus {
	state := a.usbInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.importStatus.ID == "" {
		return nil
	}
	status := state.importStatus
	return &status
}

func (a *API) startUSBImport(id string) error {
	if strings.TrimSpace(a.MusicDir) == "" {
		return errors.New("local music library unavailable")
	}
	state := a.usbInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	entry := state.media[id]
	if entry == nil || entry.state != "ready" {
		return errors.New("this USB medium is not ready")
	}
	if state.importCancel != nil {
		return errors.New("an import is already running")
	}
	// The end of the ID keeps two sticks with the same name apart.
	folder := filepath.Join("USB", sanitizeNASLocalName(entry.medium.Label, "Stick")+" "+id[len(id)-4:])
	ctx, cancel := context.WithCancel(a.backgroundContext())
	state.importCancel = cancel
	state.importStatus = usbImportStatus{ID: id, State: "copying", Folder: filepath.ToSlash(folder)}
	a.runBackground(func(context.Context) {
		defer cancel()
		err := a.copyUSBMedium(ctx, id, folder)
		state.mu.Lock()
		state.importCancel = nil
		switch {
		case ctx.Err() != nil:
			state.importStatus.State = "cancelled"
		case err != nil:
			state.importStatus.State, state.importStatus.Error = "error", err.Error()
			log.Printf("USB import: %v", err)
		default:
			state.importStatus.State = "done"
		}
		copied := state.importStatus.Copied
		state.mu.Unlock()
		if copied > 0 {
			if err := a.rescanLibrary(); err != nil {
				log.Printf("USB import: rescan: %v", err)
			}
		}
	})
	return nil
}

func (a *API) copyUSBMedium(ctx context.Context, id, folder string) error {
	source := filepath.Join(usbMountRoot, id)
	if mounted, err := usbIsMounted(id); err != nil || !mounted {
		return errors.New("USB medium disappeared")
	}
	src, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer src.Close()
	music, err := os.OpenRoot(a.MusicDir)
	if err != nil {
		return err
	}
	defer music.Close()
	dst, err := nasOpenDir(music, folder, true)
	if err != nil {
		return err
	}
	defer dst.Close()
	tasks, total, unreadable, err := collectUSBImport(ctx, src, dst, source, filepath.Join(a.MusicDir, folder))
	if err != nil {
		return err
	}
	if err := ensureNASLocalCapacity(a.MusicDir, total); err != nil {
		return errors.New("not enough free storage for this stick")
	}
	state := &a.usb
	state.mu.Lock()
	state.importStatus.Total, state.importStatus.Skipped = len(tasks), unreadable
	state.mu.Unlock()
	for _, task := range tasks {
		if err := copyNASLocalFileAt(ctx, src, dst, task); err != nil {
			return err
		}
		state.mu.Lock()
		state.importStatus.Copied++
		state.mu.Unlock()
	}
	return nil
}

// collectUSBImport lists what is to copy. A folder nobody but root may read
// (lost+found on ext4) or a damaged one is counted and left out; it must not
// end the whole import.
func collectUSBImport(ctx context.Context, src, dst *os.Root, source, target string) (tasks []nasLocalCopyTask, total int64, unreadable int, err error) {
	entries := 0
	err = fs.WalkDir(src.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entries++; entries > usbMaxEntries || len(tasks) >= usbMaxAudioFiles {
			return errors.New("too many files for one import")
		}
		if walkErr != nil {
			if path == "." || entry == nil {
				return walkErr
			}
			unreadable++
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if path == "." {
			return nil
		}
		hidden := strings.HasPrefix(entry.Name(), ".")
		if entry.IsDir() {
			if hidden || strings.Count(path, "/") >= usbMaxDepth {
				return fs.SkipDir
			}
			return nil
		}
		extension := strings.ToLower(filepath.Ext(entry.Name()))
		if hidden || !entry.Type().IsRegular() || !localUploadAudioExtensions[extension] && !usbImportImages[extension] {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			unreadable++
			return nil
		}
		relative, err := filepath.Localize(path)
		if err != nil {
			unreadable++
			return nil
		}
		if parent, err := nasOpenDir(dst, filepath.Dir(relative), false); err == nil {
			_, err = parent.Lstat(filepath.Base(relative))
			parent.Close()
			if err == nil {
				return nil // already there, whatever it contains
			}
		}
		total += info.Size()
		tasks = append(tasks, nasLocalCopyTask{Source: filepath.Join(source, relative), Target: filepath.Join(target, relative),
			SourceRoot: source, TargetRoot: target, Relative: relative, Size: info.Size(), Mod: info.ModTime()})
		return nil
	})
	return tasks, total, unreadable, err
}

func (a *API) registerUSBImportRoutes(mux *http.ServeMux, answer func(http.ResponseWriter)) {
	mux.HandleFunc("POST /api/admin/usb-media/known/{id}/import", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		if err := a.startUSBImport(r.PathValue("id")); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		answer(w)
	})
	mux.HandleFunc("DELETE /api/admin/usb-media/import", func(w http.ResponseWriter, _ *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		a.cancelUSBImport("")
		answer(w)
	})
}
