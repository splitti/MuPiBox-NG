package pluginapps

import (
	"strings"
	"testing"
)

func TestCapabilityCatalogIsolation(t *testing.T) {
	entry := func(id, version string, permissions ...string) CatalogEntry {
		return CatalogEntry{ID: id, Name: "Example", Category: "tools", Version: version, ReleaseTag: "v0.1.0-preview.67", Asset: "example.mupiapp", SHA256: strings.Repeat("a", 64), Permissions: permissions}
	}
	base := Catalog{Schema: 1, Apps: []CatalogEntry{entry("community.fotospass", "1.0.0", "camera", "photo-save", "shared-assets")}}
	mergeCapabilityCatalog(&base, Catalog{Schema: 1, Apps: []CatalogEntry{
		entry("community.unknown", "1.0.0", "optical-media"),
		entry("community.usb-cd-player", "0.2.0", "optical-media"),
		entry("community.fotospass", "2.0.0", "camera", "photo-save", "shared-assets", "photo-import", "storage"),
	}})
	if len(base.Apps) != 2 {
		t.Fatalf("unexpected catalog: %+v", base)
	}
	if e, _ := base.Find("community.fotospass"); e.Version != "2.0.0" {
		t.Fatal(e)
	}
	mergeCapabilityCatalog(&base, Catalog{Schema: 1, Apps: []CatalogEntry{entry("community.fotospass", "1.0.0", "camera", "photo-save", "shared-assets", "photo-import", "storage")}})
	if e, _ := base.Find("community.fotospass"); e.Version != "2.0.0" {
		t.Fatal("downgrade", e)
	}
}

func TestNewCommunityCapabilityCatalogEntries(t *testing.T) {
	entry := func(id, version string, permissions ...string) CatalogEntry {
		return CatalogEntry{ID: id, Name: "Example", Category: "tools", Version: version, ReleaseTag: "v0.1.0-preview.71", Asset: "example.mupiapp", SHA256: strings.Repeat("a", 64), Permissions: permissions}
	}
	base := Catalog{Schema: 1, Apps: []CatalogEntry{entry("community.buecherkiste", "1.1.1", "shared-assets", "audio")}}
	mergeCapabilityCatalog(&base, Catalog{Schema: 1, Apps: []CatalogEntry{
		entry("community.buecherkiste", "1.2.0-beta.14", "shared-assets", "audio", "storage", "media-library", "media-library-control", "playback-control"),
		entry("community.five-buttons", "0.1.0-beta.2", "storage", "playback-control"),
		entry("community.unknown", "1.0.0", "storage", "playback-control"),
	}})
	if len(base.Apps) != 2 {
		t.Fatalf("unexpected catalog: %+v", base)
	}
	for id, version := range map[string]string{"community.buecherkiste": "1.2.0-beta.14", "community.five-buttons": "0.1.0-beta.2"} {
		if got, ok := base.Find(id); !ok || got.Version != version {
			t.Fatalf("missing compatible entry %s: %+v", id, got)
		}
	}
	mergeCapabilityCatalog(&base, Catalog{Schema: 1, Apps: []CatalogEntry{
		entry("community.five-buttons", "9.0.0", "storage", "playback-control", "camera"),
		entry("community.buecherkiste", "9.0.0", "shared-assets", "audio"),
	}})
	if got, _ := base.Find("community.five-buttons"); got.Version != "0.1.0-beta.2" {
		t.Fatal("unexpected permission escalation", got)
	}
	if got, _ := base.Find("community.buecherkiste"); got.Version != "1.2.0-beta.14" {
		t.Fatal("unexpected permission mismatch", got)
	}
}

func TestPhonieboxAlbumFavoriteCatalog(t *testing.T) {
	entry := func(version string, permissions ...string) CatalogEntry {
		return CatalogEntry{ID: "community.five-buttons", Name: "Phoniebox-Emulator", Category: "tools", Version: version, ReleaseTag: "v0.1.0-preview.48339834716", Asset: "phoniebox-emulator.mupiapp", SHA256: strings.Repeat("a", 64), Permissions: permissions}
	}
	legacy := entry("0.1.0-beta.2", "storage", "playback-control")
	current := entry("0.2.0-beta.4", "storage", "playback-control", "media-library-control")
	for _, initial := range [][]CatalogEntry{nil, {legacy}} {
		base := Catalog{Schema: 1, Apps: initial}
		mergeCapabilityCatalog(&base, Catalog{Schema: 1, Apps: []CatalogEntry{current}})
		if got, ok := base.Find(current.ID); !ok || got.Version != current.Version || !SamePermissions(got.Permissions, current.Permissions) {
			t.Fatalf("current Phoniebox rejected: %+v", base)
		}
		for _, bad := range []CatalogEntry{
			entry("9.0.0", "storage", "playback-control", "media-library-control", "camera"),
			entry("9.0.0", "storage", "media-library-control"),
			entry("9.0.0", "storage", "playback-control", "media-library-control", "media-library-control"),
			legacy,
		} {
			mergeCapabilityCatalog(&base, Catalog{Schema: 1, Apps: []CatalogEntry{bad}})
			if got, _ := base.Find(current.ID); got.Version != current.Version {
				t.Fatalf("unreviewed or older package accepted: %+v", got)
			}
		}
	}
}
