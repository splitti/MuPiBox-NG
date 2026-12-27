package pluginapps

import "testing"

func TestManifestIntegrations(t *testing.T) {
	base := Manifest{APIVersion: "1", ID: "community.lamp", Name: "Lamp", Version: "1.0.0", Runtime: "web", Entry: "index.html", Permissions: []string{"wled", "storage"}}
	assets := map[string]bool{"index.html": true}
	light := Integration{Point: "smart-home", Use: "wled"}
	for name, c := range map[string]struct {
		requires *Requires
		list     []Integration
		ok       bool
	}{
		"none":               {nil, nil, true},
		"complete":           {&Requires{NG: "1.2.0"}, []Integration{light}, true},
		"empty requirement":  {&Requires{}, nil, true},
		"bad version":        {&Requires{NG: "next"}, nil, false},
		"wrong point":        {nil, []Integration{{Point: "provider", Use: "wled"}}, false},
		"unknown":            {nil, []Integration{{Point: "provider", Use: "storage"}}, false},
		"twice":              {nil, []Integration{light, light}, false},
		"without permission": {nil, []Integration{{Point: "provider", Use: "audiobookshelf"}}, false},
	} {
		m := base
		m.Requires, m.Integrations = c.requires, c.list
		if err := ValidateManifest(m, assets); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range IntegrationNames() {
		if ValidatePermissions([]string{name}) != nil {
			t.Error("no permission named", name)
		}
	}
}
