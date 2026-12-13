package server

import (
	"errors"
	"mupibox/internal/store"
	"strings"
)

// Profiles choose their own subset of the shared configured media rows.
// Physical files, provider credentials and metadata remain box-wide.
func profileHomeConfig(cfg HomeConfig, r store.ParentalRuntimeState) HomeConfig {
	p, ok := r.CurrentProfile()
	if !ok || (!p.LibraryRestricted && !p.SpotifyRestricted) {
		return cfg
	}
	allowed := map[string]bool{}
	for _, id := range p.LibraryRows {
		allowed[id] = true
	}
	var spotifyItems map[string]bool
	if p.SpotifyRestricted {
		spotifyItems = map[string]bool{}
		for _, id := range p.SpotifyItems {
			spotifyItems[id] = true
		}
	}
	out := HomeConfig{Categories: []HomeCategoryConfig{}}
	for _, cat := range cfg.Categories {
		c := cat
		c.Rows = []HomeRowConfig{}
		for _, row := range cat.Rows {
			if !p.LibraryRestricted || allowed[row.ID] {
				if row.Provider == "spotify" {
					row.profileSpotifyItems = spotifyItems
				}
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
	return profileHomeConfig(a.currentHomeConfig(), a.parentalRuntimeSnapshot())
}
func validateProfileLibraryRows(nav store.Navigation, ids []string) ([]string, error) {
	if len(ids) > 100 {
		return nil, errors.New("maximum of 100 assigned media rows")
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
func (a *API) validateProfileSpotifyItems(ids []string) ([]string, error) {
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
		if !available[id] || seen[id] {
			return nil, errors.New("unknown or duplicate Spotify item")
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}
func profileSpotifyItemAllowed(row HomeRowConfig, id string) bool {
	return row.profileSpotifyItems == nil || row.profileSpotifyItems[id]
}
