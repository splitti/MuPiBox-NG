package server

// The local library file manager exposes physical media files only to authenticated
// administrators. It never traverses NAS mounts or follows filesystem symlinks.
import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

type localMediaEntry struct {
	Name             string `json:"name"`
	Path             string `json:"path"`
	Kind             string `json:"kind"`
	Size             int64  `json:"size,omitempty"`
	Protected        bool   `json:"protected,omitempty"`
	ProtectionReason string `json:"protection_reason,omitempty"`
	CopiedFromNAS    bool   `json:"copied_from_nas,omitempty"`
}

func localMediaPathWithin(path, parent string) bool {
	return path == parent || strings.HasPrefix(path, parent+"/")
}

func localMediaSafeRelative(raw string, allowRoot bool) (string, error) {
	if len(raw) > 1024 || strings.ContainsAny(raw, "\\\x00\r\n") || strings.HasPrefix(raw, "/") {
		return "", errors.New("ungültiger lokaler Medienpfad")
	}
	if raw == "" && allowRoot {
		return "", nil
	}
	if raw == "" {
		return "", errors.New("der Medien-Hauptordner darf nicht gelöscht werden")
	}
	for _, part := range strings.Split(raw, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", errors.New("ungültiger oder geschützter Medienpfad")
		}
	}
	return raw, nil
}

func (a *API) openLocalMediaRoot(raw string, allowRoot bool) (*os.File, string, error) {
	relative, err := localMediaSafeRelative(raw, allowRoot)
	if err != nil {
		return nil, "", err
	}
	lib := a.librarySnapshot()
	if lib == nil || lib.Root == "" {
		return nil, "", errors.New("lokale Bibliothek nicht verfügbar")
	}
	root, err := os.Open(lib.Root)
	return root, relative, err
}

// A synced subtree or any ancestor of it must never be deleted: otherwise
// the next NAS scan would restore the files. Active one-time copy jobs are
// also protected. One-time copies may be edited after the initial copy.
func (a *API) localMediaCopyProtection(relative string) (protected bool, reason string, copied bool, err error) {
	mounts, err := a.localMediaMounts()
	if err != nil {
		return false, "", false, err
	}
	protected, reason, copied = a.localMediaProtection(relative, mounts)
	return
}

func (a *API) localMediaMounts() ([]store.NASMount, error) {
	if a.Store == nil {
		return nil, nil
	}
	return a.Store.LoadNASMounts()
}

func (a *API) localMediaProtection(relative string, mounts []store.NASMount) (protected bool, reason string, copied bool) {
	// Treat case variants conservatively on case-insensitive media volumes.
	relative = strings.ToLower(relative)
	for _, mount := range mounts {
		for _, copy := range mount.LocalCopies {
			target := strings.ToLower(filepath.ToSlash(filepath.Clean(copy.Target)))
			if target == "." || target == "" {
				continue
			}
			inside := localMediaPathWithin(relative, target)
			ancestor := localMediaPathWithin(target, relative)
			if !inside && !ancestor {
				continue
			}
			if copy.Mode == "sync" {
				return true, fmt.Sprintf("Mit NAS „%s“ synchronisiert. Zuerst die NAS-Synchronisierung deaktivieren.", mount.Name), true
			}
			status, ok := a.nasLocalCopyJob(mount.ID, copy.Path)
			if ok && (status.State == "queued" || status.State == "scanning" || status.State == "copying") {
				return true, "NAS-Kopiervorgang läuft. Bitte nach Abschluss erneut versuchen.", true
			}
			// The one-time copy's root and ancestors contain its sync manifest;
			// removing them would leave the configured source pointing nowhere.
			if ancestor {
				return true, "NAS-Kopie ist noch konfiguriert. Zuerst die Kopierzuordnung entfernen.", true
			}
			copied = true
		}
	}
	return false, "", copied
}

