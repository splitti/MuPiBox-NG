package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

// NASScanStatus describes observed work, never an estimated percentage.
// Status is in memory only; a restart safely starts a new scan generation.
type NASScanStatus struct {
	State           string `json:"state"`           // idle|queued|scanning|complete|partial|error
	Phase           string `json:"phase,omitempty"` // local|nas|finalizing
	StartedAt       string `json:"started_at,omitempty"`
	FinishedAt      string `json:"finished_at,omitempty"`
	NASName         string `json:"nas_name,omitempty"`
	Path            string `json:"path,omitempty"`
	Directories     int64  `json:"directories"`
	Files           int64  `json:"files"`
	AudioFiles      int64  `json:"audio_files"`
	TagsQueued      int64  `json:"tags_queued"` // files whose tags were not cached yet
	TagsRead        int64  `json:"tags_read"`
	SourcesComplete int    `json:"sources_complete"`
	SourcesTotal    int    `json:"sources_total"`
	Errors          int    `json:"errors"`
	Error           string `json:"error,omitempty"`
}

type NASRuntimeStatus struct {
	Mounted     bool   `json:"mounted"`
	Desired     bool   `json:"desired"`
	MountPath   string `json:"mount_path,omitempty"`
	CurrentSSID string `json:"current_ssid,omitempty"`
	Error       string `json:"error,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

type nasMountView struct {
	store.NASMount
	PasswordSet bool                `json:"password_set"`
	Status      NASRuntimeStatus    `json:"status"`
	LocalCopy   NASLocalCopySummary `json:"local_copy"`
}

type nasSaveRequest struct {
	Name        string               `json:"name"`
	Protocol    string               `json:"protocol,omitempty"` // empty keeps the stored protocol
	URL         string               `json:"url,omitempty"`
	InsecureTLS *bool                `json:"insecure_tls,omitempty"`
	Server      string               `json:"server"`
	Share       string               `json:"share"`
	AuthMode    string               `json:"auth_mode"`
	Username    string               `json:"username,omitempty"`
	Domain      string               `json:"domain,omitempty"`
	Password    string               `json:"password,omitempty"`
	SSID        string               `json:"ssid,omitempty"`
	Enabled     bool                 `json:"enabled"`
	MediaPaths  []string             `json:"media_paths,omitempty"`
	LocalCopies []store.NASLocalCopy `json:"local_copies,omitempty"`
}

func (a *API) ensureNASRuntime() {
	a.nasInit.Do(func() {
		a.nasStatus = map[string]NASRuntimeStatus{}
		a.nasTrigger = make(chan struct{}, 1)
	})
}

func (a *API) nasRuntimeStatus(id string) NASRuntimeStatus {
	a.ensureNASRuntime()
	a.nasMu.RLock()
	defer a.nasMu.RUnlock()
	return a.nasStatus[id]
}

func (a *API) setNASRuntimeStatuses(values map[string]NASRuntimeStatus) {
	a.ensureNASRuntime()
	a.nasMu.Lock()
	a.nasStatus = values
	a.nasMu.Unlock()
}

func (a *API) nasScanSnapshot() NASScanStatus {
	a.ensureNASRuntime()
	a.nasMu.RLock()
	defer a.nasMu.RUnlock()
	value := a.nasScan
	if value.State == "" {
		value.State = "idle"
	}
	return value
}

func (a *API) writeNASScan(update func(*NASScanStatus)) {
	a.ensureNASRuntime()
	a.nasMu.Lock()
	update(&a.nasScan)
	a.nasMu.Unlock()
}

func (a *API) triggerNASReconcile(rescan bool) {
	a.ensureNASRuntime()
	if rescan {
		a.nasRescanRequested.Store(true)
		a.writeNASScan(func(status *NASScanStatus) {
			if status.State != "scanning" {
				status.State = "queued"
			}
		})
	}
	select {
	case a.nasTrigger <- struct{}{}:
	default:
	}
}

// StartNASManager is deliberately asynchronous. NAS availability can never
// become part of the interactive boot critical path.
func (a *API) StartNASManager(ctx context.Context) {
	if a.Store == nil || a.Connectivity == nil {
		return
	}
	a.ensureNASRuntime()
	// Preserve the original startup grace period: enqueue the first scan
	// without waking the manager before its 1.2s timer fires.
	a.nasRescanRequested.Store(true)
	a.writeNASScan(func(status *NASScanStatus) { status.State = "queued" })
	started := time.Now()
	go func() {
		timer := time.NewTimer(1200 * time.Millisecond)
		defer timer.Stop()
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		routeTicker := time.NewTicker(5 * time.Second)
		defer routeTicker.Stop()
		routes := make(map[string]smbRouteSnapshot)
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				a.recoverSMBRouteChanges(ctx, routes)
				a.reconcileNAS(ctx, routes)
				// Right after boot Wi-Fi is often not associated yet; waiting
				// for the 30 s tick delayed the NAS (and its index) by ~30 s.
				if time.Since(started) < nasBootRetryWindow && a.nasMountsPending() {
					timer.Reset(nasBootRetryInterval)
				}
			case <-routeTicker.C:
				if a.recoverSMBRouteChanges(ctx, routes) {
					a.reconcileNAS(ctx, routes)
				}
			case <-ticker.C:
				a.recoverSMBRouteChanges(ctx, routes)
				a.reconcileNAS(ctx, routes)
			case <-a.nasTrigger:
				a.reconcileNAS(ctx, routes)
			}
		}
	}()
}

const (
	nasBootRetryWindow   = 3 * time.Minute
	nasBootRetryInterval = 3 * time.Second
)

// nasMountsPending reports an enabled share that is not mounted yet.
func (a *API) nasMountsPending() bool {
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return false
	}
	for _, mount := range mounts {
		if !mount.Enabled {
			continue
		}
		if mounted, _ := connectivity.NASMounted(mount.ID); !mounted {
			return true
		}
	}
	return false
}

func (a *API) reconcileNAS(parent context.Context, routes map[string]smbRouteSnapshot) {
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		log.Printf("NAS: load configuration failed: %v", err)
		return
	}
	// Only SSID-restricted mounts need the current network name; skip the
	// wpa_cli probes entirely on boxes without NAS (this runs every 30 s).
	ssid := ""
	for _, mount := range mounts {
		if mount.SSID != "" {
			ssid = a.Connectivity.CurrentWiFiSSID(parent)
			break
		}
	}
	statuses := make(map[string]NASRuntimeStatus, len(mounts))
	changed := false
	if len(mounts) > 0 {
		a.maybePurgeNASTrash()
	}
	for _, mount := range mounts {
		previous := a.nasRuntimeStatus(mount.ID)
		path, _ := connectivity.NASMountPath(mount.ID)
		mounted, mountErr := connectivity.NASMounted(mount.ID)
		desired := mount.Enabled && (mount.SSID == "" || mount.SSID == ssid)
		status := NASRuntimeStatus{Mounted: mounted, Desired: desired, MountPath: path, CurrentSSID: ssid, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
		if mountErr != nil {
			status.Error = mountErr.Error()
		}
		if desired && !mounted {
			password := ""
			if mount.AuthMode != "guest" {
				var ok bool
				password, ok, err = a.Store.LoadNASPassword(mount.ID)
				if err != nil {
					status.Error = err.Error()
				} else if !ok {
					status.Error = "NAS password is not configured"
				}
			}
			if status.Error == "" {
				ctx, cancel := context.WithTimeout(parent, 22*time.Second)
				err = a.Connectivity.MountNAS(ctx, connectivity.NASMountRequest{
					ID: mount.ID, Protocol: mount.Protocol, URL: mount.URL, InsecureTLS: mount.InsecureTLS,
					Server: mount.Server, Share: mount.Share, Username: mount.Username,
					Domain: mount.Domain, Password: password, Guest: mount.AuthMode == "guest",
				})
				cancel()
				if err != nil {
					status.Error = err.Error()
				} else {
					status.Mounted = true
					changed = true
				}
			}
		} else if !desired && mounted {
			ctx, cancel := context.WithTimeout(parent, 17*time.Second)
			err = a.Connectivity.UnmountNAS(ctx, mount.ID)
			cancel()
			if err != nil {
				status.Error = err.Error()
			} else {
				status.Mounted = false
				changed = true
			}
		}
		if previous.Mounted != status.Mounted {
			changed = true
		}
		if status.Mounted {
			a.maybeScheduleNASLocalCopies(mount)
		}
		statuses[mount.ID] = status
	}
	a.setNASRuntimeStatuses(statuses)
	if changed || a.nasRescanRequested.Swap(false) {
		// Record new mount identities before a potentially lengthy media scan.
		a.observeSMBRoutes(parent, routes, false)
		if err := a.rescanNASLibrary(); err != nil {
			log.Printf("NAS: media rescan failed: %v", err)
		}
	}
}

func safeNASRelative(relative string) (string, error) {
	relative = strings.TrimSpace(strings.ReplaceAll(relative, "\\", "/"))
	if relative == "" || relative == "." {
		return "", nil
	}
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+relative)), "/")
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("path escapes NAS share")
	}
	return clean, nil
}

func nasPathWithinMount(id, relative string) (string, error) {
	root, err := connectivity.NASMountPath(id)
	if err != nil {
		return "", err
	}
	relative, err = safeNASRelative(relative)
	if err != nil {
		return "", err
	}
	target := filepath.Join(root, filepath.FromSlash(relative))
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes NAS share")
	}
	info, err := os.Stat(realTarget)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("NAS media path is not a directory")
	}
	return realTarget, nil
}

func (a *API) rescanNASLibrary() (scanError error) {
	started := time.Now().UTC()
	a.writeNASScan(func(status *NASScanStatus) {
		*status = NASScanStatus{State: "scanning", Phase: "preparing", StartedAt: started.Format(time.RFC3339)}
	})
	var failedSources int
	var firstSourceError string
	defer func() {
		a.writeNASScan(func(status *NASScanStatus) {
			status.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			status.Phase = ""
			status.Path = ""
			if scanError != nil {
				status.State = "error"
				status.Error = scanError.Error()
			} else if failedSources > 0 {
				status.State = "partial"
				status.Error = firstSourceError
			} else {
				status.State = "complete"
			}
			status.Errors = failedSources
		})
		done := a.nasScanSnapshot()
		log.Printf("NAS: media scan %s in %s: %d/%d sources, %d dirs, %d files, %d audio files, %d tags read, %d errors",
			done.State, time.Since(started).Round(100*time.Millisecond), done.SourcesComplete, done.SourcesTotal,
			done.Directories, done.Files, done.AudioFiles, done.TagsRead, done.Errors)
	}()
	current := a.librarySnapshot()
	if current == nil {
		return fmt.Errorf("library unavailable")
	}
	// The local library was already indexed during startup and gets its own
	// refresh on local file changes. Re-walking it on each NAS refresh would
	// waste work and (with many local files) delay NAS progress reporting.
	next := &library.Library{Root: current.Root, Roots: []string{current.Root}, Metadata: current.Metadata}
	for _, folder := range current.Folders {
		if folder.Source == "" {
			next.Folders = append(next.Folders, folder)
		}
	}
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return err
	}
	var sourcesTotal int
	for _, mount := range mounts {
		mounted, _ := connectivity.NASMounted(mount.ID)
		if mount.Enabled && mounted {
			sourcesTotal += len(mount.MediaPaths)
		}
	}
	a.writeNASScan(func(status *NASScanStatus) {
		status.Phase = "nas"
		status.SourcesTotal = sourcesTotal
	})
	// Completed folders become playable while the scan continues instead of
	// only after the whole share (possibly tens of thousands of files).
	partial := &nasPartialPublisher{api: a, folders: map[string]library.Folder{}}
	// After a boot, publish the index of the last complete scan right away:
	// every album is usable at once while the walk below only reconciles.
	a.publishNASIndexSnapshots(mounts, partial)
	type scannedSource struct {
		ref     string
		library *library.Library
	}
	var scanned []scannedSource
	for _, mount := range mounts {
		mounted, _ := connectivity.NASMounted(mount.ID)
		remoteAvailable := mount.Enabled && mounted
		if !remoteAvailable {
			continue
		}
		for _, relative := range mount.MediaPaths {
			a.writeNASScan(func(status *NASScanStatus) {
				status.NASName = mount.Name
				status.Path = relative
			})
			base := a.nasScanSnapshot()
			ref, _ := store.NASSourceRef(mount.ID, relative)
			external, scanErr := a.scanNASMediaSourceWithOptions(mount, relative, true, library.ScanOptions{Partial: partial.add, Previous: a.publishedSourceFolders(ref), Progress: func(p library.ScanProgress) {
				a.writeNASScan(func(status *NASScanStatus) {
					status.Directories = base.Directories + p.Directories
					status.Files = base.Files + p.Files
					status.AudioFiles = base.AudioFiles + p.AudioFiles
					status.TagsQueued = base.TagsQueued + p.TagsQueued
					status.TagsRead = base.TagsRead + p.TagsRead
					if relative == "" {
						status.Path = p.Path
					} else if p.Path == "." {
						status.Path = relative
					} else {
						status.Path = relative + "/" + p.Path
					}
				})
			}})
			if scanErr != nil {
				log.Printf("NAS %s: scan %q failed: %v", mount.ID, relative, scanErr)
				failedSources++
				if firstSourceError == "" {
					firstSourceError = scanErr.Error()
				}
			}
			if external != nil {
				next.Roots = append(next.Roots, external.Roots...)
				next.Folders = append(next.Folders, external.Folders...)
				if scanErr == nil {
					scanned = append(scanned, scannedSource{ref: ref, library: external})
				}
			}
			a.writeNASScan(func(status *NASScanStatus) {
				status.SourcesComplete++
				status.Errors = failedSources
			})
		}
	}
	a.writeNASScan(func(status *NASScanStatus) {
		status.Phase = "finalizing"
		status.Path = ""
	})
	a.libraryPublishMu.Lock()
	defer a.libraryPublishMu.Unlock()
	a.libraryMu.Lock()
	// A local-copy operation may have refreshed the local library while the
	// NAS was scanning. Preserve that newer local snapshot on publication.
	if latest := a.Library; latest != nil && latest != current {
		combined := &library.Library{Root: latest.Root, Roots: append([]string{latest.Root}, next.Roots[1:]...), Metadata: latest.Metadata}
		for _, folder := range latest.Folders {
			if folder.Source == "" {
				combined.Folders = append(combined.Folders, folder)
			}
		}
		for _, folder := range next.Folders {
			if folder.Source != "" {
				combined.Folders = append(combined.Folders, folder)
			}
		}
		next = combined
	}
	keepUSBFolders(next, a.Library)
	// The setting may have changed during the scan.
	library.ApplyTrackOrder(next.Folders)
	a.Library = next
	a.libraryMu.Unlock()
	if a.Player != nil {
		a.Player.SetLibrary(next)
	}
	for _, source := range scanned {
		a.saveNASIndexSnapshot(source.ref, source.library)
	}
	a.removeStaleNASIndexSnapshots(mounts)
	// The queue itself waits until this scan's status left "scanning".
	a.scheduleEmbeddedCoverPrefetch()
	a.runAutomaticTTSPreRendering(func(ctx context.Context) { a.registerLibrarySpeech(ctx) })
	return nil
}

// nasPartialPublisher merges folders reported during a NAS rescan into the
// published library. Folders of a previous scan stay visible until replaced
// (same deterministic ID) or until the final publication drops them.
type nasPartialPublisher struct {
	api     *API
	roots   []string
	folders map[string]library.Folder
}

// add is called from the library scan's housekeeping goroutine; one call at
// a time, and never after the scan returned.
func (p *nasPartialPublisher) add(roots []string, folders []library.Folder) {
	for _, root := range roots {
		if !slices.Contains(p.roots, root) {
			p.roots = append(p.roots, root)
		}
	}
	for _, folder := range folders {
		p.folders[folder.ID] = folder
	}
	a := p.api
	a.libraryPublishMu.Lock()
	defer a.libraryPublishMu.Unlock()
	a.libraryMu.Lock()
	latest := a.Library
	if latest == nil {
		a.libraryMu.Unlock()
		return
	}
	combined := &library.Library{Root: latest.Root, Roots: append([]string(nil), latest.Roots...), Metadata: latest.Metadata}
	for _, root := range p.roots {
		if !slices.Contains(combined.Roots, root) {
			combined.Roots = append(combined.Roots, root)
		}
	}
	combined.Folders = make([]library.Folder, 0, len(latest.Folders)+len(p.folders))
	for _, folder := range latest.Folders {
		if _, replaced := p.folders[folder.ID]; !replaced || folder.Source == "" {
			combined.Folders = append(combined.Folders, folder)
		}
	}
	for _, folder := range p.folders {
		combined.Folders = append(combined.Folders, folder)
	}
	library.SortFolders(combined.Folders)
	library.ApplyTrackOrder(combined.Folders)
	a.Library = combined
	a.libraryMu.Unlock()
	if a.Player != nil {
		a.Player.SetLibrary(combined)
	}
}

func normalizeNASFolderRelative(relative string) string {
	relative = filepath.ToSlash(strings.TrimSpace(relative))
	if relative == "." {
		return ""
	}
	return strings.TrimPrefix(relative, "./")
}

func (a *API) nasSourceTitle(sourceRef string) string {
	id, relative, err := store.ParseNASSourceRef(sourceRef)
	if err != nil {
		return "NAS"
	}
	if relative != "" {
		return filepath.Base(filepath.FromSlash(relative))
	}
	if a.Store != nil {
		if mounts, loadErr := a.Store.LoadNASMounts(); loadErr == nil {
			for _, mount := range mounts {
				if mount.ID == id && strings.TrimSpace(mount.Name) != "" {
					return mount.Name
				}
			}
		}
	}
	return "NAS"
}

// nasSourceFolders resolves a real selected root or a virtual parent folder.
// Virtual parents contain ONLY currently selected MediaPaths. This deliberately
// does not rely on stale index entries from an earlier NAS selection.
func (a *API) nasSourceFolders(sourceRef string) []library.Folder {
	lib := a.librarySnapshot()
	if lib == nil {
		return nil
	}
	if isUSBSource(sourceRef) {
		return usbFolders(lib, sourceRef)
	}
	id, relative, err := store.ParseNASSourceRef(sourceRef)
	if err != nil {
		return nil
	}
	matched := func(ref string) []library.Folder {
		var folders []library.Folder
		for _, folder := range lib.Folders {
			if folder.Source == ref {
				folders = append(folders, folder)
			}
		}
		return folders
	}
	// Tests and callers with an in-memory library but no NAS store still
	// support the original real-source lookup.
	if a.Store == nil {
		return matched(sourceRef)
	}
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return nil
	}
	for _, mount := range mounts {
		if mount.ID != id {
			continue
		}
		// An existing explicitly selected source retains its original folder
		// identity, relative paths and playback targets.
		for _, selected := range mount.MediaPaths {
			if selected == relative {
				return matched(sourceRef)
			}
		}
		// A parent acts as a filtered view of selected descendants. Never
		// enumerate directories or load files from its unselected siblings.
		var folders []library.Folder
		for _, selected := range mount.MediaPaths {
			if relative != "" && !strings.HasPrefix(selected, relative+"/") {
				continue
			}
			selectedRef, err := store.NASSourceRef(id, selected)
			if err != nil {
				continue
			}
			beneathParent := selected
			if relative != "" {
				beneathParent = strings.TrimPrefix(selected, relative+"/")
			}
			for _, folder := range matched(selectedRef) {
				view := folder
				view.Relative = filepath.ToSlash(filepath.Join(beneathParent, normalizeNASFolderRelative(folder.Relative)))
				folders = append(folders, view)
			}
		}
		return folders
	}
	return nil
}

func nasPreferredCover(folders []library.Folder) string {
	for _, folder := range folders {
		if folder.Cover != "" && folder.Cover != library.DefaultCover {
			return folder.Cover
		}
	}
	if len(folders) > 0 {
		return folders[0].Cover
	}
	return library.DefaultCover
}

func (a *API) nasLibraryItems(row HomeRowConfig) []HomeItem {
	language := a.boxLanguage()
	if _, _, err := store.ParseNASSourceRef(row.SourceRef); err != nil {
		return []HomeItem{}
	}
	folders := a.nasSourceFolders(row.SourceRef)
	if len(folders) == 0 {
		return []HomeItem{}
	}

	// A selected NAS folder with album subdirectories is one logical Home
	// item. Opening it reveals those subdirectories in the intermediate album
	// view instead of flattening "Das Dorf/Folge 1", "Folge 2", ... directly
	// onto Home.
	hasSubdirectories := false
	for _, folder := range folders {
		if normalizeNASFolderRelative(folder.Relative) != "" {
			hasSubdirectories = true
			break
		}
	}
	if hasSubdirectories {
		title := a.nasSourceTitle(row.SourceRef)
		return []HomeItem{{
			ID: title + ":" + row.SourceRef, Kind: "nas-folder", Title: title,
			Subtitle: albumCountLabel(language, len(folders)), Cover: nasPreferredCover(folders),
			Provider: "nas-library", OfflineAvailable: false,
			Capabilities: CapabilitiesForKind("nas-folder"),
			NASBrowse:    &NASBrowseTarget{SourceRef: row.SourceRef},
		}}
	}

	items := make([]HomeItem, 0, len(folders))
	for _, f := range folders {
		items = append(items, HomeItem{ID: f.ID, Kind: "local-folder", Title: f.Name, Subtitle: trackCountLabel(language, len(f.Tracks)), Cover: a.chosenFolderCover(f), ModifiedAt: f.ModifiedAt, ResumePolicy: "position", Provider: "nas-library", OfflineAvailable: false, Command: coreFolderCommand(f.ID), Capabilities: CapabilitiesForKind("local-folder"), SpeechSourceType: "library-folder", SpeechSourceRef: f.ID})
	}
	return items
}

type nasBrowseItem struct {
	ProviderType     string            `json:"provider_type"`
	ProviderID       string            `json:"provider_id"`
	ProviderURI      string            `json:"provider_uri,omitempty"`
	Name             string            `json:"name"`
	Subtitle         string            `json:"subtitle,omitempty"`
	Cover            string            `json:"cover,omitempty"`
	Capabilities     MediaCapabilities `json:"capabilities"`
	Command          *core.Command     `json:"command,omitempty"`
	SpeechSourceType string            `json:"speech_source_type,omitempty"`
	SpeechSourceRef  string            `json:"speech_source_ref,omitempty"`
	ModifiedAt       string            `json:"modified_at,omitempty"`
}

type nasBrowseResponse struct {
	ParentType string          `json:"parent_type"`
	ParentID   string          `json:"parent_id"`
	Items      []nasBrowseItem `json:"items"`
	Complete   bool            `json:"complete"`
	Total      int             `json:"total"`
}

func (a *API) nasBrowseChildren(sourceRef, relative string) (nasBrowseResponse, error) {
	return a.nasBrowseChildrenSorted(sourceRef, relative, "")
}

func (a *API) nasBrowseChildrenSorted(sourceRef, relative, mode string) (nasBrowseResponse, error) {
	language := a.boxLanguage()
	resp := nasBrowseResponse{ParentType: "nas-folder", ParentID: relative, Items: []nasBrowseItem{}, Complete: true}
	if _, _, err := store.ParseNASSourceRef(sourceRef); isUSBSource(sourceRef) {
		// Every way into a stick passes here, the older NAS route included.
		if !a.usbMediaVisible() {
			return resp, fmt.Errorf("USB medium not available")
		}
	} else if err != nil {
		return resp, err
	}
	clean, err := safeNASRelative(relative)
	if err != nil {
		return resp, err
	}
	folders := a.nasSourceFolders(sourceRef)
	if len(folders) == 0 {
		return resp, nil
	}

	byRelative := make(map[string]library.Folder, len(folders))
	for _, folder := range folders {
		byRelative[normalizeNASFolderRelative(folder.Relative)] = folder
	}

	children := []string{}
	seen := map[string]bool{}
	prefix := ""
	if clean != "" {
		prefix = clean + "/"
	}
	for _, folder := range folders {
		path := normalizeNASFolderRelative(folder.Relative)
		if path == clean {
			continue
		}
		rest := path
		if clean != "" {
			if !strings.HasPrefix(path, prefix) {
				continue
			}
			rest = strings.TrimPrefix(path, prefix)
		}
		if rest == "" {
			continue
		}
		segment := strings.SplitN(rest, "/", 2)[0]
		childPath := segment
		if clean != "" {
			childPath = clean + "/" + segment
		}
		if !seen[childPath] {
			seen[childPath] = true
			children = append(children, childPath)
		}
	}

	// Snapshot/scan order may differ: guarantee natural child ordering here.
	sort.SliceStable(children, func(i, j int) bool { return library.NaturalLess(children[i], children[j]) })

	// If this directory itself contains audio as well as subdirectories, keep
	// that directly-playable album visible as the first entry.
	if direct, ok := byRelative[clean]; ok && len(children) > 0 {
		cmd := coreFolderCommand(direct.ID)
		resp.Items = append(resp.Items, nasBrowseItem{
			ProviderType: "local-folder", ProviderID: direct.ID, ProviderURI: sourceRef,
			Name: direct.Name, Subtitle: trackCountLabel(language, len(direct.Tracks)), Cover: a.chosenFolderCover(direct), ModifiedAt: direct.ModifiedAt,
			Capabilities: CapabilitiesForKind("local-folder"), Command: &cmd,
			SpeechSourceType: "library-folder", SpeechSourceRef: direct.ID,
		})
	}

	for _, childPath := range children {
		direct, hasDirect := byRelative[childPath]
		childPrefix := childPath + "/"
		hasDeeper := false
		descendants := []library.Folder{}
		for _, folder := range folders {
			path := normalizeNASFolderRelative(folder.Relative)
			if path == childPath || strings.HasPrefix(path, childPrefix) {
				descendants = append(descendants, folder)
			}
			if strings.HasPrefix(path, childPrefix) {
				hasDeeper = true
			}
		}
		name := filepath.Base(filepath.FromSlash(childPath))
		if hasDeeper {
			resp.Items = append(resp.Items, nasBrowseItem{
				ProviderType: "nas-folder", ProviderID: childPath, ProviderURI: sourceRef,
				Name: name, Subtitle: albumCountLabel(language, len(descendants)), Cover: nasPreferredCover(descendants),
				ModifiedAt:   newestLibraryFolderModification(descendants),
				Capabilities: CapabilitiesForKind("nas-folder"),
			})
			continue
		}
		if hasDirect {
			cmd := coreFolderCommand(direct.ID)
			resp.Items = append(resp.Items, nasBrowseItem{
				ProviderType: "local-folder", ProviderID: direct.ID, ProviderURI: sourceRef,
				Name: direct.Name, Subtitle: trackCountLabel(language, len(direct.Tracks)), Cover: a.chosenFolderCover(direct), ModifiedAt: direct.ModifiedAt,
				Capabilities: CapabilitiesForKind("local-folder"), Command: &cmd,
				SpeechSourceType: "library-folder", SpeechSourceRef: direct.ID,
			})
		}
	}
	sortLibraryBrowseItems(resp.Items, mode)
	resp.Total = len(resp.Items)
	return resp, nil
}

// Kept tiny so NAS rows use exactly the same core folder action as local rows
// without duplicating player semantics.
func coreFolderCommand(folderID string) core.Command {
	return core.Command{Action: "folder", FolderID: folderID}
}

func findNASMount(mounts []store.NASMount, id string) (int, store.NASMount, bool) {
	for i, mount := range mounts {
		if mount.ID == id {
			return i, mount, true
		}
	}
	return -1, store.NASMount{}, false
}

func (a *API) nasViews() ([]nasMountView, error) {
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return nil, err
	}
	out := make([]nasMountView, 0, len(mounts))
	for _, mount := range mounts {
		_, passwordSet, loadErr := a.Store.LoadNASPassword(mount.ID)
		if loadErr != nil {
			return nil, loadErr
		}
		out = append(out, nasMountView{NASMount: mount, PasswordSet: passwordSet, Status: a.nasRuntimeStatus(mount.ID), LocalCopy: a.nasLocalCopySummary(mount)})
	}
	return out, nil
}

func (a *API) saveNASMount(id string, req nasSaveRequest) (store.NASMount, error) {
	a.nasMediaConfigMu.Lock()
	defer a.nasMediaConfigMu.Unlock()
	mounts, err := a.Store.LoadNASMounts()
	if err != nil {
		return store.NASMount{}, err
	}
	index, existing, found := findNASMount(mounts, id)
	if !found {
		index = len(mounts)
	}
	mount := store.NASMount{
		ID: id, Name: req.Name, Server: req.Server, Share: req.Share, AuthMode: req.AuthMode,
		Username: req.Username, Domain: req.Domain, SSID: req.SSID, Enabled: req.Enabled,
		MediaPaths: req.MediaPaths, LocalCopies: req.LocalCopies,
		MusicExcludePaths: existing.MusicExcludePaths,
	}
	if found {
		// Editing SMB credentials or music selections must not wipe the
		// independent photo-gallery directory configuration.
		mount.GalleryPaths = append([]string(nil), existing.GalleryPaths...)
		mount.GalleryPathsConfigured = existing.GalleryPathsConfigured
	}
	if found && req.LocalCopies == nil {
		mount.LocalCopies = append([]store.NASLocalCopy(nil), existing.LocalCopies...)
	}
	// Clients that only change media folders (or predate WebDAV) send no
	// protocol: keep the stored connection instead of turning it into SMB.
	mount.Protocol, mount.URL = req.Protocol, req.URL
	if req.InsecureTLS != nil {
		mount.InsecureTLS = *req.InsecureTLS
	}
	if found && strings.TrimSpace(req.Protocol) == "" {
		mount.Protocol, mount.URL = existing.Protocol, existing.URL
		if req.InsecureTLS == nil {
			mount.InsecureTLS = existing.InsecureTLS
		}
	}
	if err := store.ValidateNASMount(mount); err != nil {
		return store.NASMount{}, err
	}
	if mount.AuthMode != "guest" && req.Password == "" {
		_, passwordSet, loadErr := a.Store.LoadNASPassword(id)
		if loadErr != nil {
			return store.NASMount{}, loadErr
		}
		if !passwordSet {
			return store.NASMount{}, fmt.Errorf("NAS password is required")
		}
	}
	if found {
		normalized := mount
		store.NormalizeNASMount(&normalized)
		remountNeeded := existing.Protocol != normalized.Protocol || existing.URL != normalized.URL || existing.InsecureTLS != normalized.InsecureTLS ||
			existing.Server != normalized.Server || existing.Share != normalized.Share ||
			existing.AuthMode != normalized.AuthMode || existing.Username != normalized.Username || existing.Domain != normalized.Domain ||
			existing.SSID != normalized.SSID || existing.Enabled != normalized.Enabled || req.Password != ""
		if remountNeeded {
			if mounted, _ := connectivity.NASMounted(id); mounted {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				unmountErr := a.Connectivity.UnmountNAS(ctx, id)
				cancel()
				if unmountErr != nil {
					return store.NASMount{}, unmountErr
				}
			}
		}
	}
	if found {
		mounts[index] = mount
	} else {
		mounts = append(mounts, mount)
	}
	if err := a.Store.SaveNASMounts(mounts); err != nil {
		return store.NASMount{}, err
	}
	a.galleryForgetSources()
	if mount.AuthMode == "guest" {
		if err := a.Store.DeleteNASPassword(id); err != nil {
			return store.NASMount{}, err
		}
	} else if req.Password != "" {
		if err := a.Store.SaveNASPassword(id, req.Password); err != nil {
			return store.NASMount{}, err
		}
	}
	a.triggerNASReconcile(true)
	a.maybeScheduleNASLocalCopies(mount)
	return mount, nil
}

func (a *API) browseNAS(id, relative string) (map[string]any, error) {
	mounted, err := connectivity.NASMounted(id)
	if err != nil || !mounted {
		return nil, fmt.Errorf("NAS share is not mounted")
	}
	current, err := nasPathWithinMount(id, relative)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(current)
	if err != nil {
		return nil, err
	}
	mounts, loadErr := a.Store.LoadNASMounts()
	if loadErr != nil {
		return nil, loadErr
	}
	_, mount, ok := findNASMount(mounts, id)
	if !ok {
		return nil, fmt.Errorf("NAS share not found")
	}
	type directory struct {
		Name               string `json:"name"`
		Path               string `json:"path"`
		LocalCopyMode      string `json:"local_copy_mode,omitempty"`
		LocalCopyInherited bool   `json:"local_copy_inherited,omitempty"`
		LocalCopyState     string `json:"local_copy_state,omitempty"`
		LocalCopyProgress  int    `json:"local_copy_progress,omitempty"`
		LocalCopyBytes     int64  `json:"local_copy_bytes,omitempty"`
		LocalCopyTarget    string `json:"local_copy_target,omitempty"`
	}
	dirs := []directory{}
	cleanRelative, _ := safeNASRelative(relative)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		child := entry.Name()
		if cleanRelative != "" {
			child = cleanRelative + "/" + child
		}
		child = filepath.ToSlash(child)
		copyStatus, exact, inherited := a.nasLocalCopyStatusForPath(mount, child)
		mode := ""
		if exact || inherited {
			mode = copyStatus.Mode
		}
		dirs = append(dirs, directory{
			Name: entry.Name(), Path: child,
			LocalCopyMode: mode, LocalCopyInherited: inherited,
			LocalCopyState: copyStatus.State, LocalCopyProgress: copyStatus.Progress,
			LocalCopyBytes: copyStatus.LocalBytes, LocalCopyTarget: copyStatus.Target,
		})
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	rootCopy, rootExact, rootInherited := a.nasLocalCopyStatusForPath(mount, cleanRelative)
	rootMode := ""
	if rootExact || rootInherited {
		rootMode = rootCopy.Mode
	}
	return map[string]any{
		"path": cleanRelative, "directories": dirs,
		"local_copy_mode": rootMode, "local_copy_inherited": rootInherited,
		"local_copy_state": rootCopy.State, "local_copy_progress": rootCopy.Progress,
		"local_copy_bytes": rootCopy.LocalBytes, "local_copy_target": rootCopy.Target,
	}, nil
}

func (a *API) registerNASRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/nas/content/{source}/children", func(w http.ResponseWriter, r *http.Request) {
		result, err := a.nasBrowseChildren(r.PathValue("source"), r.URL.Query().Get("path"))
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /api/admin/nas", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil || a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("NAS management unavailable"))
			return
		}
		views, err := a.nasViews()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"mounts": views, "current_ssid": a.Connectivity.CurrentWiFiSSID(r.Context())})
	})
	mux.HandleFunc("POST /api/admin/nas", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var req nasSaveRequest
		if err := decode(w, r, &req); err != nil {
			problem(w, 400, err)
			return
		}
		id := "nas-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		mount, err := a.saveNASMount(id, req)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 201, mount)
	})
	mux.HandleFunc("PUT /api/admin/nas/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var req nasSaveRequest
		if err := decode(w, r, &req); err != nil {
			problem(w, 400, err)
			return
		}
		mounts, err := a.Store.LoadNASMounts()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if _, _, ok := findNASMount(mounts, r.PathValue("id")); !ok {
			problem(w, 404, fmt.Errorf("NAS share not found"))
			return
		}
		mount, err := a.saveNASMount(r.PathValue("id"), req)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, mount)
	})
	mux.HandleFunc("DELETE /api/admin/nas/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.nasMediaConfigMu.Lock()
		defer a.nasMediaConfigMu.Unlock()
		id := r.PathValue("id")
		mounts, err := a.Store.LoadNASMounts()
		if err != nil {
			problem(w, 500, err)
			return
		}
		index, _, ok := findNASMount(mounts, id)
		if !ok {
			problem(w, 404, fmt.Errorf("NAS share not found"))
			return
		}
		if mounted, _ := connectivity.NASMounted(id); mounted {
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			err = a.Connectivity.UnmountNAS(ctx, id)
			cancel()
			if err != nil {
				problem(w, 409, err)
				return
			}
		}
		mounts = append(mounts[:index], mounts[index+1:]...)
		if err = a.Store.SaveNASMounts(mounts); err != nil {
			problem(w, 500, err)
			return
		}
		a.galleryForgetSources()
		_ = a.Store.DeleteNASPassword(id)
		a.triggerNASReconcile(true)
		w.WriteHeader(http.StatusNoContent)
	})
	// Dedicated gallery selection: no credential rewrite and no music rescan.
	mux.HandleFunc("PUT /api/admin/nas/{id}/gallery-paths", func(w http.ResponseWriter, r *http.Request) {
		a.nasMediaConfigMu.Lock()
		defer a.nasMediaConfigMu.Unlock()
		if !a.requireAdminProtected(w, r) {
			return
		}
		var input struct {
			Paths []string `json:"paths"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		mounts, err := a.Store.LoadNASMounts()
		if err != nil {
			problem(w, 500, err)
			return
		}
		index, mount, found := findNASMount(mounts, r.PathValue("id"))
		if !found {
			http.NotFound(w, r)
			return
		}
		mount.GalleryPaths = input.Paths
		mount.GalleryPathsConfigured = true
		if err := store.ValidateNASMount(mount); err != nil {
			problem(w, 400, err)
			return
		}
		if mounted, err := connectivity.NASMounted(mount.ID); err != nil || !mounted {
			problem(w, 409, fmt.Errorf("NAS share is not mounted"))
			return
		}
		for _, folder := range mount.GalleryPaths {
			if _, err := nasPathWithinMount(mount.ID, folder); err != nil {
				problem(w, 400, fmt.Errorf("invalid or unavailable gallery folder %q", folder))
				return
			}
		}
		mounts[index] = mount
		if err := a.Store.SaveNASMounts(mounts); err != nil {
			problem(w, 500, err)
			return
		}
		a.galleryForgetSources()
		jsonResponse(w, 200, mount)
	})
	// Scanner exclusions do not rewrite credentials, music or gallery folders.
	mux.HandleFunc("PUT /api/admin/nas/{id}/music-exclusions", func(w http.ResponseWriter, r *http.Request) {
		a.nasMediaConfigMu.Lock()
		defer a.nasMediaConfigMu.Unlock()
		if !a.requireAdminProtected(w, r) {
			return
		}
		var input struct {
			Paths []string `json:"paths"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		for _, value := range input.Paths {
			if value == "" || value == "." || strings.HasPrefix(value, "/") ||
				strings.HasPrefix(value, "../") || strings.Contains(value, "/../") ||
				strings.Contains(value, "\\") || strings.ContainsRune(value, 0) {
				problem(w, 400, fmt.Errorf("invalid NAS music scan exclusion"))
				return
			}
		}
		mounts, err := a.Store.LoadNASMounts()
		if err != nil {
			problem(w, 500, err)
			return
		}
		index, mount, found := findNASMount(mounts, r.PathValue("id"))
		if !found {
			http.NotFound(w, r)
			return
		}
		mount.MusicExcludePaths = input.Paths
		if err := store.ValidateNASMount(mount); err != nil {
			problem(w, 400, err)
			return
		}
		if mounted, err := connectivity.NASMounted(mount.ID); err != nil || !mounted {
			problem(w, 409, fmt.Errorf("NAS share is not mounted"))
			return
		}
		for _, folder := range mount.MusicExcludePaths {
			if _, err := nasPathWithinMount(mount.ID, folder); err != nil {
				problem(w, 400, fmt.Errorf("invalid or unavailable exclusion folder %q", folder))
				return
			}
		}
		mounts[index] = mount
		if err := a.Store.SaveNASMounts(mounts); err != nil {
			problem(w, 500, err)
			return
		}
		a.triggerNASReconcile(true)
		jsonResponse(w, 200, mount)
	})
	mux.HandleFunc("GET /api/admin/nas/{id}/browse", func(w http.ResponseWriter, r *http.Request) {
		result, err := a.browseNAS(r.PathValue("id"), r.URL.Query().Get("path"))
		if err != nil {
			problem(w, 409, err)
			return
		}
		jsonResponse(w, 200, result)
	})
	a.registerNASTrashRoutes(mux)
	mux.HandleFunc("GET /api/admin/nas/{id}/local-copy/status", func(w http.ResponseWriter, r *http.Request) {
		mounts, err := a.Store.LoadNASMounts()
		if err != nil {
			problem(w, 500, err)
			return
		}
		_, mount, ok := findNASMount(mounts, r.PathValue("id"))
		if !ok {
			problem(w, 404, fmt.Errorf("NAS share not found"))
			return
		}
		jsonResponse(w, 200, a.nasLocalCopySummary(mount))
	})
	mux.HandleFunc("POST /api/admin/nas/{id}/local-copy", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Path        string `json:"path"`
			Mode        string `json:"mode"`
			DeleteLocal bool   `json:"delete_local,omitempty"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		mount, err := a.updateNASLocalCopy(r.PathValue("id"), input.Path, input.Mode, input.DeleteLocal)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"mount": mount, "local_copy": a.nasLocalCopySummary(mount)})
	})
	mux.HandleFunc("POST /api/admin/nas/{id}/local-copy/selected", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Mode string `json:"mode"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		mount, err := a.replaceNASLocalCopiesWithMediaPaths(r.PathValue("id"), input.Mode)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{"mount": mount, "local_copy": a.nasLocalCopySummary(mount)})
	})

	mux.HandleFunc("POST /api/admin/nas/{id}/local-copy/run", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Path string `json:"path,omitempty"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		mounts, err := a.Store.LoadNASMounts()
		if err != nil {
			problem(w, 500, err)
			return
		}
		_, mount, ok := findNASMount(mounts, r.PathValue("id"))
		if !ok {
			problem(w, 404, fmt.Errorf("NAS share not found"))
			return
		}
		clean, err := safeNASRelative(input.Path)
		if err != nil {
			problem(w, 400, err)
			return
		}
		if input.Path == "" {
			if copy, found := nasLocalCopyByPath(mount, ""); found {
				a.queueNASLocalCopy(mount, copy, true)
			} else {
				for _, copy := range mount.LocalCopies {
					a.queueNASLocalCopy(mount, copy, true)
				}
			}
		} else if copy, found := nasLocalCopyByPath(mount, clean); found {
			a.queueNASLocalCopy(mount, copy, true)
		} else {
			problem(w, 400, fmt.Errorf("folder is not configured for local copy"))
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{"scheduled": true})
	})
	mux.HandleFunc("GET /api/admin/nas/scan-status", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.nasScanSnapshot())
	})
	mux.HandleFunc("POST /api/admin/nas/rescan", func(w http.ResponseWriter, r *http.Request) {
		a.triggerNASReconcile(true)
		jsonResponse(w, http.StatusAccepted, map[string]bool{"scheduled": true})
	})
	mux.HandleFunc("GET /api/admin/nas/sources", func(w http.ResponseWriter, r *http.Request) {
		mounts, err := a.Store.LoadNASMounts()
		if err != nil {
			problem(w, 500, err)
			return
		}
		items := []map[string]any{}
		for _, mount := range mounts {
			status := a.nasRuntimeStatus(mount.ID)
			// Build selectable parents for every configured stream source,
			// including the share root. Only checked MediaPaths are indexed
			// and returned when a parent is used for playback.
			parents := map[string]bool{}
			explicit := map[string]bool{}
			for _, mediaPath := range mount.MediaPaths {
				explicit[mediaPath] = true
				parent := mediaPath
				for parent != "" {
					parent = filepath.ToSlash(filepath.Dir(parent))
					if parent == "." {
						parent = ""
					}
					parents[parent] = true
				}
			}
			paths := make([]string, 0, len(explicit)+len(parents))
			for relative := range explicit {
				paths = append(paths, relative)
			}
			for relative := range parents {
				if !explicit[relative] {
					paths = append(paths, relative)
				}
			}
			sort.Slice(paths, func(i, j int) bool {
				if paths[i] == "" {
					return true
				}
				if paths[j] == "" {
					return false
				}
				return paths[i] < paths[j]
			})
			for _, mediaPath := range paths {
				ref, refErr := store.NASSourceRef(mount.ID, mediaPath)
				if refErr != nil {
					continue
				}
				label := mount.Name
				if mediaPath != "" {
					label += " · " + mediaPath
				}
				virtual := !explicit[mediaPath]
				items = append(items, map[string]any{"ref": ref, "label": label, "nas_id": mount.ID, "nas_name": mount.Name, "path": mediaPath, "available": status.Mounted, "filtered_parent": virtual})
			}
		}
		jsonResponse(w, 200, map[string]any{"sources": items})
	})
}
