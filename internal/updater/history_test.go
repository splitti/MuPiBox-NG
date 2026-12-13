package updater

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseReleaseHistory(t *testing.T) {
	data := []byte(`{
	  "schema": 1,
	  "releases": [{
	    "version": "0.1.0-alpha.2",
	    "channel": "alpha",
	    "published_at": "2026-09-25T02:30:00Z",
	    "notes": "- Fixed updater\n- Added history",
	    "artifact_url": "https://releases.mupibox.de/releases/0.1.0-alpha.2/mupibox-ng-0.1.0-alpha.2-linux-arm64.tar.gz",
	    "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	    "architecture": "arm64"
	  }]
	}`)
	history, err := ParseReleaseHistory(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Releases) != 1 || history.Releases[0].Version != "0.1.0-alpha.2" {
		t.Fatalf("unexpected history: %#v", history)
	}
}

func TestParseReleaseHistoryRequiresNotes(t *testing.T) {
	data := []byte(`{
	  "schema": 1,
	  "releases": [{
	    "version": "0.1.0-alpha.1",
	    "channel": "alpha",
	    "published_at": "2026-09-25T02:30:00Z",
	    "notes": "",
	    "artifact_url": "https://releases.mupibox.de/releases/0.1.0-alpha.1/a.tar.gz",
	    "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	    "architecture": "arm64"
	  }]
	}`)
	if _, err := ParseReleaseHistory(data); err == nil {
		t.Fatal("history without release notes was accepted")
	}
}

func TestHistorySourceFromManifest(t *testing.T) {
	cases := map[string]string{
		"https://releases.mupibox.de/manifest.json":     "https://releases.mupibox.de/history.json",
		"https://example.test/custom/manifest.json?x=1": "https://example.test/custom/history.json",
		"file:///tmp/releases/manifest.json":            "file:///tmp/releases/history.json",
	}
	for input, want := range cases {
		got, err := HistorySourceFromManifest(input)
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if got != want {
			t.Fatalf("%s: got %q want %q", input, got, want)
		}
	}
}

func TestReleaseHistoryResolveVersionIsChannelBound(t *testing.T) {
	history := &ReleaseHistory{Schema: 1, Releases: []ReleaseHistoryEntry{
		{
			Version: "0.1.0-dev.1", Channel: ChannelDevelopment,
			PublishedAt: "2026-09-26T20:00:00Z", Notes: "dev one",
			ArtifactURL: "https://releases.mupibox.de/releases/0.1.0-dev.1/mupibox-ng-0.1.0-dev.1-linux-arm64.tar.gz",
			SHA256:      strings.Repeat("a", 64), Architecture: "arm64",
		},
		{
			Version: "0.1.0-alpha.1", Channel: ChannelAlpha,
			PublishedAt: "2026-09-25T20:00:00Z", Notes: "alpha one",
			ArtifactURL: "https://releases.mupibox.de/releases/0.1.0-alpha.1/mupibox-ng-0.1.0-alpha.1-linux-arm64.tar.gz",
			SHA256:      strings.Repeat("b", 64), Architecture: "arm64",
		},
	}}
	release, ok := history.ResolveVersion("0.1.0-dev.1", ChannelDevelopment)
	if !ok {
		t.Fatal("expected development release to resolve")
	}
	if release.Version != "0.1.0-dev.1" || release.Artifact != "mupibox-ng-0.1.0-dev.1-linux-arm64.tar.gz" {
		t.Fatalf("unexpected resolved release: %#v", release)
	}
	if _, ok := history.ResolveVersion("0.1.0-dev.1", ChannelAlpha); ok {
		t.Fatal("historical version must not resolve across channels")
	}
}

func TestResolveExactReleaseUsesHistoryForOlderVersion(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.json")
	manifest := `{
	  "schema": 1,
	  "channels": {
	    "development": {
	      "version": "0.1.0-dev.2",
	      "artifact": "mupibox-ng-0.1.0-dev.2-linux-arm64.tar.gz",
	      "artifact_url": "file:///tmp/dev2.tar.gz",
	      "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	      "architecture": "arm64"
	    }
	  }
	}`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0644); err != nil {
		t.Fatal(err)
	}
	history := `{
	  "schema": 1,
	  "releases": [
	    {
	      "version": "0.1.0-dev.2",
	      "channel": "development",
	      "published_at": "2026-09-27T07:00:00Z",
	      "notes": "dev two",
	      "artifact_url": "file:///tmp/dev2.tar.gz",
	      "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	      "architecture": "arm64"
	    },
	    {
	      "version": "0.1.0-dev.1",
	      "channel": "development",
	      "published_at": "2026-09-26T20:00:00Z",
	      "notes": "dev one",
	      "artifact_url": "file:///tmp/dev1.tar.gz",
	      "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	      "architecture": "arm64"
	    }
	  ]
	}`
	if err := os.WriteFile(filepath.Join(dir, "history.json"), []byte(history), 0644); err != nil {
		t.Fatal(err)
	}
	release, err := ResolveExactRelease(context.Background(), "file://"+manifestPath, ChannelDevelopment, "0.1.0-dev.1")
	if err != nil {
		t.Fatal(err)
	}
	if release.Version != "0.1.0-dev.1" || release.ArtifactURL != "file:///tmp/dev1.tar.gz" {
		t.Fatalf("unexpected historical release: %#v", release)
	}
	if _, err := ResolveExactRelease(context.Background(), "file://"+manifestPath, ChannelAlpha, "0.1.0-dev.1"); err == nil {
		t.Fatal("expected cross-channel historical resolution to be rejected")
	}
}

func TestLoadReleaseHistoryFromLocalManifestDirectory(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifest, []byte(`{"schema":1,"channels":{}}`), 0644); err != nil {
		t.Fatal(err)
	}
	history := `{
	  "schema": 1,
	  "releases": [{
	    "version": "0.1.0-alpha.1",
	    "channel": "alpha",
	    "published_at": "2026-09-25T02:30:00Z",
	    "notes": "Initial alpha",
	    "artifact_url": "file:///tmp/a.tar.gz",
	    "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	    "architecture": "arm64"
	  }]
	}`
	if err := os.WriteFile(filepath.Join(dir, "history.json"), []byte(history), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadReleaseHistory(context.Background(), "file://"+manifest)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Releases) != 1 || got.Releases[0].Notes != "Initial alpha" {
		t.Fatalf("unexpected history: %#v", got)
	}
}
