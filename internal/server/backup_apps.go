package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"slices"
	"sort"
	"strings"

	"mupibox/internal/pluginapps"
	"mupibox/internal/themepacks"
)

// Community apps and themes travel as packages and come back through the same
// checks as an upload. They are never copied into place as single files. The
// archive format number stays the same: older versions ignore these paths.
const (
	backupAppsPrefix        = "files/apps/"
	backupAppsIndex         = backupAppsPrefix + "index.json"
	backupAppPackages       = backupAppsPrefix + "packages/"
	backupAppData           = backupAppsPrefix + "data/"
	backupAppShared         = backupAppsPrefix + "shared/"
	backupThemesPrefix      = "files/themes/"
	backupIntegrations      = "files/integrations/"
	backupHomeAssistant     = backupIntegrations + "homeassistant.json"
	backupLinks             = backupIntegrations + "links.json"
	backupAppExtension      = ".mupiapp"
	backupThemeExtension    = ".mupitheme"
	backupAppsSchema        = 1
	maxBackupAppsIndex      = 1 << 20
	maxBackupAppsListed     = 1000
	maxBackupIntegrationRaw = 256 << 10
	// All an app may store, plus the two files of its admin page.
	maxBackupDataFiles = pluginapps.MaxAppStorageKeys + 2 + pluginapps.MaxPhotoCount
)

type backupApp struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Package bool   `json:"package"` // false: only its data is in the backup
	// Set only if parents changed the defaults.
	Settings  *pluginapps.Presentation   `json:"settings,omitempty"`
	StatusBar *pluginapps.StatusBarGrant `json:"status_bar,omitempty"`
}

type backupAppIndex struct {
	Schema    int         `json:"schema"`
	Autostart string      `json:"autostart,omitempty"`
	Apps      []backupApp `json:"apps"`
}

// addAppsToBackup adds apps, their data, themes and the settings of the
// integrations. Not included: the Home Assistant token, registered browsers
// and the approval to run Qt code. One app that cannot be packed does not
// spoil the backup, a read error does.
func (a *API) addAppsToBackup(archive *zip.Writer, includeMedia bool) error {
	manager := pluginAppManager()
	apps, err := manager.List()
	if err != nil {
		return err
	}
	index := backupAppIndex{Schema: backupAppsSchema, Apps: []backupApp{}}
	for _, app := range apps {
		blob, err := manager.Pack(app.ID)
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed meanwhile
		}
		if err != nil && !errors.Is(err, pluginapps.ErrNotPortable) {
			return fmt.Errorf("%s: %w", app.ID, err)
		}
		item := backupApp{ID: app.ID, Name: app.Name, Version: app.Version, Enabled: app.Enabled, Package: err == nil}
		if err != nil {
			log.Printf("backup: %s is included without its package: %v", app.ID, err)
		} else {
			// The version of the package counts: the app may just have been updated.
			manifest, err := pluginapps.Inspect(blob)
			if err != nil {
				return err
			}
			item.Name, item.Version = manifest.Name, manifest.Version
			if err := addZipBytes(archive, backupAppPackages+app.ID+backupAppExtension, blob, zip.Store); err != nil {
				return err
			}
		}
		if manager.HasSavedSettings(app.ID) {
			item.Settings = &app.Settings
		}
		if grant, ok := manager.StatusBarGrantFor(app); ok {
			item.StatusBar = &grant
		}
		index.Apps = append(index.Apps, item)
	}
	if index.Autostart, err = manager.Autostart(); err != nil {
		return err
	}
	raw, err := json.Marshal(index)
	if err != nil {
		return err
	}
	if err := addZipBytes(archive, backupAppsIndex, raw, zip.Deflate); err != nil {
		return err
	}
	ids, err := manager.DataIDs()
	if err != nil {
		return err
	}
	for _, id := range ids {
		err := manager.EachDataFile(id, includeMedia, func(name string, file *os.File) error {
			writer, err := archive.CreateHeader(&zip.FileHeader{Name: backupAppData + id + "/" + name, Method: zip.Deflate})
			if err != nil {
				return err
			}
			_, err = io.Copy(writer, file)
			return err
		})
		if err != nil {
			return fmt.Errorf("data of %s: %w", id, err)
		}
	}
	if includeMedia {
		if err := addBackupSection(archive, appSharedSection()); err != nil {
			return fmt.Errorf("files of the apps: %w", err)
		}
	}
	if err := addThemesToBackup(archive); err != nil {
		return err
	}
	return addIntegrationsToBackup(archive)
}

