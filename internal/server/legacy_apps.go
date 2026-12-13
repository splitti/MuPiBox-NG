package server

import (
	"fmt"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

// Called once at service startup, before accepting Admin or touch requests.
// No download, permission escalation, replacement or change to an already
// disabled app. A failed migration leaves the marker unset for the next boot.
func MigrateLegacyCommunityApps(db *store.Store) error {
	return migrateLegacyCommunityApps(db, pluginAppManager())
}
func migrateLegacyCommunityApps(db *store.Store, manager *pluginapps.Manager) error {
	selected, err := db.LegacyAppSelection()
	if err != nil || !selected.Pending {
		return err
	}
	if len(selected.IDs) == 0 {
		return db.CompleteLegacyAppMigration(false)
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		return err
	}
	installed, err := manager.List()
	if err != nil {
		return err
	}
	selectedIDs := map[string]bool{}
	for _, id := range selected.IDs {
		selectedIDs[id] = true
	}
	enable := settings.Services.CommunityApps != nil && settings.Services.CommunityApps.Enabled
	if !enable {
		enable = true
		// Do not accidentally unlock unrelated apps behind a disabled global
		// Community switch. The administrator can enable it explicitly.
		for _, app := range installed {
			if app.Enabled && !selectedIDs[app.ID] {
				enable = false
				break
			}
		}
	}
	for _, id := range selected.IDs {
		if err = manager.InstallLegacySeed(id); err != nil {
			return fmt.Errorf("migrate %s: %w", id, err)
		}
	}
	return db.CompleteLegacyAppMigration(enable)
}
