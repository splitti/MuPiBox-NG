package pluginapps

import (
	"context"
	"encoding/json"
	"time"
)

// Separate opt-in feed: alpha 84 and older validate every permission in the
// original catalog and must never lose access to it because of new SDK rights.
func (s *CatalogService) appendExtended(ctx context.Context, c *Catalog) {
	if !s.AllowExtended || len(c.Apps) >= 64 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, err := getLimited(ctx, s.client(), ExtendedCatalogURL, 32<<10)
	if err != nil {
		return
	}
	var extension Catalog
	if json.Unmarshal(raw, &extension) != nil || ValidateCatalog(extension) != nil {
		return
	}
	for _, e := range extension.Apps {
		var required string
		switch e.ID {
		case "official.cover-memory":
			required = "cover-art"
		case "official.mupi-malbuch":
			required = "coloring-pages"
		default:
			continue
		}
		if !SamePermissions(e.Permissions, []string{required}) {
			continue
		}
		if _, exists := c.Find(e.ID); exists || len(c.Apps) >= 64 {
			continue
		}
		c.Apps = append(c.Apps, e)
	}
}
