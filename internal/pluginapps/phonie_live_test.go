//go:build live

package pluginapps

import (
	"context"
	"testing"
	"time"
)

// Tests the current official package without touching an existing app store.
func TestLivePhonieboxInstall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	catalogService := NewCatalogService()
	catalog, err := catalogService.Fetch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := catalog.Find("community.five-buttons")
	if !ok {
		t.Fatal("Phoniebox missing from official catalog")
	}
	if !SamePermissions(e.Permissions, []string{"storage", "playback-control", "media-library-control"}) {
		t.Fatalf("unexpected permissions %v", e.Permissions)
	}
	t.Logf("official package %s %s", e.Version, e.SHA256)
	data, err := catalogService.Download(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Root: t.TempDir()}
	if _, err = m.Install(data, nil); err == nil {
		t.Fatal("install without approval accepted")
	}
	app, err := m.Install(data, e.Permissions)
	if err != nil {
		t.Fatal(err)
	}
	if app.ID != e.ID || app.Version != e.Version || !app.Enabled {
		t.Fatalf("unexpected installed app %s %s", app.ID, app.Version)
	}
	if err = m.SetAutostart(app.ID); err != nil {
		t.Fatal(err)
	}
	reopened := &Manager{Root: m.Root}
	if id, err := reopened.Autostart(); err != nil || id != app.ID {
		t.Fatalf("autostart %q %v", id, err)
	}
	if _, err = reopened.AppPermissionGrantsSet(app.ID, "playback-control", false); err != nil {
		t.Fatal(err)
	}
	perms, err := reopened.EffectivePermissions(app.ID)
	if err != nil || !SamePermissions(perms, []string{"storage", "media-library-control"}) {
		t.Fatalf("revoked permission still effective: %v %v", perms, err)
	}
	if err = reopened.SetEnabled(app.ID, false); err != nil {
		t.Fatal(err)
	}
	if id, err := reopened.Autostart(); err != nil || id != "" {
		t.Fatalf("disabled app autostart %q %v", id, err)
	}
	t.Log("verified catalog checksum, explicit consent, install, persisted autostart, revoke and disable")
}