// appSharedSection holds the recordings and the files parents put into the
// folders of an app on the network share. They can be large, like media.
func appSharedSection() backupSection {
	return backupSection{name: "app_files", prefix: backupAppShared, root: pluginSharedRoot(), mode: 0664,
		only: func(relative string) bool { _, ok := sharedFileApp(relative); return ok }, skipUnreadable: true}
}

// sharedFileApp accepts what an app can open itself: no hidden files, no
// trash, nothing outside the folder of an app.
func sharedFileApp(relative string) (string, bool) {
	id, file, found := strings.Cut(relative, "/")
	if !found || !pluginapps.CheckID(id) {
		return "", false
	}
	_, err := cleanPluginSharedPath(file, false)
	return id, err == nil
}

func addThemesToBackup(archive *zip.Writer) error {
	manager := themePackManager()
	themes, err := manager.List()
	if err != nil {
		return err
	}
	for _, theme := range themes {
		blob, err := manager.Pack(theme.ID)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if errors.Is(err, themepacks.ErrNotPortable) {
			log.Printf("backup: theme %s is not included: %v", theme.ID, err)
			continue
		}
		if err != nil {
			return fmt.Errorf("%s: %w", theme.ID, err)
		}
		if err := addZipBytes(archive, backupThemesPrefix+theme.ID+backupThemeExtension, blob, zip.Store); err != nil {
			return err
		}
	}
	return nil
}

func addIntegrationsToBackup(archive *zip.Writer) error {
	// A damaged configuration is as good as none, on this box, too.
	if cfg, err := loadChildHAConfig(); err != nil {
		log.Printf("backup: Home Assistant settings are not included: %v", err)
	} else if cfg.URL != "" || len(cfg.Entities) > 0 {
		cfg.TokenConfigured, cfg.Token, cfg.ClearToken = cfg.Token != "", "", false
		if err := addZipJSON(archive, backupHomeAssistant, cfg); err != nil {
			return err
		}
	}
	if links, err := loadCommunityLinks(); err != nil {
		log.Printf("backup: links are not included: %v", err)
	} else if len(links.AllowedURLs) > 0 || len(links.Favorites) > 0 {
		return addZipJSON(archive, backupLinks, links)
	}
	return nil
}

func addZipJSON(archive *zip.Writer, name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return addZipBytes(archive, name, raw, zip.Deflate)
}

func addZipBytes(archive *zip.Writer, name string, content []byte, method uint16) error {
	writer, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: method})
	if err != nil {
		return err
	}
	_, err = writer.Write(content)
	return err
}

type restoreDataFile struct {
	name string // inside the data directory of the app
	file *zip.File
}

// appRestorePlan is the part of a restore that belongs to community apps.
type appRestorePlan struct {
	present       bool // the backup knows about apps at all
	index         backupAppIndex
	indexFile     *zip.File
	packages      map[string]*zip.File
	data          map[string][]restoreDataFile
	shared        map[string][]restoreEntry
	themes        map[string]*zip.File
	homeAssistant *zip.File
	links         *zip.File
	expanded      uint64            // bytes the packages take up once installed
	themeBytes    uint64            // same for the themes
	unusable      map[string]string // app or theme ID -> reason
	rejected      error             // the first entry that does not belong here
}

func (p *appRestorePlan) files() []*zip.File {
	files := []*zip.File{}
	for _, file := range []*zip.File{p.indexFile, p.homeAssistant, p.links} {
		if file != nil {
			files = append(files, file)
		}
	}
	for _, file := range p.packages {
		files = append(files, file)
	}
	for _, file := range p.themes {
		files = append(files, file)
	}
	for _, list := range p.data {
		for _, item := range list {
			files = append(files, item.file)
		}
	}
	for _, list := range p.shared {
		for _, entry := range list {
			files = append(files, entry.file)
		}
	}
	return files
}

// add takes the entry if it belongs to the apps. What is not expected there
// rejects the backup, but only after check has looked at who wrote it.
func (p *appRestorePlan) add(entry *zip.File, includeMedia bool) bool {
	name := entry.Name
	if !strings.HasPrefix(name, backupAppsPrefix) && !strings.HasPrefix(name, backupThemesPrefix) && !strings.HasPrefix(name, backupIntegrations) {
		return false
	}
	p.present = true
	if err := p.take(entry, includeMedia); err != nil && p.rejected == nil {
		p.rejected = err
	}
	return true
}

