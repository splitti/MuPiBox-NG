package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManifestSourceOrDefault(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty uses official", in: "", want: defaultManifestSource},
		{name: "whitespace uses official", in: "  ", want: defaultManifestSource},
		{name: "custom preserved", in: "file:///tmp/manifest.json", want: "file:///tmp/manifest.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := manifestSourceOrDefault(tt.in); got != tt.want {
				t.Fatalf("manifestSourceOrDefault(%q)=%q want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestConfiguredFallbackHelpers(t *testing.T) {
	if got := firstNonEmpty("  ", "", "custom"); got != "custom" {
		t.Fatalf("firstNonEmpty()=%q want custom", got)
	}
	if got := firstValidChannel("nightly", "", "stable"); got != "stable" {
		t.Fatalf("firstValidChannel()=%q want stable", got)
	}
	if got := firstValidChannel("bogus"); got != "auto" {
		t.Fatalf("invalid channel must fall back to auto, got %q", got)
	}
}

func TestConfiguredUpdateSettingsMissingDatabaseUsesSafeDefaults(t *testing.T) {
	got := loadConfiguredUpdateSettings(t.TempDir() + "/missing.db")
	if got.Channel != "auto" {
		t.Fatalf("channel=%q want auto", got.Channel)
	}
	if got.ManifestSource != defaultManifestSource {
		t.Fatalf("manifest=%q want %q", got.ManifestSource, defaultManifestSource)
	}
}

func TestRunWhiptailUsesDedicatedResultFD(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "whiptail")
	script := `#!/bin/sh
if [ "$1" != "--output-fd" ] || [ "$2" != "3" ]; then
  exit 42
fi
printf 'development\n' >&3
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	value, ok, err := runWhiptail("--menu", "test", "10", "40", "2", "development", "Development")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || value != "development" {
		t.Fatalf("value=%q ok=%v, want development/true", value, ok)
	}
}
