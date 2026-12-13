package server

import (
	"context"
	"errors"
	"net/http"
)

func tidalExperimentalBuildAllowed() bool { return false }

// The public build never starts or connects to the experimental TIDAL client.
// No TIDAL binaries, credentials, playback URLs or dependencies are shipped.
func (a *API) registerTIDALRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/tidal/status", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, map[string]any{
			"available":     false,
			"authenticated": false,
			"enabled":       false,
			"reason":        "TIDAL is not approved and is absent from public builds",
		})
	})
}

// Public builds cannot use the private native TIDAL provider.
func (a *API) tidalHomeItemsForRow(row HomeRowConfig) []HomeItem { return []HomeItem{} }
func (a *API) browseTIDALContent(ctx context.Context, target ContentBrowseTarget) (ProviderContentResponse, error) {
	return ProviderContentResponse{}, errors.New("TIDAL direct provider is unavailable")
}
func (a *API) executeTIDALPlaybackTarget(ctx context.Context, target PlaybackTarget) error {
	return errors.New("TIDAL direct provider is unavailable")
}

// Public search must never query an unapproved native TIDAL bridge.
func (a *API) searchTIDALCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	return nil, errors.New("TIDAL direct provider is unavailable")
}

func (a *API) haTidalStatus(context.Context) (providerStatus, bool) { return providerStatus{}, false }
func (a *API) revokePrivateTIDALRuntime(ctx context.Context) error  { return nil }

func (a *API) tidalPlayerReady() bool { return false }
