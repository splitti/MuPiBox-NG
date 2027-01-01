package server

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/classicmigration"
	"mupibox/internal/store"
)

const (
	maxRestoreSize int64 = 250 << 30
	// backupFormat 2 adds the files/* sections; older restores ignore them.
	backupFormat = 2
)

type backupManifest struct {
	Format        int       `json:"format"`
	CreatedAt     time.Time `json:"created_at"`
	Version       string    `json:"version"`
	IncludesMedia bool      `json:"includes_media"`
	ContentsOnly  bool      `json:"contents_only,omitempty"`
	Sections      []string  `json:"sections,omitempty"`
}

func (a *API) registerMaintenanceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/backup", a.downloadBackup)
	mux.HandleFunc("POST /api/admin/restore", a.restoreBackup)
	mux.HandleFunc("GET /api/admin/releases", a.listReleases)
	mux.HandleFunc("POST /api/admin/releases/switch", a.switchRelease)
}

type githubRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	PublishedAt time.Time `json:"published_at"`
	Prerelease  bool      `json:"prerelease"`
}

func (a *API) listReleases(w http.ResponseWriter, r *http.Request) {
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://api.github.com/repos/splitti/MuPiBox-NG/releases?per_page=30", nil)
	if err != nil {
		problem(w, 500, err)
		return
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "MuPiBox-NG/"+a.Version)
	response, err := (&http.Client{Timeout: 12 * time.Second}).Do(request)
	if err != nil {
		problem(w, 502, fmt.Errorf("load GitHub releases: %w", err))
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		problem(w, 502, fmt.Errorf("GitHub releases returned HTTP %d", response.StatusCode))
		return
	}
	var releases []githubRelease
	if err = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&releases); err != nil {
		problem(w, 502, err)
		return
	}
	_, rollbackErr := os.Stat("/var/lib/mupibox-ng/updates/previous-ref")
	jsonResponse(w, 200, map[string]any{"current_version": a.Version, "releases": releases, "rollback_available": rollbackErr == nil})
}

func (a *API) switchRelease(w http.ResponseWriter, r *http.Request) {
	if a.Connectivity == nil {
		problem(w, 503, errors.New("system agent unavailable"))
		return
	}
	var request struct {
		Target string `json:"target"`
	}
	if err := decode(w, r, &request); err != nil {
		problem(w, 400, err)
		return
	}
	if err := a.Connectivity.StartReleaseUpdate(r.Context(), request.Target); err != nil {
		problem(w, 502, err)
		return
	}
	jsonResponse(w, http.StatusAccepted, map[string]any{"started": true, "target": request.Target, "notice": "services will restart during the update"})
}

// backupSection is one group of user files outside the database. The same
// list drives the download and the restore, so both always agree on what a
// backup contains and where each file goes back to.
type backupSection struct {
	name   string
	prefix string // archive path prefix
	root   string
	flat   bool // only regular files directly inside root
	media  bool // only with include_media
	keep   func(name string) bool
	mode   os.FileMode
	// For sections with folders: which paths below root belong to it.
	only           func(relative string) bool
	skipUnreadable bool // leave out what this process may not read
}

// userStateFiles are the uploaded images and layouts kept next to the
// database (boot-splash.jpg is a derived symlink and is recreated).
var userStateFiles = map[string]bool{
	"custom-splash.jpg": true, "splash-designer.json": true, "splash-designer-background.jpg": true,
	"app-background-custom.jpg": true, "app-icon.png": true,
	"own-update.jpg": true, "own-goodbye.jpg": true, "own-battery.jpg": true,
	"oled-boot.png": true, "oled-idle.png": true, "oled-update.png": true, "oled-rest.png": true,
}