func (p *appRestorePlan) take(entry *zip.File, includeMedia bool) error {
	name := entry.Name
	unexpected := fmt.Errorf("backup contains an unexpected file %s", name)
	if !entry.FileInfo().Mode().IsRegular() {
		return errors.New("backup contains unsupported file type")
	}
	single := func(target **zip.File, limit uint64) error {
		if *target != nil || entry.UncompressedSize64 > limit {
			return unexpected
		}
		*target = entry
		return nil
	}
	pack := func(list *map[string]*zip.File, prefix, extension string, limit int64) error {
		id, ok := strings.CutSuffix(strings.TrimPrefix(name, prefix), extension)
		if !ok || !pluginapps.CheckID(id) || (*list)[id] != nil || entry.UncompressedSize64 > uint64(limit) {
			return unexpected
		}
		if *list == nil {
			*list = map[string]*zip.File{}
		}
		(*list)[id] = entry
		return nil
	}
	switch {
	case name == backupAppsIndex:
		return single(&p.indexFile, maxBackupAppsIndex)
	case name == backupHomeAssistant:
		return single(&p.homeAssistant, maxBackupIntegrationRaw)
	case name == backupLinks:
		return single(&p.links, maxBackupIntegrationRaw)
	case strings.HasPrefix(name, backupIntegrations):
		// A later version may know more integrations; this one has no use for them.
		log.Printf("restore: %s is unknown to this version and left out", name)
		return nil
	case strings.HasPrefix(name, backupAppPackages):
		return pack(&p.packages, backupAppPackages, backupAppExtension, pluginapps.MaxArchiveBytes)
	case strings.HasPrefix(name, backupThemesPrefix):
		return pack(&p.themes, backupThemesPrefix, backupThemeExtension, themepacks.MaxArchiveBytes)
	case strings.HasPrefix(name, backupAppShared):
		relative := strings.TrimPrefix(name, backupAppShared)
		id, ok := sharedFileApp(relative)
		if !ok {
			return unexpected
		}
		if !includeMedia {
			return nil
		}
		section := appSharedSection()
		target, err := archiveDestination(section.root, relative)
		if err != nil {
			return err
		}
		if p.shared == nil {
			p.shared = map[string][]restoreEntry{}
		}
		p.shared[id] = append(p.shared[id], restoreEntry{file: entry, section: section, target: target})
		return nil
	case strings.HasPrefix(name, backupAppData):
		id, file, _ := strings.Cut(strings.TrimPrefix(name, backupAppData), "/")
		limit, photo, ok := pluginapps.DataLimit(file)
		if !ok || !pluginapps.CheckID(id) || entry.UncompressedSize64 > uint64(limit) ||
			slices.ContainsFunc(p.data[id], func(item restoreDataFile) bool { return item.name == file }) {
			return unexpected
		}
		if photo && !includeMedia {
			return nil
		}
		if len(p.data[id]) >= maxBackupDataFiles {
			return fmt.Errorf("the backup holds more data of %s than an app may save", id)
		}
		if p.data == nil {
			p.data = map[string][]restoreDataFile{}
		}
		p.data[id] = append(p.data[id], restoreDataFile{name: file, file: entry})
		return nil
	}
	return unexpected
}

func readZipEntry(entry *zip.File, limit int64) ([]byte, error) {
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err == nil && int64(len(raw)) > limit {
		err = errors.New("backup entry exceeded size limit")
	}
	return raw, err
}

// expandedSize reads the directory of a package, not the file sizes a
// damaged one may claim; Inspect has accepted it before.
func expandedSize(blob []byte) uint64 {
	archive, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return 0
	}
	var total uint64
	for _, file := range archive.File {
		total += file.UncompressedSize64
	}
	return total
}

