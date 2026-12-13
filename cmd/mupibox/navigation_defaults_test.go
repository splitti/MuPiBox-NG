package main

import "testing"

func TestDefaultNavigationHasAdminLanguageLabels(t *testing.T) {
	nav := defaultNavigation()
	wantLanguages := []string{"de", "en", "fr", "es", "it", "nl", "sv"}
	if len(nav.Categories) == 0 {
		t.Fatal("default navigation has no categories")
	}
	for _, category := range nav.Categories {
		for _, language := range wantLanguages {
			if category.Labels[language] == "" {
				t.Fatalf("default category %q missing %s label: %#v", category.ID, language, category.Labels)
			}
		}
	}
	if got := nav.Categories[0].Labels["en"]; got != "Audiobooks" {
		t.Fatalf("English Admin default category label = %q, want Audiobooks", got)
	}
	if got := nav.Categories[1].Labels["en"]; got != "Music" {
		t.Fatalf("English Admin default category label = %q, want Music", got)
	}
	if len(nav.Categories[1].Rows) != 1 || nav.Categories[1].Rows[0].Labels["en"] != "Local media" {
		t.Fatalf("English local-media default is not localized: %#v", nav.Categories[1].Rows)
	}
}