func (a *API) backupSections() []backupSection {
	var sections []backupSection
	if dir := strings.TrimSpace(a.SplashStateDir); dir != "" {
		sections = append(sections, backupSection{name: "state", prefix: "files/state/", root: dir, flat: true,
			keep: func(name string) bool { return userStateFiles[name] }, mode: 0640})
	}
	sections = append(sections, backupSection{name: "sounds", prefix: "files/sounds/", root: systemSoundDir, flat: true,
		keep: func(name string) bool { return strings.HasPrefix(name, "custom_") }, mode: 0664})
	// The artwork cache also holds uploaded covers (media overrides, radio
	// stations) under hashed names that cannot be told apart from fetched
	// provider covers, so the whole cache is kept.
	if a.ArtworkCache != nil && strings.TrimSpace(a.ArtworkCache.Dir) != "" {
		sections = append(sections, backupSection{name: "artwork", prefix: "files/artwork/", root: a.ArtworkCache.Dir, flat: true,
			keep: func(name string) bool { return !strings.HasPrefix(name, ".") && !strings.Contains(name, ".tmp-") }, mode: 0640})
	}
	if music := strings.TrimSpace(a.MusicDir); music != "" && filepath.Clean(music) != "." {
		sections = append(sections, backupSection{name: "media", prefix: "media/", root: filepath.Clean(music), media: true, mode: 0644})
	}
	sections = append(sections, backupSection{name: "offline_podcasts", prefix: "files/offline-podcasts/", root: a.podcastOfflineDir(), flat: true, media: true,
		keep: func(name string) bool { return !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, ".part") }, mode: 0640})
	return sections
}

// openBackupFile is replaced in tests to simulate read errors.
var openBackupFile = os.Open

// addZipFile opens the file before writing its header, so a file deleted
// meanwhile returns ErrNotExist without leaving an empty entry behind.
func addZipFile(archive *zip.Writer, name, source string, storeOnly bool) error {
	file, err := openBackupFile(source)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = name
	header.Method = zip.Deflate
	if storeOnly {
		header.Method = zip.Store
	}
	writer, err := archive.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, file)
	return err
}

func addBackupSection(archive *zip.Writer, section backupSection) error {
	root := filepath.Clean(section.root)
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(root, func(filePath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			// Removed while the backup runs: the file no longer exists, so
			// leaving it out keeps the archive consistent with the box.
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			if section.skipUnreadable && errors.Is(walkErr, os.ErrPermission) {
				log.Printf("backup: left out: %v", walkErr)
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			if section.flat && filePath != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || (section.keep != nil && !section.keep(entry.Name())) {
			return nil
		}
		relative, err := filepath.Rel(root, filePath)
		if err != nil || !filepath.IsLocal(relative) {
			return errors.New("backup path escaped its root")
		}
		if section.only != nil && !section.only(filepath.ToSlash(relative)) {
			return nil
		}
		err = addZipFile(archive, section.prefix+filepath.ToSlash(relative), filePath, section.name != "state")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if section.skipUnreadable && errors.Is(err, os.ErrPermission) {
			log.Printf("backup: left out: %v", err)
			return nil
		}
		return err
	})
}

func (a *API) downloadBackup(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		problem(w, 503, errors.New("persistent store unavailable"))
		return
	}
	// The archive holds the credentials of every linked service. Like the
	// routes behind requireAdminProtected it must not be handed to anyone
	// on the LAN while no Admin password exists.
	if _, protected, err := a.adminPasswordHash(); err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	} else if !protected {
		problem(w, http.StatusConflict, errors.New("set an Admin password before downloading a backup; it contains the credentials of linked services"))
		return
	}
	includeMedia := r.URL.Query().Get("include_media") == "true" || r.URL.Query().Get("include_media") == "1"
	contentsOnly := r.URL.Query().Get("contents_only") == "true" || r.URL.Query().Get("contents_only") == "1"
	tempDir, err := os.MkdirTemp("", "mupibox-backup-")
	if err != nil {
		problem(w, 500, err)
		return
	}
	defer os.RemoveAll(tempDir)
	database := filepath.Join(tempDir, "mupibox.db")
	if contentsOnly {
		err = a.Store.SnapshotContentOnly(database)
	} else {
		err = a.Store.Snapshot(database)
	}
	if err != nil {
		problem(w, 500, err)
		return
	}
	var sections []backupSection
	manifest := backupManifest{Format: backupFormat, CreatedAt: time.Now().UTC(), Version: a.Version, IncludesMedia: includeMedia, ContentsOnly: contentsOnly, Sections: []string{"database"}}
	for _, section := range a.backupSections() {
		if section.media && !includeMedia {
			continue
		}
		if contentsOnly && section.name != "artwork" && !section.media {
			continue
		}
		sections = append(sections, section)
		manifest.Sections = append(manifest.Sections, section.name)
	}
	prefix := "mupibox-backup-"
	if contentsOnly {
		prefix = "mupibox-inhalte-"
	}
	if !contentsOnly {
		// Contents may be passed on to other families. Apps, their data and
		// photos are not among them.
		manifest.Sections = append(manifest.Sections, "apps", "app_data", "themes", "integrations")
	}
	filename := prefix + time.Now().UTC().Format("20060102-150405") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(12 * time.Hour))
	archive := zip.NewWriter(w)
	manifestWriter, err := archive.Create("manifest.json")
	if err == nil {
		err = json.NewEncoder(manifestWriter).Encode(manifest)
	}
	if err == nil {
		err = addZipFile(archive, "database/mupibox.db", database, false)
	}
	for _, section := range sections {
		if err != nil {
			break
		}
		if err = addBackupSection(archive, section); err != nil {
			err = fmt.Errorf("%s: %w", section.name, err)
		}
	}
	if err == nil && !contentsOnly {
		err = a.addAppsToBackup(archive, includeMedia)
	}
	if err == nil {
		err = archive.Close()
	}
	if err != nil {
		log.Printf("backup download aborted: %v", err)
		// The 200 status is already on the wire. Aborting before the ZIP
		// central directory makes the browser report a failed download
		// instead of saving an archive that opens fine but lacks files.
		panic(http.ErrAbortHandler)
	}
}