// check reads all packages once, before anything on the box changes. A
// contradiction rejects the backup. What this version cannot run is left out.
func (p *appRestorePlan) check(version string) error {
	if !p.present {
		return nil
	}
	if p.indexFile == nil {
		if p.rejected != nil {
			return p.rejected
		}
		return errors.New("backup lacks its list of apps")
	}
	raw, err := readZipEntry(p.indexFile, maxBackupAppsIndex)
	if err != nil {
		return fmt.Errorf("backup is damaged (%s): %w", backupAppsIndex, err)
	}
	if err := json.Unmarshal(raw, &p.index); err != nil || p.index.Schema < 1 {
		return fmt.Errorf("backup is damaged (%s)", backupAppsIndex)
	}
	if p.index.Schema > backupAppsSchema {
		return errors.New("the apps in this backup were saved by a newer MuPiBox version; update this box first")
	}
	if p.rejected != nil {
		return p.rejected
	}
	if len(p.index.Apps) > maxBackupAppsListed {
		return errors.New("backup lists too many apps")
	}
	p.unusable = map[string]string{}
	listed := map[string]bool{}
	for _, app := range p.index.Apps {
		if !pluginapps.CheckID(app.ID) || listed[app.ID] || app.Package != (p.packages[app.ID] != nil) {
			return fmt.Errorf("the list of apps does not match the backup (%s)", app.ID)
		}
		listed[app.ID] = true
		if !app.Package {
			continue
		}
		blob, err := readZipEntry(p.packages[app.ID], pluginapps.MaxArchiveBytes)
		if err != nil {
			return fmt.Errorf("backup is damaged (%s): %w", app.ID, err)
		}
		// Before the full check, which does not know what later versions allow.
		if err := pluginapps.CheckHost(blob, version); err != nil {
			p.unusable[app.ID] = "incompatible"
			continue
		}
		manifest, err := pluginapps.Inspect(blob)
		if err != nil {
			log.Printf("restore: package of %s is left out: %v", app.ID, err)
			p.unusable[app.ID] = "invalid"
			continue
		}
		if manifest.ID != app.ID || manifest.Version != app.Version {
			return fmt.Errorf("the list of apps does not match the backup (%s)", app.ID)
		}
		p.expanded += expandedSize(blob)
	}
	for id := range p.packages {
		if !listed[id] {
			return fmt.Errorf("the list of apps does not match the backup (%s)", id)
		}
	}
	for id, file := range p.themes {
		blob, err := readZipEntry(file, themepacks.MaxArchiveBytes)
		if err != nil {
			return fmt.Errorf("backup is damaged (%s): %w", id, err)
		}
		theme, err := themepacks.Inspect(blob)
		if err != nil {
			log.Printf("restore: theme %s is left out: %v", id, err)
			p.unusable[id] = "invalid"
			continue
		}
		if theme.ID != id {
			return fmt.Errorf("theme %s does not match the backup", id)
		}
		p.themeBytes += expandedSize(blob)
	}
	for id, list := range p.data {
		var jsonBytes, photoBytes int64
		jsonFiles, photos := 0, 0
		for _, item := range list {
			if _, photo, _ := pluginapps.DataLimit(item.name); photo {
				photos++
				photoBytes += int64(item.file.UncompressedSize64)
			} else {
				jsonFiles++
				jsonBytes += int64(item.file.UncompressedSize64)
			}
		}
		// The two files of the admin page do not count towards the storage.
		if jsonFiles > pluginapps.MaxAppStorageKeys+2 || jsonBytes > pluginapps.MaxAppStorageBytes+1<<20 ||
			photos > pluginapps.MaxPhotoCount || photoBytes > pluginapps.MaxPhotoStorageBytes {
			return fmt.Errorf("the backup holds more data of %s than an app may save", id)
		}
	}
	return nil
}

type restoredItem struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// appRestoreReport tells parents what became of their apps. Reasons are part
// of the API: password, incompatible, invalid, store, failed, setup.
type appRestoreReport struct {
	Installed []restoredItem `json:"installed"`
	Kept      []restoredItem `json:"kept"`    // the box had this or a later version
	Skipped   []restoredItem `json:"skipped"` // not on the box now
	Off       []restoredItem `json:"off"`     // installed, but waits for its integration
	Themes    []restoredItem `json:"themes"`
	Problems  []restoredItem `json:"problems"` // data or settings that could not be put back
	// The token is never part of a backup.
	HomeAssistantToken bool `json:"home_assistant_token_needed"`
}

