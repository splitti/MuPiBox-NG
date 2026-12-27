package pluginapps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

// Requires names what an app needs from the box.
type Requires struct {
	NG string `json:"ng,omitempty"`
}

// Integration says which built-in function of the box an app is made for. It
// only describes: the code stays in the core, and the permission decides.
type Integration struct {
	Point string `json:"point"`
	Use   string `json:"use"`
}

// integrationPoints maps every integration, named like its permission, to the
// place where parents find it.
var integrationPoints = map[string]string{
	"audiobookshelf": "provider",
	"homeassistant":  "smart-home",
	"links":          "links",
	"wled":           "smart-home",
}

// IntegrationNames lists all integrations in a fixed order.
func IntegrationNames() []string {
	names := make([]string, 0, len(integrationPoints))
	for name := range integrationPoints {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// NeedsNewerError tells which release an app was made for.
type NeedsNewerError struct{ NG string }

func (e *NeedsNewerError) Error() string        { return "the app needs MuPiBox NG " + e.NG + " or newer" }
func (e *NeedsNewerError) Is(target error) bool { return target == ErrIncompatible }

// CheckHost reads nothing but the required release. It comes before the full
// check: a package for a later release may use permissions and fields this
// version cannot know, and parents should be told why it does not fit. What
// else is wrong with the package is left to the full check.
func CheckHost(blob []byte, host string) error {
	if len(blob) == 0 || int64(len(blob)) > MaxArchiveBytes {
		return nil
	}
	archive, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return nil
	}
	for _, f := range archive.File {
		if f.Name != "manifest.json" {
			continue
		}
		file, err := f.Open()
		if err != nil {
			return nil
		}
		raw, err := io.ReadAll(io.LimitReader(file, int64(MaxManifestBytes)+1))
		file.Close()
		var manifest struct {
			Requires json.RawMessage `json:"requires"`
		}
		var requires struct {
			NG string `json:"ng"`
		}
		if err != nil || uint64(len(raw)) > MaxManifestBytes || json.Unmarshal(raw, &manifest) != nil || json.Unmarshal(manifest.Requires, &requires) != nil {
			return nil
		}
		if semver.MatchString(requires.NG) && !HostSupports(host, requires.NG) {
			return &NeedsNewerError{NG: requires.NG}
		}
		return nil
	}
	return nil
}

func validateIntegrations(a Manifest) error {
	if a.Requires != nil && a.Requires.NG != "" && !semver.MatchString(a.Requires.NG) {
		return errors.New("requires.ng is not a version")
	}
	if len(a.Integrations) > len(integrationPoints) {
		return errors.New("too many integrations")
	}
	seen := map[string]bool{}
	for _, i := range a.Integrations {
		point, known := integrationPoints[i.Use]
		if !known || point != i.Point {
			return fmt.Errorf("integration %q at %q is unknown to this version of MuPiBox NG", i.Use, i.Point)
		}
		if seen[i.Use] {
			return fmt.Errorf("integration %q is listed twice", i.Use)
		}
		seen[i.Use] = true
		if !hasPermission(a.Permissions, i.Use) {
			return fmt.Errorf("integration %q needs the permission of the same name", i.Use)
		}
	}
	return nil
}

// PermissionUse lists the installed apps that ask for a permission, and those
// among them that are enabled and still hold it. It does not wait for a
// running installation.
func (m *Manager) PermissionUse(permission string) (installed, active []string) {
	entries, err := os.ReadDir(m.appsDir())
	if err != nil {
		return nil, nil
	}
	for _, entry := range entries {
		if !entry.IsDir() || !CheckID(entry.Name()) {
			continue
		}
		app, err := m.Lookup(entry.Name())
		if err != nil || !hasPermission(app.Permissions, permission) {
			continue
		}
		installed = append(installed, app.ID)
		if granted, err := m.EffectivePermissions(app.ID); err == nil && slices.Contains(granted, permission) {
			active = append(active, app.ID)
		}
	}
	return installed, active
}
