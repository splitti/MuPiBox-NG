package store

import "testing"

func TestHomeCategoryAndThemeValidation(t *testing.T) {
	v := ContentDisplaySettings{CommunityCategoryTargets: map[string]string{"community-games": "music"}, CommunityAppTargets: map[string]string{"community.app": "radio"}, HomeCategoryOrder: []string{"__favorites", "music", "community-tools"}}
	if err := validateHomeCategorySettings(v); err != nil {
		t.Fatal(err)
	}
	v.CommunityCategoryTargets["unknown"] = "music"
	if validateHomeCategorySettings(v) == nil {
		t.Fatal("accepted unknown group")
	}
	delete(v.CommunityCategoryTargets, "unknown")
	v.HomeCategoryOrder = append(v.HomeCategoryOrder, "music")
	if validateHomeCategorySettings(v) == nil {
		t.Fatal("accepted duplicate order ID")
	}
	theme := map[string]ThemeNightSettings{"classic.test": {Mode: "auto", From: "20:00", Until: "08:00", DuringQuietTime: true}}
	if err := validateThemeNightSettings(theme); err != nil {
		t.Fatal(err)
	}
	theme["classic.test"] = ThemeNightSettings{Mode: "auto", From: "24:00", Until: "08:00"}
	if validateThemeNightSettings(theme) == nil {
		t.Fatal("accepted invalid time")
	}
	theme["classic.test"] = ThemeNightSettings{Mode: "auto", From: "08:00", Until: "08:00"}
	if validateThemeNightSettings(theme) == nil {
		t.Fatal("accepted identical times")
	}
}
