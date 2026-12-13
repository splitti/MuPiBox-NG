package store

import "testing"

func TestDirectTIDALNavigationSafeReferences(t *testing.T) {
	cases := []struct {
		kind, id string
		ok       bool
	}{
		{"album", "20115556", true},
		{"artist", "123", true},
		{"track", "124", true},
		{"playlist", "f47ac10b-58cc-4372-a567-0e02b2c3d479", true},
		{"library", "mine", true},
		{"album", "../../etc/passwd", false},
		{"artist", "nonnumeric", false},
		{"library", "other", false},
		{"playlist", "https://tidal.com/playlist/test", false},
		{"stream", "123", false},
	}
	for _, test := range cases {
		nav := Navigation{Categories: []Category{{
			ID: "music", Labels: map[string]string{"de": "Musik"},
			Rows: []Row{{ID: "tidal-entry", Labels: map[string]string{"de": "TIDAL"},
				Provider: "tidal", SourceType: test.kind, SourceRef: test.id}},
		}}}
		err := ValidateNavigation(nav)
		if (err == nil) != test.ok {
			t.Errorf("%s / %s accepted=%v wanted=%v err=%v", test.kind, test.id, err == nil, test.ok, err)
		}
	}
	if !ValidParentalProviders["tidal"] {
		t.Fatal("TIDAL is not blockable by parental controls")
	}
}
