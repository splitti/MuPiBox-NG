package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
	"mupibox/internal/updater"
)

// Updating all community apps is one job of the core. It goes on when the
// browser is closed, and every browser sees the same progress.

const (
	pluginUpdateAppTimeout = 5 * time.Minute
	pluginCatalogMaxAge    = 5 * time.Minute

	updateRunning     = "running"
	updateFinished    = "finished"
	updateInterrupted = "interrupted"

	updateItemWaiting = "waiting"
	updateItemDone    = "done"
	updateItemSkipped = "skipped"
	updateItemFailed  = "failed"
)

type pluginUpdateItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	From  string `json:"from"`
	To    string `json:"to"`
	State string `json:"state"`
	// Step is what happens right now: download or install.
	Step string `json:"step,omitempty"`
	// Reason explains skipped and failed apps, see catalogInstallError.
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Needs lists what parents have to agree to before this update.
	Needs []string `json:"needs,omitempty"`
	// The camera and the Qt runtime of Lost Notes are approved for one
	// version. A failed installation can withdraw the camera as well.
	CameraReset bool `json:"camera_reset,omitempty"`
	QtReset     bool `json:"qt_reset,omitempty"`
	// SymbolReset: the new version declares its status bar symbol differently.
	SymbolReset bool `json:"symbol_reset,omitempty"`
}

type pluginUpdateJob struct {
	State      string             `json:"state"`
	StartedAt  time.Time          `json:"started_at"`
	FinishedAt time.Time          `json:"finished_at,omitzero"`
	Apps       []pluginUpdateItem `json:"apps"`
}

type pluginUpdateRuntime struct {
	mu  sync.Mutex
	job *pluginUpdateJob
	db  *store.Store
}

func (s *pluginUpdateRuntime) snapshot() *pluginUpdateJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return nil
	}
	job := *s.job
	job.Apps = slices.Clone(job.Apps)
	return &job
}

func (s *pluginUpdateRuntime) running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil && s.job.State == updateRunning
}

// saveLocked keeps the result for the time after a restart. The job itself
// does not depend on it.
func (s *pluginUpdateRuntime) saveLocked() {
	if s.db == nil {
		return
	}
	raw, err := json.Marshal(s.job)
	if err == nil {
		err = s.db.SaveCommunityUpdateJob(string(raw))
	}
	if err != nil {
		log.Printf("CommunityApps: cannot save the update status: %v", err)
	}
}

// load runs once per start. A job that was running then ended with the core;
// it is not resumed, pressing the button again continues with what is left.
func (s *pluginUpdateRuntime) load(db *store.Store, installed func(id string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if db == nil || s.db != nil {
		return
	}
	s.db = db
	raw, err := db.LoadCommunityUpdateJob()
	if err != nil || raw == "" {
		if err != nil {
			log.Printf("CommunityApps: cannot read the update status: %v", err)
		}
		return
	}
	var job pluginUpdateJob
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		log.Printf("CommunityApps: update status ignored: %v", err)
		return
	}
	s.job = &job
	if job.State == updateRunning {
		for i := range job.Apps {
			// The restart may have come right after the installation.
			if item := &job.Apps[i]; item.State == updateRunning && installed(item.ID) == item.To {
				item.State, item.Step = updateItemDone, ""
			}
		}
		s.interruptLocked()
	}
}

func (s *pluginUpdateRuntime) interruptLocked() {
	s.job.State, s.job.FinishedAt = updateInterrupted, time.Now().UTC()
	for i := range s.job.Apps {
		if item := &s.job.Apps[i]; item.State == updateItemWaiting || item.State == updateRunning {
			item.State, item.Step, item.Reason = updateItemSkipped, "", "interrupted"
		}
	}
	s.saveLocked()
}

func (s *pluginUpdateRuntime) start(items []pluginUpdateItem) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.State == updateRunning {
		return false
	}
	s.job = &pluginUpdateJob{State: updateRunning, StartedAt: time.Now().UTC(), Apps: items}
	s.saveLocked()
	return true
}

func (s *pluginUpdateRuntime) change(i int, save bool, edit func(*pluginUpdateItem)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	edit(&s.job.Apps[i])
	if save {
		s.saveLocked()
	}
}

type pluginUpdateTask struct {
	entry    pluginapps.CatalogEntry
	approved []string // what the installed version may not do yet
}

