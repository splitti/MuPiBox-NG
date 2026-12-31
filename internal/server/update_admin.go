package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/updater"
)

// registerUpdateRoutes exposes the manifest/artifact-based install/update
// engine (internal/updater, Phase 11 Alpha-distribution round) to the
// Admin UI and (indirectly, via the same store settings) mupi-update.
// Deliberately kept separate from the existing Git-based
// registerMaintenanceRoutes ("GET/POST /api/admin/releases...", which
// talks to the private dev repo's GitHub releases and predates this
// round) -- two different mechanisms for two different audiences, not
// mixed into one file/concern. Admin JS calling these endpoints contains
// no updater logic of its own: every stage/check/install decision is
// made here or in internal/updater, never duplicated in JavaScript.
func (a *API) registerUpdateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/system/update/status", a.updateStatus)
	mux.HandleFunc("GET /api/admin/system/update/history", a.updateHistory)
	mux.HandleFunc("POST /api/admin/system/update/check", a.updateCheck)
	mux.HandleFunc("POST /api/admin/system/update/install", a.updateInstall)
	mux.HandleFunc("POST /api/admin/system/update/channel", a.updateChannel)
	mux.HandleFunc("GET /api/admin/system/os-packages", a.osPackageStatus)
	mux.HandleFunc("POST /api/admin/system/os-packages/start", a.osPackageStart)
	mux.HandleFunc("GET /api/admin/system/os-update", a.osUpdateStatus)
	mux.HandleFunc("POST /api/admin/system/os-update", a.osUpdateStart)
	mux.HandleFunc("GET /api/admin/system/dietpi", a.dietPiUpdateStatus)
	mux.HandleFunc("POST /api/admin/system/dietpi/start", a.dietPiUpdateStart)
}

var updateStatusPath = "/var/lib/mupibox-ng/updates/status.json"

// The update service has a 30-minute systemd timeout. Its durable JSON can
// survive a crashed updater or be left behind by older acceptance tests.
// Never report an hours-old "running" record as a live operation.
const updateStatusStaleAfter = 2 * time.Hour

func staleUpdateStatus(status updater.Status, path string, now time.Time) updater.Status {
	if status.State != updater.StateRunning {
		return status
	}
	file, err := os.Stat(path)
	if err != nil || file.ModTime().After(now) || now.Sub(file.ModTime()) < updateStatusStaleAfter {
		return status
	}
	status.State = updater.StateFailed
	status.Stage = updater.StageFailed
	status.Progress = nil
	status.Error = "Update unterbrochen: Seit über zwei Stunden keine neue Statusmeldung"
	status.Message = status.Error
	return status
}

func (a *API) updateSettings() (store.UpdateSettings, error) {
	if a.Store == nil {
		return store.UpdateSettings{Channel: "auto", ManifestSource: "https://releases.mupibox.de/manifest.json"}, nil
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		return store.UpdateSettings{}, err
	}
	if !ok {
		return store.UpdateSettings{Channel: "auto", ManifestSource: "https://releases.mupibox.de/manifest.json"}, nil
	}
	return settings.Update, nil
}

// unsignedSourceAllowed refuses a manifest source without signature
// enforcement while no Admin password is configured. The root updater
// installs whatever such a manifest lists, so on an unprotected first-run
// box any LAN client could otherwise run its own code as root. Checked at
// install time too, because backup restore and PUT /api/admin/settings can
// also store a source.
func (a *API) unsignedSourceAllowed(w http.ResponseWriter, source string) bool {
	if updater.ManifestSignatureRequired(source) {
		return true
	}
	_, protected, err := a.adminPasswordHash()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return false
	}
	if !protected {
		problem(w, http.StatusConflict, errors.New("set an Admin password before using a manifest source other than releases.mupibox.de"))
		return false
	}
	return true
}

func (a *API) updateStatus(w http.ResponseWriter, r *http.Request) {
	settings, err := a.updateSettings()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	status, err := updater.NewStatusStore(updateStatusPath).Read()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	status = staleUpdateStatus(status, updateStatusPath, time.Now())
	if status.CurrentVersion == "" {
		status.CurrentVersion = a.Version
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"status":          status,
		"current_version": a.Version,
		"channel":         settings.Channel,
		"manifest_source": settings.ManifestSource,
		"configured":      settings.ManifestSource != "",
		// official_source: the manifest must carry the release signature.
		// Other sources are only authenticated when they publish a valid
		// signature; the Admin UI warns about them (FINDING-012).
		"official_source": updater.ManifestSignatureRequired(settings.ManifestSource),
	})
}