const (
	restoreStagingPrefix = ".restore-"
	// restoreReserveBytes stays free on every filesystem a restore writes to.
	restoreReserveBytes = 256 << 20
)

// backupStagingRoot is where restore uploads are staged. They with media reach several GB, while /tmp is a
// RAM-backed tmpfs on DietPi (477 MB on a 1 GB Pi 4), so the data
// partition next to the pre-restore backups is used instead.
func (a *API) backupStagingRoot() (string, error) {
	root := strings.TrimSpace(a.BackupDir)
	if root == "" {
		return os.TempDir(), nil
	}
	if err := os.MkdirAll(root, 0750); err != nil {
		return "", err
	}
	return root, nil
}

// removeStaleStaging deletes staging directories a crashed or powered-off
// restore left behind; it runs under restoreMu, so none of them is in use.
func removeStaleStaging(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), restoreStagingPrefix) {
			_ = os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
}

var errInsufficientStorage = errors.New("not enough free storage")

func ensureFreeSpace(dir string, need uint64) error {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return err
	}
	free := stat.Bavail * uint64(stat.Bsize)
	if need+restoreReserveBytes > free {
		return fmt.Errorf("%w in %s: %d MB needed, %d MB free", errInsufficientStorage, dir, (need+restoreReserveBytes)>>20, free>>20)
	}
	return nil
}

func archiveDestination(root, name string) (string, error) {
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || !filepath.IsLocal(filepath.FromSlash(clean)) {
		return "", errors.New("invalid file path in backup")
	}
	destination := filepath.Join(root, filepath.FromSlash(clean))
	relative, err := filepath.Rel(root, destination)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("file path escaped its restore directory")
	}
	return destination, nil
}

