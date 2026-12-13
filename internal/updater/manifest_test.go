package updater

import "testing"

const validManifest = `{
  "schema": 1,
  "channels": {
    "alpha": {
      "version": "0.1.0-alpha.2",
      "artifact": "mupibox-ng-0.1.0-alpha.2-linux-arm64.tar.gz",
      "artifact_url": "https://example.invalid/mupibox-ng-0.1.0-alpha.2-linux-arm64.tar.gz",
      "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "notes": "second alpha",
      "minimum_os": "DietPi 64-bit",
      "architecture": "arm64"
    }
  }
}`

func TestParseManifestValid(t *testing.T) {
	m, err := ParseManifest([]byte(validManifest))
	if err != nil {
		t.Fatal(err)
	}
	release, ok := m.Resolve(ChannelAlpha)
	if !ok {
		t.Fatal("expected alpha channel to resolve")
	}
	if release.Version != "0.1.0-alpha.2" {
		t.Fatalf("unexpected version: %s", release.Version)
	}
	if _, ok := m.Resolve(ChannelStable); ok {
		t.Fatal("expected stable channel to be absent (not yet released)")
	}
}

func TestParseManifestRejectsWrongSchema(t *testing.T) {
	if _, err := ParseManifest([]byte(`{"schema": 2, "channels": {}}`)); err == nil {
		t.Fatal("expected an error for an unsupported schema version")
	}
}

func TestParseManifestRejectsUnknownChannel(t *testing.T) {
	data := `{"schema": 1, "channels": {"nightly": {"version": "1", "artifact_url": "https://x", "architecture": "arm64", "sha256": "` + hex64 + `"}}}`
	if _, err := ParseManifest([]byte(data)); err == nil {
		t.Fatal("expected an error for an unknown channel name")
	}
}

func TestParseManifestRejectsBadSHA256(t *testing.T) {
	data := `{"schema": 1, "channels": {"alpha": {"version": "1", "artifact_url": "https://x", "architecture": "arm64", "sha256": "not-a-hash"}}}`
	if _, err := ParseManifest([]byte(data)); err == nil {
		t.Fatal("expected an error for an invalid sha256 field")
	}
}

func TestParseManifestRejectsMissingArtifactURL(t *testing.T) {
	data := `{"schema": 1, "channels": {"alpha": {"version": "1", "architecture": "arm64", "sha256": "` + hex64 + `"}}}`
	if _, err := ParseManifest([]byte(data)); err == nil {
		t.Fatal("expected an error for a missing artifact_url")
	}
}

const hex64 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"0.1.0", "0.2.0", -1},
		{"0.2.0", "0.1.0", 1},
		{"0.1.0-alpha.1", "0.1.0-alpha.2", -1},
		{"0.1.0-alpha.2", "0.1.0-alpha.1", 1},
		{"0.1.0-alpha.9", "0.1.0-alpha.10", -1}, // numeric, not lexical
		{"0.1.0-alpha.1", "0.1.0", -1},          // release beats prerelease
		{"0.1.0", "0.1.0-alpha.1", 1},
		{"1.0.0", "0.9.9", 1},
		// maturity order: dev < test < alpha < stable, whatever the numbers
		{"1.1.0-dev.9", "1.1.0-test.1", -1},
		{"1.1.0-test.9", "1.1.0-alpha.1", -1},
		{"1.1.0-alpha.9", "1.1.0", -1},
		{"1.1.0", "1.1.0-alpha.9", 1},
		{"1.1.0", "1.2.0-dev.1", -1},
		{"0.1.0-dev.9", "0.1.0-test.1", -1},
		{"0.1.0-test.9", "0.1.0-alpha.1", -1},
		{"0.1.0-alpha.9", "0.1.0", -1},
		{"0.1.0-alpha.1", "0.1.0-dev.5", 1},
		{"0.1.0-dev.1", "0.1.0-alpha.5", -1},                // dev is older than any alpha
		{"0.1.0-dev.1", "0.1.0-dev.0.20260926195137", 1},    // Pi test deploys sort below releases
		{"0.1.0-dev.1", "0.1.0-dev-test-20260926195137", 1}, // legacy test deploys are unknown tags
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestResolvePreferredUsesMaturityNotVersionNumber(t *testing.T) {
	m := &Manifest{Schema: 1, Channels: map[Channel]*Release{
		ChannelDevelopment: {Version: "0.2.0-dev.99", ArtifactURL: "https://example.invalid/dev", SHA256: hex64, Architecture: "arm64"},
		ChannelTest:        {Version: "0.1.0-test.1", ArtifactURL: "https://example.invalid/test", SHA256: hex64, Architecture: "arm64"},
	}}
	channel, release, ok := m.ResolvePreferred()
	if !ok || channel != ChannelTest || release.Version != "0.1.0-test.1" {
		t.Fatalf("preferred=%s %#v ok=%v, want test/0.1.0-test.1", channel, release, ok)
	}

	m.Channels[ChannelAlpha] = &Release{Version: "0.0.1-alpha.1", ArtifactURL: "https://example.invalid/alpha", SHA256: hex64, Architecture: "arm64"}
	channel, release, ok = m.ResolvePreferred()
	if !ok || channel != ChannelAlpha || release.Version != "0.0.1-alpha.1" {
		t.Fatalf("preferred=%s %#v ok=%v, want alpha", channel, release, ok)
	}

	m.Channels[ChannelStable] = &Release{Version: "0.0.1", ArtifactURL: "https://example.invalid/stable", SHA256: hex64, Architecture: "arm64"}
	channel, release, ok = m.ResolvePreferred()
	if !ok || channel != ChannelStable || release.Version != "0.0.1" {
		t.Fatalf("preferred=%s %#v ok=%v, want stable", channel, release, ok)
	}
}

func TestVersionChannel(t *testing.T) {
	cases := map[string]Channel{
		"0.1.0":         ChannelStable,
		"0.1.0-alpha.2": ChannelAlpha,
		"0.1.0-test.1":  ChannelTest,
		"0.1.1-dev.1":   ChannelDevelopment,
	}
	for version, want := range cases {
		if got := VersionChannel(version); got != want {
			t.Errorf("VersionChannel(%q)=%q want %q", version, got, want)
		}
	}
}
