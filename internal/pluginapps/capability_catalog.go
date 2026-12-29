package pluginapps

import (
	"context"
	"encoding/json"
	"time"
)

// Optional feed for explicitly supported permissions. Older firmware never
// reads this feed, so new permissions cannot invalidate its base catalog.
func (s *CatalogService) appendCapabilityCatalog(ctx context.Context, c *Catalog) {
	if !s.AllowCapabilityCatalog {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, err := getLimited(ctx, s.client(), CapabilityCatalogURL, 32<<10)
	if err != nil {
		return
	}
	var ext Catalog
	if json.Unmarshal(raw, &ext) != nil {
		return
	}
	mergeCapabilityCatalog(c, ext)
}

func mergeCapabilityCatalog(c *Catalog, ext Catalog) {
	if ext.Schema != 1 || len(ext.Apps) > 64 {
		return
	}
	seen := map[string]bool{}
	for _, e := range ext.Apps {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		var required []string
		switch e.ID {
		case "community.mupi-football":
			required = []string{"football", "storage"}
		case "community.mupi-weather":
			required = []string{"weather", "storage", "audio"}
		case "community.usb-cd-player":
			required = []string{"optical-media"}
		case "community.fotospass":
			required = []string{"camera", "photo-save", "shared-assets", "photo-import", "storage"}
		case "community.buecherkiste":
			required = []string{"shared-assets", "audio", "storage", "media-library", "media-library-control", "playback-control"}
		case "community.five-buttons":
			// Both the legacy remote and the reviewed album-favorite variant
			// are supported; no other capability expansion is accepted.
			required = []string{"storage", "playback-control"}
			if SamePermissions(e.Permissions, []string{"storage", "playback-control", "media-library-control"}) {
				required = []string{"storage", "playback-control", "media-library-control"}
			}
		default:
			continue
		}
		if !SamePermissions(e.Permissions, required) || ValidateCatalog(Catalog{Schema: 1, Apps: []CatalogEntry{e}}) != nil {
			continue
		}
		if old, exists := c.Find(e.ID); exists {
			if CompareVersions(e.Version, old.Version) <= 0 {
				continue
			}
			for i := range c.Apps {
				if c.Apps[i].ID == e.ID {
					if e.PublishedAt == "" {
						e.PublishedAt = c.Apps[i].PublishedAt
					}
					if e.StoreCategory == "" {
						e.StoreCategory = c.Apps[i].StoreCategory
					}
					c.Apps[i] = e
					break
				}
			}
		} else if len(c.Apps) < 64 {
			c.Apps = append(c.Apps, e)
		}
	}
}