func extractZipEntry(entry *zip.File, target string, limit int64) error {
	if entry.FileInfo().Mode()&os.ModeSymlink != 0 || !entry.FileInfo().Mode().IsRegular() {
		return errors.New("backup contains unsupported file type")
	}
	if entry.FileInfo().Size() > limit {
		return errors.New("backup entry is too large")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	source, err := entry.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	destination, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(destination, io.LimitReader(source, limit+1))
	closeErr := destination.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written > limit {
		return errors.New("backup entry exceeded size limit")
	}
	return nil
}

type restoreEntry struct {
	file    *zip.File
	section backupSection
	target  string
}

type restorePlan struct {
	database     *zip.File
	entries      []restoreEntry
	apps         appRestorePlan
	contentsOnly bool
}

// planRestore validates the whole archive before anything is changed:
// paths, entry types, the manifest format and which section every file
// belongs to.
func (a *API) planRestore(archive *zip.Reader, includeMedia bool) (restorePlan, error) {
	var plan restorePlan
	sections := a.backupSections()
	for _, entry := range archive.File {
		clean := path.Clean(entry.Name)
		if clean != entry.Name || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || strings.ContainsRune(clean, 0) {
			return plan, errors.New("backup contains an invalid path")
		}
		switch {
		case clean == "manifest.json":
			var manifest backupManifest
			reader, err := entry.Open()
			if err != nil {
				return plan, err
			}
			err = json.NewDecoder(io.LimitReader(reader, 1<<20)).Decode(&manifest)
			reader.Close()
			if err != nil {
				return plan, fmt.Errorf("backup manifest is unreadable: %w", err)
			}
			plan.contentsOnly = manifest.ContentsOnly
			if manifest.Format > backupFormat {
				return plan, fmt.Errorf("backup format %d was created by a newer MuPiBox version (%s); update this box first", manifest.Format, manifest.Version)
			}
		case clean == "database/mupibox.db":
			if plan.database != nil {
				return plan, errors.New("backup contains multiple databases")
			}
			plan.database = entry
		default:
			if plan.apps.add(entry, includeMedia) {
				continue
			}
			for _, section := range sections {
				relative, ok := strings.CutPrefix(clean, section.prefix)
				if !ok {
					continue
				}
				if section.media && !includeMedia {
					break
				}
				if entry.FileInfo().Mode()&os.ModeSymlink != 0 || !entry.FileInfo().Mode().IsRegular() {
					return plan, errors.New("backup contains unsupported file type")
				}
				if section.flat && (strings.Contains(relative, "/") || (section.keep != nil && !section.keep(relative))) {
					return plan, fmt.Errorf("backup contains an unexpected file %s", clean)
				}
				target, err := archiveDestination(section.root, relative)
				if err != nil {
					return plan, err
				}
				plan.entries = append(plan.entries, restoreEntry{file: entry, section: section, target: target})
				break
			}
		}
	}
	if plan.database == nil {
		return plan, errors.New("backup does not contain database/mupibox.db")
	}
	return plan, nil
}

// verifyRestoreArchive reads every entry that will be restored once, so a
// damaged archive (CRC mismatch, truncated data) is rejected before the
// database or any file is touched, and checks the free space of every
// target filesystem.
func verifyRestoreArchive(plan restorePlan, stagingDir string) error {
	need := map[string]uint64{stagingDir: plan.database.UncompressedSize64}
	files := []*zip.File{plan.database}
	for _, entry := range plan.entries {
		files = append(files, entry.file)
		need[entry.section.root] += entry.file.UncompressedSize64
	}
	if plan.apps.present {
		files = append(files, plan.apps.files()...)
		root := pluginAppManager().Root
		if err := os.MkdirAll(root, 0700); err != nil {
			return err
		}
		need[root] += plan.apps.expanded
		for _, list := range plan.apps.data {
			for _, item := range list {
				need[root] += item.file.UncompressedSize64
			}
		}
		if len(plan.apps.shared) > 0 {
			root = pluginSharedRoot()
			for _, list := range plan.apps.shared {
				for _, entry := range list {
					need[root] += entry.file.UncompressedSize64
				}
			}
		}
		if len(plan.apps.themes) > 0 {
			root = themePackManager().Root
			if err := os.MkdirAll(root, 0750); err != nil {
				return err
			}
			need[root] += plan.apps.themeBytes
		}
	}
	// Sum per filesystem: several roots usually share the data partition.
	perDevice := map[uint64]uint64{}
	deviceDir := map[uint64]string{}
	for dir, bytes := range need {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		var stat syscall.Stat_t
		if err := syscall.Stat(dir, &stat); err != nil {
			return err
		}
		perDevice[uint64(stat.Dev)] += bytes
		deviceDir[uint64(stat.Dev)] = dir
	}
	for _, entry := range plan.entries {
		if err := targetInsideRoot(entry.section.root, filepath.Dir(entry.target)); err != nil {
			return fmt.Errorf("%s: %w", entry.file.Name, err)
		}
	}
	for _, file := range files {
		reader, err := file.Open()
		if err != nil {
			return fmt.Errorf("backup is damaged (%s): %w", file.Name, err)
		}
		_, err = io.Copy(io.Discard, reader)
		reader.Close()
		if err != nil {
			return fmt.Errorf("backup is damaged (%s): %w", file.Name, err)
		}
	}
	for device, bytes := range perDevice {
		if err := ensureFreeSpace(deviceDir[device], bytes); err != nil {
			return err
		}
	}
	return nil
}

// targetInsideRoot rejects a target directory that a symlink below root
// redirects elsewhere (e.g. onto a mounted share). Directories that do not
// exist yet are checked through their nearest existing parent.
func targetInsideRoot(root, dir string) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	existing := dir
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		existing = parent
	}
	realDir, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return err
	}
	if relative, err := filepath.Rel(realRoot, realDir); err != nil || !filepath.IsLocal(relative) {
		return errors.New("target directory leaves the restore root")
	}
	return nil
}