func (a *API) stopLocalMediaIfPlaying(path string) error {
	if a.Player == nil {
		return nil
	}
	st := a.Player.Status()
	if st.Index < 0 || st.Index >= len(st.Queue) {
		return nil
	}
	current := st.Queue[st.Index].Path
	if current == "" {
		return nil
	}
	current = filepath.Clean(current)
	target := filepath.Clean(path)
	if current == target || strings.HasPrefix(current, target+string(os.PathSeparator)) {
		return a.Player.Execute(core.Command{Action: "stop"})
	}
	return nil
}

func (a *API) registerLocalMediaFilesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/library/local-files", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		root, relative, err := a.openLocalMediaRoot(r.URL.Query().Get("path"), true)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		defer root.Close()
		directory, err := openLocalMediaDirectory(root, filepath.Join(".", relative))
		if err != nil {
			problem(w, http.StatusBadRequest, fmt.Errorf("Medienordner nicht verfügbar: %w", err))
			return
		}
		defer directory.Close()
		entries, err := directory.Readdirnames(10001)
		if err != nil && !errors.Is(err, io.EOF) {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if len(entries) > 10000 {
			problem(w, http.StatusConflict, errors.New("Zu viele Einträge im Medienordner"))
			return
		}
		mounts, err := a.localMediaMounts()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		list := make([]localMediaEntry, 0, len(entries))
		for _, name := range entries {
			if _, err := localMediaSafeRelative(name, false); err != nil {
				continue
			}
			info, err := statLocalMediaEntry(directory, name)
			if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
				continue
			}
			child := filepath.ToSlash(filepath.Join(relative, name))
			protected, reason, copied := a.localMediaProtection(child, mounts)
			item := localMediaEntry{Name: name, Path: child, Size: info.Size(),
				Protected: protected, ProtectionReason: reason, CopiedFromNAS: copied}
			if info.IsDir() {
				item.Kind = "folder"
				item.Size = 0
			} else {
				item.Kind = "file"
			}
			list = append(list, item)
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Kind != list[j].Kind {
				return list[i].Kind == "folder"
			}
			return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
		})
		jsonResponse(w, http.StatusOK, map[string]any{"path": relative, "items": list})
	})
	mux.HandleFunc("DELETE /api/admin/library/local-files", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var request struct {
			Confirm string `json:"confirm"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if request.Confirm != "DELETE" {
			problem(w, http.StatusBadRequest, errors.New("explizite Löschbestätigung fehlt"))
			return
		}
		a.deleteLocalMediaAndRespond(w, r.URL.Query().Get("path"))
	})
}

func (a *API) deleteLocalMediaAndRespond(w http.ResponseWriter, path string) {
	root, relative, err := a.openLocalMediaRoot(path, false)
	if err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	defer root.Close()
	a.nasMediaConfigMu.Lock()
	if !a.nasMediaWrites.TryLock() {
		a.nasMediaConfigMu.Unlock()
		problem(w, http.StatusConflict, errors.New("NAS-Kopiervorgang läuft. Bitte nach Abschluss erneut versuchen."))
		return
	}
	removed, err := func() (int, error) {
		defer a.nasMediaConfigMu.Unlock()
		defer a.nasMediaWrites.Unlock()
		protected, reason, _, err := a.localMediaCopyProtection(relative)
		if err != nil {
			return 0, err
		}
		if protected {
			return 0, errors.New(reason)
		}
		return removeLocalMedia(root, relative, func() error {
			return a.stopLocalMediaIfPlaying(filepath.Join(root.Name(), relative))
		})
	}()
	if removed == 0 && err != nil {
		problem(w, http.StatusConflict, err)
		return
	}
	warning := ""
	if err != nil {
		warning = fmt.Sprintf("Löschung teilweise abgeschlossen (%d Einträge entfernt). Verbliebene Dateien prüfen: %v", removed, err)
	}
	if scanErr := a.rescanLibrary(); scanErr != nil {
		if warning != "" {
			warning += " "
		}
		warning += "Lokale Dateien wurden entfernt, aber die Bibliothek konnte nicht aktualisiert werden. Bibliothek erneut einlesen."
	}
	jsonResponse(w, http.StatusOK, map[string]any{"deleted": err == nil, "path": relative, "removed": removed, "warning": warning})
}
