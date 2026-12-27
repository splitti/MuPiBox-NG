package pluginapps

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
)

// StoreFeedURL is the catalog for boxes from 1.2.0 on. It replaces the split
// feeds that keep older boxes working: every entry stands for itself, unknown
// fields are ignored and one bad entry does not take the others with it.
const StoreFeedURL = "https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/catalog/store-v2.json"

const (
	maxStoreFeedBytes = 512 << 10
	maxStoreFeedApps  = 256
)

// storeFeed reads the new catalog. An error means the older feeds are used.
func (s *CatalogService) storeFeed(ctx context.Context) (Catalog, error) {
	body, err := getLimited(ctx, s.client(), StoreFeedURL, maxStoreFeedBytes)
	if err != nil {
		return Catalog{}, err
	}
	return parseStoreFeed(body, s.HostVersion)
}

func parseStoreFeed(body []byte, host string) (Catalog, error) {
	var feed struct {
		Schema int               `json:"schema"`
		Apps   []json.RawMessage `json:"apps"`
	}
	if err := json.Unmarshal(body, &feed); err != nil {
		return Catalog{}, err
	}
	if feed.Schema != 2 || len(feed.Apps) > maxStoreFeedApps {
		return Catalog{}, errors.New("unsupported store catalog")
	}
	catalog := Catalog{Schema: 1}
	for i, raw := range feed.Apps {
		entry, err := parseStoreEntry(raw, host)
		if err == nil {
			if _, duplicate := catalog.Find(entry.ID); duplicate {
				err = errors.New("duplicate app ID")
			}
		}
		if err != nil {
			log.Printf("CommunityApps: store entry %d skipped: %v", i, err)
			continue
		}
		catalog.Apps = append(catalog.Apps, entry)
	}
	if len(catalog.Apps) == 0 {
		return Catalog{}, errors.New("empty store catalog")
	}
	return catalog, nil
}

func parseStoreEntry(raw json.RawMessage, host string) (CatalogEntry, error) {
	var e CatalogEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, err
	}
	// Never taken from the feed.
	e.Incompatible = false
	if e.ID == NotesID {
		return e, errors.New("the signed app has its own feed")
	}
	if e.MinNG != "" && !semver.MatchString(e.MinNG) {
		return e, errors.New("invalid minNg")
	}
	if !HostSupports(host, e.MinNG) {
		// Shown so that parents know why; it may use permissions this box
		// does not know yet, and it cannot be installed.
		e.Incompatible, e.Permissions = true, []string{}
	}
	if err := ValidateCatalog(Catalog{Schema: 1, Apps: []CatalogEntry{e}}); err != nil {
		return e, err
	}
	// Display data only, so a mistake here does not hide the app.
	e.StoreCategories = listingCategories(e.StoreCategories)
	if !validCatalogDate(e.PublishedAt) {
		e.PublishedAt = ""
	}
	if !validCatalogDate(e.UpdatedAt) {
		e.UpdatedAt = ""
	}
	return e, nil
}

// HostSupports compares with the release a build belongs to: 1.2.0-test.7
// already offers what 1.2.0 needs. Development builds without a version do too.
func HostSupports(host, minimum string) bool {
	if minimum == "" || !semver.MatchString(host) {
		return true
	}
	release, _, _ := strings.Cut(host, "-")
	return CompareVersions(release, minimum) >= 0
}
