package pluginapps

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestPerAppAdminSettingsCompareAndSwapAndIsolation(t *testing.T) {
	a := validSample()
	a.Permissions = []string{"storage"}
	manager := &Manager{Root: t.TempDir()}
	pkg := sampleArchive(t, a, nil)
	if _, err := manager.Install(pkg, a.Permissions); err != nil {
		t.Fatal(err)
	}
	value, rev, err := manager.AppAdminSettingsGet(a.ID)
	if err != nil || string(value) != "{}" || len(rev) != 64 {
		t.Fatalf("empty admin config: %s %s %v", value, rev, err)
	}
	initial, err := manager.StorageGet(a.ID, "admin-settings")
	if err != nil || string(initial) != "null" {
		t.Fatalf("private admin settings leak via app storage: %s %v", initial, err)
	}
	if _, err = manager.AppAdminSettingsSet(a.ID, []byte(`{"language":"de","autoplay":false}`), rev); err != nil {
		t.Fatal(err)
	}
	updated, r2, err := manager.AppAdminSettingsGet(a.ID)
	if err != nil || r2 == rev || !json.Valid(updated) {
		t.Fatalf("updated config invalid: %s %v", updated, err)
	}
	if _, err = manager.AppAdminSettingsSet(a.ID, []byte(`{"autoplay":true}`), rev); !errors.Is(err, ErrAppAdminSettingsRevision) {
		t.Fatal("stale writer allowed", err)
	}
	for name, payload := range map[string]string{
		"array":     `["no"]`,
		"scalar":    `42`,
		"null":      `null`,
		"invalid":   `{"a":`,
		"trailing":  `{}{}`,
		"oversized": `{"large":"` + strings.Repeat("x", 70000) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := manager.AppAdminSettingsSet(a.ID, []byte(payload), r2); err == nil {
				t.Fatal("invalid JSON accepted")
			}
		})
	}
	after, _, err := manager.AppAdminSettingsGet(a.ID)
	if err != nil || string(after) != string(updated) {
		t.Fatal("invalid write corrupted saved data")
	}
	if _, err = manager.Install(pkg, a.Permissions); err != nil {
		t.Fatal(err)
	}
	persisted, _, err := manager.AppAdminSettingsGet(a.ID)
	if err != nil || string(persisted) != string(updated) {
		t.Fatal("package update discarded settings")
	}
	if err = manager.SetEnabled(a.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err = manager.AppAdminSettingsGet(a.ID); err == nil {
		t.Fatal("disabled app admin settings exposed")
	}
	if _, err = manager.AppAdminSettingsSet(a.ID, []byte("{}"), r2); err == nil {
		t.Fatal("disabled app config writable")
	}
	if _, _, err = manager.AppAdminSettingsGet("community.nonexistent"); err == nil {
		t.Fatal("missing app admin data exposed")
	}
}