// installRestoreEntry replaces one file atomically: the new content is
// written next to the target and renamed over it, so an interrupted restore
// never leaves a truncated file.
func installRestoreEntry(entry restoreEntry) error {
	dir := filepath.Dir(entry.target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if err := targetInsideRoot(entry.section.root, dir); err != nil {
		return fmt.Errorf("%s: %w", entry.file.Name, err)
	}
	source, err := entry.file.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	temporary, err := os.CreateTemp(dir, restoreStagingPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	size := int64(entry.file.UncompressedSize64)
	written, copyErr := io.Copy(temporary, io.LimitReader(source, size+1))
	closeErr := temporary.Close()
	switch {
	case copyErr != nil:
		return copyErr
	case closeErr != nil:
		return closeErr
	case written != size:
		return fmt.Errorf("%s: size mismatch", entry.file.Name)
	}
	if err = os.Chmod(temporary.Name(), entry.section.mode); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), entry.target)
}

// drainUpload reads the rest of a rejected upload, so the browser receives
// the error answer instead of a connection reset while it is still sending.
func drainUpload(r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
}

func restoreProblem(w http.ResponseWriter, status int, err error) {
	if errors.Is(err, errInsufficientStorage) || errors.Is(err, syscall.ENOSPC) {
		status = http.StatusInsufficientStorage
	}
	problem(w, status, err)
}