func (a *API) runPluginUpdates(ctx context.Context, service *pluginapps.CatalogService, manager *pluginapps.Manager, tasks []pluginUpdateTask) {
	s := &a.pluginUpdates
	for i, task := range tasks {
		if ctx.Err() != nil {
			break
		}
		s.change(i, true, func(item *pluginUpdateItem) { item.State, item.Step = updateRunning, "download" })
		id := task.entry.ID
		camera, qt := a.parentalCameraApproved(id), manager.QtRuntimeApproved(id)
		_, symbol := statusBarSymbol(manager, id)
		err := a.updatePluginApp(ctx, service, manager, task, func() {
			s.change(i, false, func(item *pluginUpdateItem) { item.Step = "install" })
		})
		if err != nil && ctx.Err() != nil {
			break // the core stops, the app is not at fault
		}
		s.change(i, true, func(item *pluginUpdateItem) {
			item.Step = ""
			item.CameraReset = camera && !a.parentalCameraApproved(id)
			item.QtReset = qt && !manager.QtRuntimeApproved(id)
			declared, approved := statusBarSymbol(manager, id)
			item.SymbolReset = symbol && declared && !approved
			if err == nil {
				item.State = updateItemDone
				return
			}
			item.State, item.Reason, item.Detail = updateItemFailed, "install", err.Error()
			var known *catalogInstallError
			if errors.As(err, &known) {
				item.Reason, item.Needs = known.code, known.needs
				if known.skip {
					item.State, item.Detail = updateItemSkipped, ""
				}
			}
			if item.State == updateItemFailed {
				log.Printf("CommunityApps: update of %s failed: %v", item.ID, err)
			}
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil && slices.ContainsFunc(s.job.Apps, func(item pluginUpdateItem) bool {
		return item.State == updateItemWaiting || item.State == updateRunning
	}) {
		s.interruptLocked()
		return
	}
	s.job.State, s.job.FinishedAt = updateFinished, time.Now().UTC()
	s.saveLocked()
}

func (a *API) updatePluginApp(ctx context.Context, service *pluginapps.CatalogService, manager *pluginapps.Manager, task pluginUpdateTask, installing func()) error {
	ctx, cancel := context.WithTimeout(ctx, pluginUpdateAppTimeout)
	defer cancel()
	id := task.entry.ID
	current, err := manager.Lookup(id)
	if err != nil {
		return &catalogInstallError{status: 409, code: "not_installed", skip: true, err: err}
	}
	approved := func(wanted []string) error {
		if needs := missingPermissions(wanted, append(appPrivileges(current.Manifest), task.approved...)); len(needs) != 0 {
			return &catalogInstallError{status: 403, code: "permissions", skip: true, needs: needs, err: errors.New("new permissions not approved")}
		}
		return nil
	}
	if err := approved(task.entry.Permissions); err != nil {
		return err
	}
	unused := func() error {
		if a.pluginAppInUse(id) {
			return &catalogInstallError{status: 409, code: "in_use", skip: true, err: errors.New("the app is open on the box")}
		}
		return nil
	}
	if err := unused(); err != nil {
		return err
	}
	_, err = a.installCatalogApp(ctx, service, manager, task.entry, task.entry.Permissions, true, func(next pluginapps.Manifest) error {
		// Only the package names its folders and Admin functions, and new
		// ones would be active right away.
		if err := approved(appPrivileges(next)); err != nil {
			return err
		}
		// Again: a child may have opened the app during the download.
		if err := unused(); err != nil {
			return err
		}
		installing()
		return nil
	})
	return err
}

// appPrivileges lists everything parents agree to when they install an app.
func appPrivileges(m pluginapps.Manifest) []string {
	list := slices.Clone(m.Permissions)
	for _, directory := range m.SharedDirectories {
		list = append(list, "directory:"+directory)
	}
	if m.Admin != nil {
		for _, capability := range m.Admin.Capabilities {
			list = append(list, "admin."+capability)
		}
		for _, directory := range m.Admin.Directories {
			list = append(list, "admin.directory:"+directory)
		}
	}
	return list
}

func statusBarSymbol(manager *pluginapps.Manager, id string) (declared, approved bool) {
	app, err := manager.Lookup(id)
	if err != nil {
		return false, false
	}
	_, approved = manager.StatusBarGrantFor(app)
	return app.StatusBar != nil, approved
}

// pluginAppInUse reports whether the app is open on the touchscreen.
func (a *API) pluginAppInUse(id string) bool {
	return pluginTouchTokens.inUse(id, time.Now()) || id == pluginapps.NotesID && a.notesGuests.Load() > 0 ||
		id == linksAppID && a.linksOpen.Load()
}

// missingPermissions returns what is in wanted but not in have.
func missingPermissions(wanted, have []string) []string {
	missing := []string{}
	for _, p := range wanted {
		if !slices.Contains(have, p) {
			missing = append(missing, p)
		}
	}
	return missing
}

var releasePendingPath = "/opt/mupibox-release/state/pending.json"

// systemUpdateRunning: those updates restart the core.
func systemUpdateRunning() error {
	status, err := updater.NewStatusStore(updateStatusPath).Read()
	if err != nil {
		return fmt.Errorf("cannot read the update status: %w", err)
	}
	if staleUpdateStatus(status, updateStatusPath, time.Now()).State == updater.StateRunning {
		return errors.New("a MuPiBox update is running")
	}
	if _, err := os.Stat(releasePendingPath); err == nil {
		return errors.New("a MuPiBox update waits for its confirmation")
	}
	if job, _, err := getOSPackageState(); err == nil && job != nil && job.State == "running" {
		return errors.New("an operating system update is running")
	}
	if job, err := readDietPiUpdateJob(); err == nil && job != nil && job.State == "running" {
		return errors.New("a DietPi update is running")
	}
	return nil
}

// pluginUpdatesIdle refuses system updates while apps are being replaced or
// the one-button system update goes through its steps.
func (a *API) pluginUpdatesIdle(w http.ResponseWriter) bool {
	if a.osUpdate.running() {
		problem(w, http.StatusConflict, errors.New("the system update is running; wait until this is finished"))
		return false
	}
	if a.pluginUpdates.running() {
		problem(w, http.StatusConflict, errors.New("community apps are being updated; wait until this is finished"))
		return false
	}
	return true
}

type pluginUpdateOverviewApp struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Installed      string   `json:"installed"`
	Available      string   `json:"available,omitempty"`
	SHA256         string   `json:"sha256,omitempty"`
	State          string   `json:"state"` // update, current, incompatible or local
	MinNG          string   `json:"minNg,omitempty"`
	NewPermissions []string `json:"new_permissions,omitempty"`
	Enabled        bool     `json:"enabled"`
	InUse          bool     `json:"in_use,omitempty"`
}

func (a *API) pluginUpdateOverview(manager *pluginapps.Manager, catalog pluginapps.Catalog) ([]pluginUpdateOverviewApp, error) {
	apps, err := manager.List()
	if err != nil {
		return nil, err
	}
	list := []pluginUpdateOverviewApp{}
	for _, app := range apps {
		row := pluginUpdateOverviewApp{ID: app.ID, Name: app.Name, Installed: app.Version, State: "local", Enabled: app.Enabled, InUse: a.pluginAppInUse(app.ID)}
		if entry, found := catalog.Find(app.ID); found {
			row.Available, row.State = entry.Version, "current"
			if pluginapps.CompareVersions(app.Version, entry.Version) < 0 {
				row.State, row.SHA256, row.NewPermissions = "update", entry.SHA256, missingPermissions(entry.Permissions, app.Permissions)
				if entry.Incompatible {
					row.State, row.MinNG = "incompatible", entry.MinNG
				}
			}
		}
		list = append(list, row)
	}
	return list, nil
}

func (a *API) registerPluginUpdateRoutes(mux *http.ServeMux, service *pluginapps.CatalogService, manager *pluginapps.Manager) {
	a.pluginUpdates.load(a.Store, func(id string) string {
		app, err := manager.Lookup(id)
		if err != nil {
			return ""
		}
		return app.Version
	})
	mux.HandleFunc("GET /api/admin/plugin-apps/updates", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		maxAge := pluginCatalogMaxAge
		if r.URL.Query().Get("fresh") == "1" {
			maxAge = 0
		}
		catalog, err := service.Cached(r.Context(), maxAge)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		apps, err := a.pluginUpdateOverview(manager, catalog)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"apps": apps, "job": a.pluginUpdates.snapshot()})
	})
	// Without the catalog, for the regular question about the progress.
	mux.HandleFunc("GET /api/admin/plugin-apps/updates/job", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"job": a.pluginUpdates.snapshot()})
	})
	mux.HandleFunc("POST /api/admin/plugin-apps/updates", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var input struct {
			Apps []struct {
				ID      string `json:"id"`
				Version string `json:"version"`
				SHA256  string `json:"sha256"`
				// What parents agreed to beyond the installed version.
				ApprovedNew []string `json:"approved_new_permissions"`
			} `json:"apps"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if len(input.Apps) == 0 {
			problem(w, http.StatusBadRequest, errors.New("no apps selected"))
			return
		}
		catalog, err := service.Cached(r.Context(), pluginCatalogMaxAge)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		tasks, items := []pluginUpdateTask{}, []pluginUpdateItem{}
		for _, app := range input.Apps {
			entry, found := catalog.Find(app.ID)
			if !found || entry.Version != app.Version || entry.SHA256 != app.SHA256 {
				problem(w, http.StatusConflict, errors.New("catalog changed since confirmation; reload before updating"))
				return
			}
			if slices.ContainsFunc(items, func(item pluginUpdateItem) bool { return item.ID == app.ID }) {
				problem(w, http.StatusBadRequest, errors.New("duplicate app"))
				return
			}
			current, _ := manager.Lookup(app.ID)
			tasks = append(tasks, pluginUpdateTask{entry: entry, approved: app.ApprovedNew})
			items = append(items, pluginUpdateItem{ID: entry.ID, Name: entry.Name, From: current.Version, To: entry.Version, State: updateItemWaiting})
		}
		if err := systemUpdateRunning(); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		if a.osUpdate.running() {
			problem(w, http.StatusConflict, errors.New("the system update is running"))
			return
		}
		// A restore replaces apps, too. It checks for a running update itself.
		if !a.restoreMu.TryLock() {
			problem(w, http.StatusConflict, errors.New("a backup is being restored; wait until this is finished"))
			return
		}
		started := a.pluginUpdates.start(items)
		a.restoreMu.Unlock()
		if !started {
			jsonResponse(w, http.StatusConflict, map[string]any{"error": "community apps are already being updated", "job": a.pluginUpdates.snapshot()})
			return
		}
		a.runBackground(func(ctx context.Context) { a.runPluginUpdates(ctx, service, manager, tasks) })
		jsonResponse(w, http.StatusAccepted, map[string]any{"job": a.pluginUpdates.snapshot()})
	})
}
