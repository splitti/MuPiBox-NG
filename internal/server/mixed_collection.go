package server

import (
	"encoding/json"
	"mupibox/internal/store"
	"strings"
)

// A mixed collection references existing media rows from the same category.
// The referenced rows retain their normal provider-specific playback targets,
// progress and covers. There is no duplication of media or external accounts.
func mixedCollectionIDs(sourceRef string) []string {
	var ids []string
	if err := json.Unmarshal([]byte(sourceRef), &ids); err != nil {
		return nil
	}
	return ids
}

func mixedCollectionMemberIDs(rows []HomeRowConfig) map[string]bool {
	grouped := make(map[string]bool)
	available := make(map[string]bool, len(rows))
	for _, row := range rows {
		available[row.ID] = true
	}
	for _, row := range rows {
		if row.Provider != "mixed-collection" {
			continue
		}
		for _, id := range mixedCollectionIDs(row.SourceRef) {
			if available[id] {
				grouped[id] = true
			}
		}
	}
	return grouped
}

func (a *API) mixedCollectionItems(row HomeRowConfig) []HomeItem {
	if row.Provider != "mixed-collection" || !rowIsCollection(row) {
		return nil
	}
	cfg := a.profileHomeConfig()
	parental := a.parentalSettings()
	for _, category := range cfg.Categories {
		for _, candidate := range category.Rows {
			if candidate.ID == row.ID && candidate.Provider == "mixed-collection" {
				return a.mixedCollectionWalk(row, category.Rows, parental, map[string]bool{}, 1)
			}
		}
	}
	return nil
}

func (a *API) mixedCollectionWalk(row HomeRowConfig, rows []HomeRowConfig, parental store.ParentalControlSettings, visiting map[string]bool, depth int) []HomeItem {
	if depth > 8 || visiting[row.ID] {
		return nil
	}
	visiting[row.ID] = true
	defer delete(visiting, row.ID)
	choices := make(map[string]HomeRowConfig, len(rows))
	for _, candidate := range rows {
		choices[candidate.ID] = candidate
	}
	items := make([]HomeItem, 0)
	used := make(map[string]bool)
	for _, id := range mixedCollectionIDs(row.SourceRef) {
		id = strings.TrimSpace(id)
		member, ok := choices[id]
		if !ok || used[id] || parentalProviderBlocked(parental, member.Provider) {
			continue
		}
		used[id] = true
		if member.Provider == "mixed-collection" {
			if visiting[id] || depth >= 8 {
				continue
			}
			children := a.mixedCollectionWalk(member, rows, parental, visiting, depth+1)
			children = prepareCollectionChildren(member, children)
			children = parentalFilterItems(parental, children)
			if len(children) > 0 {
				items = append(items, a.collectionHomeItem(member, children))
			}
			continue
		}
		// A selected local directory may represent dozens of Hörspiel folders.
		// When "direct children" is enabled on that member, expand precisely
		// one level inside the mixed collection rather than rendering another
		// identical Disney container. A playable leaf remains a single card.
		if member.Provider == "local-library" && member.SourceType == "path" && member.Collection {
			if children := a.localBrowseHomeItems(member.SourceRef); len(children) > 0 {
				items = append(items, parentalFilterItems(parental, children)...)
				continue
			}
		}
		items = append(items, parentalFilterItems(parental, a.homeItemsForRow(member))...)
	}
	return items
}
