package server

import (
	"slices"
	"strings"

	"mupibox/internal/store"
)

// Stations, podcasts and TIDAL entries have other IDs on every box. The card
// table therefore names them by address, so another box finds its own.

// portableRFIDTarget is what the table shows for a binding.
func (a *API) portableRFIDTarget(b store.RFIDBinding) (kind, address string) {
	switch b.TargetType {
	case "radio-station":
		if station, found, err := a.Store.GetRadioStationByID(b.TargetID); err == nil && found {
			return "radio-station", station.StreamURL
		}
	case "navigation-row":
		if row, ok := a.homeRow(func(r HomeRowConfig) bool { return r.ID == b.TargetID }); ok {
			switch row.Provider {
			case "podcast":
				return "podcast", row.SourceRef
			case "tidal":
				return "tidal", row.SourceType + ":" + row.SourceRef
			case "radio":
				if stations, err := a.Store.ListRadioStations(row.ID); err == nil && len(stations) == 1 {
					return "radio-station", stations[0].StreamURL
				}
			}
		}
	}
	return b.TargetType, b.TargetID
}

func (a *API) homeRow(match func(HomeRowConfig) bool) (HomeRowConfig, bool) {
	for _, c := range a.currentHomeConfig().Categories {
		if i := slices.IndexFunc(c.Rows, match); i >= 0 {
			return c.Rows[i], true
		}
	}
	return HomeRowConfig{}, false
}

// localRFIDTarget finds on this box what a table line names. bound is what the
// card plays now; it wins if it already is what the line says.
func (a *API) localRFIDTarget(kind, address string, bound store.RFIDBinding) (targetType, targetID string, ok bool) {
	if bound.TargetType != "" {
		if k, v := a.portableRFIDTarget(bound); k == kind && v == address {
			return bound.TargetType, bound.TargetID, true
		}
	}
	switch kind {
	case "podcast":
		row, found := a.homeRow(func(r HomeRowConfig) bool { return r.Provider == "podcast" && !r.Collection && r.SourceRef == address })
		return "navigation-row", row.ID, found
	case "tidal":
		sourceType, ref, _ := strings.Cut(address, ":")
		row, found := a.homeRow(func(r HomeRowConfig) bool {
			return r.Provider == "tidal" && r.SourceType == sourceType && r.SourceRef == ref
		})
		return "navigation-row", row.ID, found && a.validateRFIDAssignmentTarget("navigation-row", row.ID) == nil
	case "radio-station":
		if _, found, err := a.Store.GetRadioStationByID(address); err == nil && found {
			return kind, address, true
		}
		for _, c := range a.currentHomeConfig().Categories {
			for _, row := range c.Rows {
				if row.Provider != "radio" {
					continue
				}
				stations, err := a.Store.ListRadioStations(row.ID)
				if err != nil {
					continue
				}
				for _, s := range stations {
					if s.StreamURL == address {
						return kind, s.ID, true
					}
				}
			}
		}
		return "", "", false
	case "local-folder":
		lib := a.librarySnapshot()
		if lib == nil {
			return "", "", false
		}
		_, found := lib.Folder(address)
		return kind, address, found
	}
	return kind, address, a.validateRFIDCardAssignmentTarget(kind, address) == nil
}