func (a *API) restoreBackup(w http.ResponseWriter, r *http.Request) {
	a.cppPolicyMu.Lock()
	defer a.cppPolicyMu.Unlock()
	if a.cppLabSelected() {
		problem(w, http.StatusConflict, errors.New("Switch Sendspin to Go before restoring a backup"))
		return
	}
	if a.Store == nil {
		problem(w, 503, errors.New("persistent store unavailable"))
		return
	}
	a.restoreMu.Lock()
	defer a.restoreMu.Unlock()
	// A new update cannot start before restoreMu is free again.
	if a.pluginUpdates.running() {
		drainUpload(r)
		a.pluginUpdatesIdle(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreSize)
	multipartReader, err := r.MultipartReader()
	if err != nil {
		problem(w, 400, errors.New("restore requires multipart/form-data"))
		return
	}
	stagingRoot, err := a.backupStagingRoot()
	if err != nil {
		problem(w, 500, err)
		return
	}
	if strings.TrimSpace(a.BackupDir) != "" {
		removeStaleStaging(stagingRoot)
	}
	if r.ContentLength > 0 {
		if err = ensureFreeSpace(stagingRoot, uint64(r.ContentLength)); err != nil {
			drainUpload(r)
			restoreProblem(w, 400, err)
			return
		}
	}
	tempDir, err := os.MkdirTemp(stagingRoot, restoreStagingPrefix)
	if err != nil {
		problem(w, 500, err)
		return
	}
	defer os.RemoveAll(tempDir)
	bundle := filepath.Join(tempDir, "backup.zip")
	found := false
	for {
		part, nextErr := multipartReader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			problem(w, 400, nextErr)
			return
		}
		if part.FormName() != "backup" {
			part.Close()
			continue
		}
		destination, openErr := os.OpenFile(bundle, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if openErr != nil {
			part.Close()
			problem(w, 500, openErr)
			return
		}
		written, copyErr := io.Copy(destination, io.LimitReader(part, maxRestoreSize+1))
		closeErr := destination.Close()
		part.Close()
		if copyErr != nil || closeErr != nil || written > maxRestoreSize {
			if copyErr == nil {
				copyErr = closeErr
			}
			if copyErr == nil {
				copyErr = errors.New("backup upload is too large")
			}
			drainUpload(r)
			restoreProblem(w, 400, copyErr)
			return
		}
		found = true
		break
	}
	if !found {
		problem(w, 400, errors.New("backup file is missing"))
		return
	}
	reader, err := zip.OpenReader(bundle)
	if err != nil {
		problem(w, 400, errors.New("backup is not a valid ZIP archive"))
		return
	}
	defer reader.Close()
	includeMedia := r.URL.Query().Get("include_media") == "true" || r.URL.Query().Get("include_media") == "1"
	var plan restorePlan
	var classicReport map[string]int
	if classicmigration.IsClassic(&reader.Reader) {
		for _, entry := range reader.File {
			if entry.Name == "manifest.json" || entry.Name == "database/mupibox.db" {
				problem(w, 400, errors.New("ambiguous Classic/NG archive"))
				return
			}
		}
		converted, readErr := classicmigration.Read(&reader.Reader)
		if readErr != nil {
			problem(w, 400, readErr)
			return
		}
		classicReport = converted.Report.Portable()
		if r.URL.Query().Get("classic_import") != "true" {
			jsonResponse(w, 200, map[string]any{"classic_preview": true, "report": classicReport})
			return
		}
		// Never restore Classic settings as NG settings. Build a fresh,
		// sanitized content database in staging; reuse the standard restore
		// checks, safety snapshot and media installation for the import.
		snapshot := filepath.Join(tempDir, "classic-content.db")
		if err = converted.WriteDatabase(filepath.Join(tempDir, "classic-work.db"), snapshot); err != nil {
			problem(w, 400, err)
			return
		}
		convertedZIP := filepath.Join(tempDir, "classic-content.zip")
		if err = classicmigration.WriteBackup(convertedZIP, snapshot, nil); err != nil {
			restoreProblem(w, 500, err)
			return
		}
		convertedReader, openErr := zip.OpenReader(convertedZIP)
		if openErr != nil {
			problem(w, 500, openErr)
			return
		}
		defer convertedReader.Close()
		plan, err = a.planRestore(&convertedReader.Reader, false)
		if err == nil && includeMedia && len(converted.Media) > 0 {
			var section *backupSection
			for _, candidate := range a.backupSections() {
				if candidate.name == "media" {
					section = &candidate
					break
				}
			}
			if section == nil {
				err = errors.New("local music directory is not configured")
			} else {
				for _, media := range converted.Media {
					target, targetErr := archiveDestination(section.root, media.Relative)
					if targetErr != nil {
						err = targetErr
						break
					}
					plan.entries = append(plan.entries, restoreEntry{file: media.Entry, section: *section, target: target})
				}
			}
		}
	} else {
		if r.URL.Query().Get("classic_import") == "true" {
			problem(w, 400, errors.New("expected a Classic backup"))
			return
		}
		plan, err = a.planRestore(&reader.Reader, includeMedia)
	}
	if err != nil {
		problem(w, 400, err)
		return
	}
	contentsOnly := plan.contentsOnly || r.URL.Query().Get("contents_only") == "true" || r.URL.Query().Get("contents_only") == "1"
	if contentsOnly {
		filtered := plan.entries[:0]
		for _, entry := range plan.entries {
			if entry.section.name == "artwork" || entry.section.media {
				filtered = append(filtered, entry)
			}
		}
		plan.entries = filtered
		plan.apps = appRestorePlan{}
	}
	if err = plan.apps.check(a.Version); err != nil {
		problem(w, 400, err)
		return
	}
	if err = verifyRestoreArchive(plan, tempDir); err != nil {
		restoreProblem(w, 400, err)
		return
	}
	database := filepath.Join(tempDir, "restore.db")
	if err = extractZipEntry(plan.database, database, 2<<30); err != nil {
		restoreProblem(w, 400, err)
		return
	}
	backupDir := a.BackupDir
	if strings.TrimSpace(backupDir) == "" {
		backupDir = filepath.Join(tempDir, "safety")
	}
	if err = os.MkdirAll(backupDir, 0750); err != nil {
		problem(w, 500, err)
		return
	}
	safety := filepath.Join(backupDir, "pre-restore-"+time.Now().UTC().Format("20060102-150405")+".db")
	// What was counted since the last write belongs into the safety copy, and
	// stays if only the contents are restored.
	a.flushParentalRuntime()
	a.flushSmartListening(time.Now())
	if err = a.Store.Snapshot(safety); err != nil {
		problem(w, 500, fmt.Errorf("create safety backup: %w", err))
		return
	}
	var children []keptChild
	if !contentsOnly {
		children = a.keepChildren(time.Now())
	}
	revert := func() {
		if err := a.swapDatabase(func() error { return a.Store.RestoreSnapshot(safety) }); err != nil {
			log.Printf("restore: cannot return to the state before: %v", err)
		}
	}
	// Continue with the import mode selected during archive validation.
	if contentsOnly {
		err = a.swapDatabase(func() error { return a.Store.RestoreContentSnapshot(database) })
	} else {
		err = a.swapDatabase(func() error { return a.Store.RestoreSnapshot(database) })
	}
	if err != nil {
		problem(w, 400, err)
		return
	}
	settings, ok, settingsErr := a.Store.LoadBoxSettings()
	if settingsErr != nil || !ok {
		revert()
		if settingsErr == nil {
			settingsErr = errors.New("restored backup has no box settings")
		}
		problem(w, 400, settingsErr)
		return
	}
	if settingsErr = store.ValidateBoxSettings(settings); settingsErr != nil {
		revert()
		problem(w, 400, fmt.Errorf("invalid restored settings: %w", settingsErr))
		return
	}
	if _, hostnameErr := a.Store.LoadAdditionalHostnames(); hostnameErr != nil {
		revert()
		problem(w, 400, fmt.Errorf("invalid restored additional hostnames: %w", hostnameErr))
		return
	}
	restored := map[string]int{}
	for done, entry := range plan.entries {
		if err = installRestoreEntry(entry); err != nil {
			revert()
			restoreProblem(w, 500, fmt.Errorf("restore stopped after %d of %d files; settings were reverted: %w", done, len(plan.entries), err))
			return
		}
		restored[entry.section.name]++
	}
	a.binMissingChildren(children)
	apps := a.restoreApps(&plan.apps)
	if includeMedia {
		if err = a.rescanLibrary(); err != nil {
			problem(w, 500, err)
			return
		}
	}
	if !contentsOnly && restored["state"] > 0 {
		if err = a.syncBootSplash(settings); err != nil {
			log.Printf("restore: boot splash not refreshed: %v", err)
		}
	}
	if !contentsOnly {
		a.applyTrackOrder(settings.Player.TrackOrder)
		a.TTS = TTSConfig{Enabled: settings.TTS.Enabled, Language: settings.TTS.Language, Provider: settings.TTS.Provider}
		a.Power = PowerConfig{IdleShutdownMinutes: settings.Power.IdleShutdownMinutes}
		if a.SpotifyAuth != nil {
			a.SpotifyAuth.SetClientID(settings.Providers.Spotify.ClientID)
			if secret, _, err := a.Store.LoadSpotifyClientSecret(); err == nil {
				a.SpotifyAuth.SetClientSecret(secret)
			}
		}
		// The lights and the switch for apps come with the backup.
		a.restartWLED(false)
		a.integrationsChanged()
		if err := a.clearAdminSessions(w, r); err != nil {
			problem(w, http.StatusInternalServerError, fmt.Errorf("could not revoke admin sessions: %w", err))
			return
		}
	}
	jsonResponse(w, 200, map[string]any{"restored": true, "media_files": restored["media"], "files": restored, "safety_backup": filepath.Base(safety), "login_required": !contentsOnly, "contents_only": contentsOnly, "classic_report": classicReport, "apps": apps})
}