func (a *API) updateHistory(w http.ResponseWriter, r *http.Request) {
	settings, err := a.updateSettings()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	if settings.ManifestSource == "" {
		problem(w, http.StatusPreconditionFailed, errors.New("no manifest source configured"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	history, err := updater.LoadReleaseHistory(ctx, settings.ManifestSource)
	if err != nil {
		// Before the very first public release history.json does not exist yet.
		// Treat that one state as a valid empty history only when the signed
		// manifest itself confirms that no channel has a published release.
		manifest, manifestErr := updater.DefaultManifestFetcher(ctx, settings.ManifestSource)
		emptyManifest := manifestErr == nil && manifest != nil
		if emptyManifest {
			for _, release := range manifest.Channels {
				if release != nil {
					emptyManifest = false
					break
				}
			}
		}
		if !emptyManifest {
			problem(w, http.StatusBadGateway, err)
			return
		}
		history = &updater.ReleaseHistory{Schema: 1, Releases: []updater.ReleaseHistoryEntry{}}
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"history": history, "channel": settings.Channel, "current_version": a.Version,
	})
}

func (a *API) updateCheck(w http.ResponseWriter, r *http.Request) {
	settings, err := a.updateSettings()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	if settings.ManifestSource == "" {
		problem(w, http.StatusPreconditionFailed, errors.New("no manifest source configured yet -- set one via /api/admin/system/update/channel first"))
		return
	}
	engine := updater.New(updater.Layout{Root: "/opt/mupibox-release"}, updater.PersistentPaths{}, "", nil, nil, nil, nil)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	release, available, err := engine.Check(ctx, settings.ManifestSource, updater.Channel(settings.Channel))
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"release": release, "update_available": available, "channel": settings.Channel,
	})
}

func (a *API) updateInstall(w http.ResponseWriter, r *http.Request) {
	settings, err := a.updateSettings()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	if settings.ManifestSource == "" {
		problem(w, http.StatusPreconditionFailed, errors.New("no manifest source configured"))
		return
	}
	if !a.unsignedSourceAllowed(w, settings.ManifestSource) {
		return
	}
	if a.Connectivity == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
		return
	}
	if !a.pluginUpdatesIdle(w) {
		return
	}
	var request struct {
		Version string `json:"version"`
	}
	if err := decode(w, r, &request); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	if request.Version == "" {
		problem(w, http.StatusBadRequest, errors.New("version is required"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if _, err := updater.ResolveExactRelease(ctx, settings.ManifestSource, updater.Channel(settings.Channel), request.Version); err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	if osJob, _, osErr := getOSPackageState(); osErr == nil && osJob != nil && osJob.State == "running" {
		problem(w, http.StatusConflict, errors.New("OS package upgrade is running; wait before installing a MuPiBox release"))
		return
	}
	// Again: resolving the release took a while.
	if !a.pluginUpdatesIdle(w) {
		return
	}
	if err := a.Connectivity.StartArtifactUpdate(r.Context(), request.Version, settings.ManifestSource, settings.Channel); err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	jsonResponse(w, http.StatusAccepted, map[string]any{"started": true, "target": request.Version, "notice": "services will restart during the update"})
}

func (a *API) updateChannel(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
		return
	}
	var request struct {
		Channel        string `json:"channel"`
		ManifestSource string `json:"manifest_source"`
		// ConfirmCustomSource is the deliberate opt-in for a manifest source
		// other than releases.mupibox.de: such updates run as root and are
		// only authenticated if the source publishes a valid signature.
		ConfirmCustomSource bool `json:"confirm_custom_source"`
	}
	if err := decode(w, r, &request); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	if !ok {
		problem(w, http.StatusServiceUnavailable, errors.New("box settings not initialized"))
		return
	}
	previousSource := settings.Update.ManifestSource
	settings.Update = store.UpdateSettings{
		Channel: request.Channel, ManifestSource: request.ManifestSource,
		AutoPromotionMigrated: true,
	}
	settings = store.NormalizeBoxSettings(settings)
	if err := store.ValidateBoxSettings(settings); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	if !a.unsignedSourceAllowed(w, settings.Update.ManifestSource) {
		return
	}
	// A newly entered custom source needs the explicit confirmation; one
	// that is already configured stays usable (e.g. when only the channel
	// changes), so existing installations keep working.
	if source := settings.Update.ManifestSource; !updater.ManifestSignatureRequired(source) && source != previousSource && !request.ConfirmCustomSource {
		jsonResponse(w, http.StatusConflict, map[string]string{
			"error": "confirm the custom update source: updates from it are installed with full system rights and are only verified if it publishes a valid signature",
			"code":  "custom_source_confirmation_required",
		})
		return
	}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		problem(w, http.StatusInternalServerError, err)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"channel": settings.Update.Channel, "manifest_source": settings.Update.ManifestSource})
}