// restoreApps runs after the database is in place. Nothing in here reverts
// the restore: a broken app is reported, the others still come back. Apps
// that the backup does not know stay as they are.
func (a *API) restoreApps(plan *appRestorePlan) *appRestoreReport {
	if !plan.present {
		return nil
	}
	report := &appRestoreReport{Installed: []restoredItem{}, Kept: []restoredItem{}, Skipped: []restoredItem{}, Off: []restoredItem{}, Themes: []restoredItem{}, Problems: []restoredItem{}}
	// Installing code always takes an Admin password. A backup made by this
	// software has one, because it could not have been downloaded otherwise.
	if _, protected, err := a.adminPasswordHash(); err != nil || !protected {
		for _, app := range plan.index.Apps {
			report.Skipped = append(report.Skipped, restoredItem{ID: app.ID, Name: app.Name, Reason: "password"})
		}
		return report
	}
	restoreThemes(plan, report)
	restoreIntegrations(plan, report)
	manager := pluginAppManager()
	names := map[string]string{}
	for _, app := range plan.index.Apps {
		names[app.ID] = app.Name
		a.restoreApp(manager, plan, app, report)
	}
	// Data of apps that were removed before the backup was made.
	ids := []string{}
	for id := range plan.data {
		if _, listed := names[id]; !listed {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		pluginTouchTokens.revokeApp(id)
		if err := restoreAppData(manager, plan, id); err != nil {
			report.problem(id, id, err)
		}
	}
	ids = ids[:0]
	for id := range plan.shared {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, entry := range plan.shared[id] {
			if err := installRestoreEntry(entry); err != nil {
				report.problem(id, names[id], err)
				break
			}
		}
	}
	// Installing and switching off clear the selection, so it comes last.
	if err := manager.SetAutostart(plan.index.Autostart); err != nil {
		log.Printf("restore: no app starts by itself: %v", err)
		_ = manager.SetAutostart("")
	}
	a.galleryForgetSources()
	return report
}

func (r *appRestoreReport) problem(id, name string, err error) {
	log.Printf("restore: %s: %v", id, err)
	r.Problems = append(r.Problems, restoredItem{ID: id, Name: name, Reason: "failed"})
}

func (a *API) restoreApp(manager *pluginapps.Manager, plan *appRestorePlan, app backupApp, report *appRestoreReport) {
	item := restoredItem{ID: app.ID, Name: app.Name}
	installed, err := manager.Lookup(app.ID)
	present := err == nil
	newer := 0
	if present {
		newer = pluginapps.CompareVersions(installed.Version, app.Version)
	}
	// An open app would write its old state over the restored one.
	touchCameraSessions.revokeApp(app.ID)
	pluginTouchTokens.revokeApp(app.ID)
	a.revokeWebShares(app.ID)
	// Data and revoked permissions come first: the app must not run without.
	if err := restoreAppData(manager, plan, app.ID); err != nil {
		report.problem(app.ID, app.Name, err)
		if errors.Is(err, errRevokedNotRestored) {
			if !present {
				item.Reason = "failed"
				report.Skipped = append(report.Skipped, item)
				return
			}
			if err := a.setPluginAppEnabled(manager, app.ID, false); err != nil {
				report.problem(app.ID, app.Name, err)
			}
			report.Kept = append(report.Kept, item)
			return
		}
	}
	reason := plan.unusable[app.ID]
	if !app.Package && reason == "" {
		reason = "store"
	}
	switch {
	case present && (newer >= 0 || reason != ""):
		// A restore never puts an older version in place of a newer one.
		if newer != 0 {
			// The camera approval in the backup was given for other code.
			if err := a.revokePluginCameraApproval(app.ID); err != nil {
				report.problem(app.ID, app.Name, err)
			}
		}
		if !app.Enabled && installed.Enabled || newer == 0 && app.Enabled && !installed.Enabled && !a.waitsForIntegration(installed.Manifest) {
			if err := a.setPluginAppEnabled(manager, app.ID, app.Enabled); err != nil {
				report.problem(app.ID, app.Name, err)
			}
		}
		report.Kept = append(report.Kept, item)
	case reason != "":
		item.Reason = reason
		report.Skipped = append(report.Skipped, item)
		return
	default:
		manifest, err := a.installFromBackup(manager, plan.packages[app.ID], app.ID, present)
		if err != nil {
			if !present {
				log.Printf("restore: cannot install %s: %v", app.ID, err)
				item.Reason = "failed"
				report.Skipped = append(report.Skipped, item)
				return
			}
			// The version that was there before is still complete.
			report.problem(app.ID, app.Name, err)
			report.Kept = append(report.Kept, item)
			if installed.Enabled && app.Enabled {
				if err := a.setPluginAppEnabled(manager, app.ID, true); err != nil {
					report.problem(app.ID, app.Name, err)
				}
			}
			return
		}
		report.Installed = append(report.Installed, item)
		if app.Enabled && a.waitsForIntegration(manifest) {
			item.Reason = "setup"
			report.Off = append(report.Off, item)
		} else if app.Enabled {
			if err := a.setPluginAppEnabled(manager, app.ID, true); err != nil {
				report.problem(app.ID, app.Name, err)
			}
		}
	}
	// Both check that the values fit the version that is installed now.
	if app.Settings != nil {
		if _, err := manager.SetSettings(app.ID, *app.Settings); err != nil {
			log.Printf("restore: display settings of %s do not fit: %v", app.ID, err)
		}
	}
	if app.StatusBar != nil {
		if err := manager.SetStatusBarGrant(app.ID, app.StatusBar.Block, true, app.StatusBar.Profiles); err != nil {
			log.Printf("restore: status bar approval of %s does not fit: %v", app.ID, err)
		}
		a.statusBarForget(app.ID)
	}
}

// installFromBackup leaves the app switched off; the caller decides.
func (a *API) installFromBackup(manager *pluginapps.Manager, file *zip.File, id string, present bool) (pluginapps.Manifest, error) {
	blob, err := readZipEntry(file, pluginapps.MaxArchiveBytes)
	if err != nil {
		return pluginapps.Manifest{}, err
	}
	manifest, err := pluginapps.Inspect(blob)
	if err != nil {
		return manifest, err
	}
	if present {
		if err := a.setPluginAppEnabled(manager, id, false); err != nil {
			return manifest, err
		}
	}
	// Recording and the library need an approval for exactly this code.
	if err := manager.WithdrawExpressApprovals(id); err != nil {
		return manifest, err
	}
	_, err = a.installPluginApp(manager, id, func() (pluginapps.App, error) {
		return manager.Install(blob, manifest.Permissions, pluginapps.InstallOptions{StartDisabled: func(pluginapps.Manifest) bool { return true }})
	})
	return manifest, err
}

func (a *API) waitsForIntegration(manifest pluginapps.Manifest) bool {
	return a.pluginInstallOptions().StartDisabled(manifest)
}

var errRevokedNotRestored = errors.New("revoked permissions could not be restored")

func restoreAppData(manager *pluginapps.Manager, plan *appRestorePlan, id string) error {
	var failed []error
	for _, item := range plan.data[id] {
		limit, _, _ := pluginapps.DataLimit(item.name)
		raw, err := readZipEntry(item.file, limit)
		if err == nil {
			err = manager.RestoreData(id, item.name, raw)
		}
		if err != nil && pluginapps.HoldsGrants(item.name) {
			err = errors.Join(errRevokedNotRestored, err)
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", item.name, err))
		}
	}
	return errors.Join(failed...)
}

func restoreThemes(plan *appRestorePlan, report *appRestoreReport) {
	manager := themePackManager()
	ids := []string{}
	for id := range plan.themes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		item := restoredItem{ID: id, Reason: plan.unusable[id]}
		if item.Reason == "" {
			if err := restoreTheme(manager, plan.themes[id], id); err != nil {
				log.Printf("restore: cannot install theme %s: %v", id, err)
				item.Reason = "failed"
			}
		}
		report.Themes = append(report.Themes, item)
	}
}

