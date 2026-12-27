package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"

	"mupibox/internal/pluginapps"
)

// errPluginInstallState means the box could not prepare the installation;
// nothing is wrong with the package.
var errPluginInstallState = errors.New("box settings unavailable")

func pluginInstallStatus(err error) int {
	if errors.Is(err, errPluginInstallState) {
		return http.StatusInternalServerError
	}
	return http.StatusBadRequest
}

// setUpWhileOn lists integrations that can only be set up with their app
// switched on. TIDAL starts nothing before a parent has agreed on its page.
var setUpWhileOn = map[string]bool{"tidal": true}

// pluginInstallOptions keeps an app for an integration that is not set up yet
// switched off: nothing starts on the box before parents configured it.
func (a *API) pluginInstallOptions() pluginapps.InstallOptions {
	return pluginapps.InstallOptions{StartDisabled: func(m pluginapps.Manifest) bool {
		return slices.ContainsFunc(m.Integrations, func(i pluginapps.Integration) bool {
			return !setUpWhileOn[i.Use] && !a.integrationConfigured(i.Use)
		})
	}}
}

// installPluginApp is the one way a package gets onto the box, for catalog,
// upload and updates. A failed installation leaves the old version usable.
func (a *API) installPluginApp(manager *pluginapps.Manager, id string, install func() (pluginapps.App, error)) (pluginapps.App, error) {
	// New code needs the parents' camera approval again. This comes first: if
	// it cannot be withdrawn, the new version must not run.
	if err := a.revokePluginCameraApproval(id); err != nil {
		return pluginapps.App{}, errors.Join(errPluginInstallState, err)
	}
	touchCameraSessions.revokeApp(id)
	pluginTouchTokens.revokeApp(id)
	installed, err := install()
	if err != nil {
		return installed, err
	}
	// A session opened while the package was unpacked belongs to the old code.
	touchCameraSessions.revokeApp(id)
	pluginTouchTokens.revokeApp(id)
	// Timers survive an update as long as the new version may use them.
	var timerErr error
	if timerPermission(manager, id) {
		timerErr = a.pluginTimers.moveApp(id, installed.Version)
	} else {
		timerErr = a.pluginTimers.clearApp(id)
	}
	if timerErr != nil {
		// Harmless: a timer of another version never starts the app.
		log.Printf("CommunityApps: cannot update the timers of %s: %v", id, timerErr)
	}
	a.statusBarForget(id)
	// The new version may have gained or lost a permission.
	a.integrationsChanged()
	if err := preparePluginSharedDirectories(manager, id); err != nil {
		log.Printf("CommunityApps: cannot prepare app %s: %v", id, err)
	}
	return installed, nil
}

// setPluginAppEnabled switches an app and ends what belonged to the old state.
func (a *API) setPluginAppEnabled(manager *pluginapps.Manager, id string, enabled bool) error {
	if err := a.pluginTimers.clearApp(id); err != nil {
		return fmt.Errorf("%w: could not persist timer removal", errPluginInstallState)
	}
	if err := manager.SetEnabled(id, enabled); err != nil {
		return err
	}
	a.statusBarForget(id)
	if !enabled {
		pluginTouchTokens.revokeApp(id)
		a.revokeWebShares(id)
	}
	a.integrationsChanged()
	if enabled {
		if err := preparePluginSharedDirectories(manager, id); err != nil {
			log.Printf("CommunityApps: cannot prepare app %s: %v", id, err)
		}
	}
	return nil
}

// revokeWebShares closes the app in all browsers it was shared with.
func (a *API) revokeWebShares(id string) {
	if shares := a.webShares.Load(); shares != nil {
		shares.revokeApp(id)
	}
}

// catalogInstallError tells the browser and the update job why an app was
// not installed. The code is part of the API.
type catalogInstallError struct {
	status int
	code   string   // incompatible, permissions, not_newer, not_installed, in_use, download, install, settings
	skip   bool     // nothing went wrong, there was just nothing to do
	needs  []string // with code permissions: what parents have to agree to
	err    error
}

func (e *catalogInstallError) Error() string { return e.err.Error() }
func (e *catalogInstallError) Unwrap() error { return e.err }

func catalogInstallStatus(err error) int {
	var known *catalogInstallError
	if errors.As(err, &known) {
		return known.status
	}
	return http.StatusInternalServerError
}

// installCatalogApp is used for single installations and the update of all
// apps. ready runs between download and installation and may still refuse.
func (a *API) installCatalogApp(ctx context.Context, service *pluginapps.CatalogService, manager *pluginapps.Manager, entry pluginapps.CatalogEntry, approved []string, updateOnly bool, ready func(pluginapps.Manifest) error) (pluginapps.App, error) {
	none := pluginapps.App{}
	if entry.Incompatible {
		return none, &catalogInstallError{status: 409, code: "incompatible", skip: true, err: pluginapps.ErrIncompatible}
	}
	// An update requesting more permissions requires a fresh, explicit approval.
	if !pluginapps.SamePermissions(approved, entry.Permissions) {
		return none, &catalogInstallError{status: 403, code: "permissions", skip: true, err: errors.New("catalog permissions not explicitly approved")}
	}
	newer := func() error {
		current, err := manager.Lookup(entry.ID)
		if err != nil && !os.IsNotExist(err) && !updateOnly {
			return &catalogInstallError{status: 500, code: "install", err: err}
		}
		if updateOnly && (err != nil || pluginapps.CompareVersions(current.Version, entry.Version) >= 0) {
			return &catalogInstallError{status: 409, code: "not_newer", skip: true, err: errors.New("app no longer installed or update no longer newer")}
		}
		if err == nil && pluginapps.CompareVersions(current.Version, entry.Version) > 0 {
			return &catalogInstallError{status: 409, code: "not_newer", skip: true, err: errors.New("refusing to downgrade an installed app")}
		}
		return nil
	}
	if err := newer(); err != nil {
		return none, err
	}
	packageBytes, err := service.Download(ctx, entry)
	if err != nil {
		service.Forget() // the package may have been replaced since
		return none, &catalogInstallError{status: 502, code: "download", err: err}
	}
	if err := pluginapps.CheckHost(packageBytes, a.Version); err != nil {
		return none, &catalogInstallError{status: 409, code: "incompatible", skip: true, err: err}
	}
	if ready != nil {
		manifest, err := pluginapps.InspectCatalog(packageBytes, entry)
		if err != nil {
			return none, &catalogInstallError{status: 400, code: "install", err: err}
		}
		if err := ready(manifest); err != nil {
			return none, err
		}
	}
	// The app may have been removed or updated during the download.
	if err := newer(); err != nil {
		return none, err
	}
	// Official catalog category is a first-install hint only. Never
	// override a user-selected category during a later app update.
	customPresentation := manager.HasSavedSettings(entry.ID)
	install := manager.InstallCatalog
	if updateOnly {
		install = manager.UpdateCatalog
	}
	installed, err := a.installPluginApp(manager, entry.ID, func() (pluginapps.App, error) {
		return install(packageBytes, approved, entry, a.pluginInstallOptions())
	})
	if err != nil {
		code := "install"
		if errors.Is(err, errPluginInstallState) {
			code = "settings"
		}
		return none, &catalogInstallError{status: pluginInstallStatus(err), code: code, err: err}
	}
	if !customPresentation && installed.Category == "" &&
		pluginapps.ValidCategory(entry.Category) && entry.Category != "games" {
		presentation := installed.Settings
		presentation.Category = entry.Category
		if saved, err := manager.SetSettings(entry.ID, presentation); err == nil {
			installed.Settings = saved
		}
	}
	return installed, nil
}
