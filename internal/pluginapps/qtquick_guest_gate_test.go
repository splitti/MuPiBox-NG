package pluginapps

import "testing"

// Do not weaken this guard just to ship the native game's draft archive.
// Full QML packages are executable and must wait for the audited guest
// sandbox, app-owned broker, Wayland compositor and hardware rollback.
func TestExecutableQMLCommunityPackagesRemainBlocked(t *testing.T) {
	assets := map[string]bool{
		"MupiNotesCommunity.qml": true,
		"MupiGame.qml":           true,
		"MupiGameLogic.js":       true,
	}
	draft := Manifest{
		APIVersion:  "1",
		ID:          "official.mupi-lost-notes",
		Name:        "MuPi und die verlorenen Noten",
		Version:     "0.1.0-dev.1",
		Runtime:     "qtquick",
		Entry:       "MupiNotesCommunity.qml",
		Permissions: []string{"controller", "audio", "storage"},
	}
	if err := ValidateManifest(draft, assets); err == nil {
		t.Fatal("untrusted QML runtime accidentally accepted by release package validator")
	}
	if validPath("MupiGame.qml") {
		t.Fatal("executable QML unexpectedly accepted as an installed package file")
	}
	draft.Runtime = "qtquick-scene"
	if err := ValidateManifest(draft, assets); err == nil {
		t.Fatal("executable QML masqueraded as a passive Qt JSON scene")
	}
}
