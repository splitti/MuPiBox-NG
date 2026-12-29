package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"mupibox/internal/store"
)

// profileHomeConfig keeps what the view of a child shows. Physical files,
// provider credentials and metadata remain box-wide.
func profileHomeConfig(cfg HomeConfig, view *childView) HomeConfig {
	if view == nil {
		return cfg
	}
	out := HomeConfig{Categories: []HomeCategoryConfig{}}
	for _, cat := range cfg.Categories {
		c := cat
		c.Rows = []HomeRowConfig{}
		for _, row := range cat.Rows {
			if view.row(row.ID) {
				row.view = view
				c.Rows = append(c.Rows, row)
			}
		}
		if len(c.Rows) > 0 {
			out.Categories = append(out.Categories, c)
		}
	}
	return out
}
func (a *API) profileHomeConfig() HomeConfig {
	return profileHomeConfig(a.currentHomeConfig(), a.currentChildView())
}

// validateProfileLibraryRows drops rows of the saved list that were removed
// from the box since, and refuses unknown new ones.
func validateProfileLibraryRows(nav store.Navigation, ids, saved []string) ([]string, error) {
	if len(ids) > store.MaxProfileRows {
		return nil, fmt.Errorf("maximum of %d assigned media rows", store.MaxProfileRows)
	}
	available := map[string]bool{}
	for _, cat := range nav.Categories {
		for _, row := range cat.Rows {
			available[row.ID] = true
		}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if !available[id] && slices.Contains(saved, id) {
			continue
		}
		if id != strings.TrimSpace(id) || !available[id] || seen[id] {
			return nil, errors.New("unknown or duplicate media row")
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

func profileLibraryRestricted(r store.ParentalRuntimeState) bool {
	p, ok := r.CurrentProfile()
	return ok && p.LibraryRestricted
}

// Validate against the stored shared catalog without fetching provider
// metadata or exposing account credentials. Selections are presentation
// subscriptions, not a provider API authorization boundary.
func (a *API) validateProfileSpotifyItems(ids, saved []string) ([]string, error) {
	if len(ids) > 2000 {
		return nil, errors.New("maximum of 2000 selected Spotify items")
	}
	items, err := a.Store.ListAllSpotifyContentItems()
	if err != nil {
		return nil, err
	}
	available := map[string]bool{}
	for _, it := range items {
		available[it.ID] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if !available[id] && slices.Contains(saved, id) {
			continue
		}
		if !available[id] || seen[id] {
			return nil, errors.New("unknown or duplicate Spotify item")
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}
func profileSpotifyItemAllowed(row HomeRowConfig, id string) bool {
	return row.view.item(id)
}
