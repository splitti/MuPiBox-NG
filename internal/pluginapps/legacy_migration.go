package pluginapps

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// The original apps were offline. Keep that property on update: the exact
// reviewed community packages are migration-only installation seeds, not
// built-in games. Existing installations are never updated or re-enabled.
//
//go:embed migration_packages/*.mupiapp migration_packages/seeds.json
var legacySeeds embed.FS

func (m *Manager) InstallLegacySeed(id string) error {
	if !CheckID(id) {
		return os.ErrNotExist
	}
	if _, err := os.Lstat(filepath.Join(m.appsDir(), id)); err == nil {
		// Even an invalid existing installation is not ours to replace.
		_, err = m.Lookup(id)
		return err
	} else if !os.IsNotExist(err) {
		return err
	}
	raw, err := legacySeeds.ReadFile("migration_packages/seeds.json")
	if err != nil {
		return err
	}
	var seeds []struct {
		App       CatalogEntry `json:"app"`
		Signature string       `json:"signature"`
	}
	if err = json.Unmarshal(raw, &seeds); err != nil {
		return err
	}
	for _, seed := range seeds {
		e := seed.App
		if e.ID != id {
			continue
		}
		if err = ValidateCatalog(Catalog{Schema: 1, Apps: []CatalogEntry{e}}); err != nil {
			return err
		}
		data, err := legacySeeds.ReadFile("migration_packages/" + e.Asset)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != e.SHA256 {
			return errors.New("migration package digest mismatch")
		}
		e.notesSignature = seed.Signature
		_, err = m.InstallCatalog(data, e.Permissions, e)
		return err
	}
	return fmt.Errorf("no reviewed legacy seed for %q", id)
}
