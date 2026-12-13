package store

import (
	"errors"
	"regexp"
	"strings"
)

// Category IDs refer to the configured library. Missing/deleted IDs never
// select another category. Values are bundled pictograms, never image URLs.
func validateClassicCategories(categories map[string]string) error {
	if len(categories) > 256 {
		return errors.New("classic home supports up to 256 categories")
	}
	for id, icon := range categories {
		if strings.TrimSpace(id) == "" || len(id) > 256 {
			return errors.New("invalid classic home category ID")
		}
		switch icon {
		case "book", "music", "radio", "star", "heart", "game", "moon", "animal":
		default:
			return errors.New("unknown classic home symbol")
		}
	}
	return nil
}

func validateClassicHiddenCategories(categories map[string]bool) error {
	if len(categories) > 256 {
		return errors.New("classic home supports up to 256 hidden categories")
	}
	for id, hidden := range categories {
		if strings.TrimSpace(id) == "" || len(id) > 256 || !hidden {
			return errors.New("invalid hidden classic home category")
		}
	}
	return nil
}

var communityHomeGroupIDs = map[string]bool{"community-games": true, "community-creative": true, "community-learning": true, "community-tools": true, "community-other": true}
var homeAppID = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+$`)

func validateHomeCategorySettings(v ContentDisplaySettings) error {
	if len(v.CommunityCategoryTargets) > 5 || len(v.CommunityAppTargets) > 1024 || len(v.HomeCategoryOrder) > 1024 {
		return errors.New("too many home category settings")
	}
	for group, target := range v.CommunityCategoryTargets {
		if !communityHomeGroupIDs[group] || !validID.MatchString(target) {
			return errors.New("invalid community category assignment")
		}
	}
	for app, target := range v.CommunityAppTargets {
		if len(app) > 100 || !homeAppID.MatchString(app) || !validID.MatchString(target) {
			return errors.New("invalid community app assignment")
		}
	}
	seen := map[string]bool{}
	for _, id := range v.HomeCategoryOrder {
		if (id != "__favorites" && !validID.MatchString(id)) || seen[id] {
			return errors.New("invalid home category order")
		}
		seen[id] = true
	}
	return nil
}