func restoreTheme(manager *themepacks.Manager, file *zip.File, id string) error {
	blob, err := readZipEntry(file, themepacks.MaxArchiveBytes)
	if err != nil {
		return err
	}
	theme, err := themepacks.Inspect(blob)
	if err != nil {
		return err
	}
	if installed, err := manager.Lookup(id); err == nil && themepacks.CompareVersions(installed.Version, theme.Version) >= 0 {
		return nil
	}
	_, err = manager.Install(blob)
	return err
}

func restoreIntegrations(plan *appRestorePlan, report *appRestoreReport) {
	if plan.links != nil {
		var links communityLinksConfig
		if err := readZipJSON(plan.links, &links); err != nil {
			report.problem("links", "", err)
		} else if err := saveCommunityLinks(links); err != nil {
			report.problem("links", "", err)
		}
	}
	if plan.homeAssistant == nil {
		return
	}
	var restored childHAConfig
	if err := readZipJSON(plan.homeAssistant, &restored); err != nil {
		report.problem("homeassistant", "", err)
		return
	}
	hadToken := restored.TokenConfigured
	// Whatever a file claims, a token only ever comes from this box, and only
	// for the server it was entered for.
	restored.Token = ""
	if current, err := loadChildHAConfig(); err == nil && current.URL == restored.URL {
		restored.Token = current.Token
	}
	if restored.Token == "" {
		restored.Enabled = false
	}
	if err := saveChildHAConfig(restored); err != nil {
		report.problem("homeassistant", "", err)
		return
	}
	report.HomeAssistantToken = hadToken && restored.Token == ""
}

func readZipJSON(file *zip.File, target any) error {
	raw, err := readZipEntry(file, maxBackupIntegrationRaw)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}
