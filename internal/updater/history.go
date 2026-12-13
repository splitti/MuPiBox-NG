package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const releaseHistorySchema = 1

// ReleaseHistoryEntry is one immutable published release shown in the Admin UI.
type ReleaseHistoryEntry struct {
	Version      string  `json:"version"`
	Channel      Channel `json:"channel"`
	PublishedAt  string  `json:"published_at"`
	Notes        string  `json:"notes"`
	ArtifactURL  string  `json:"artifact_url"`
	SHA256       string  `json:"sha256"`
	MinimumOS    string  `json:"minimum_os,omitempty"`
	Architecture string  `json:"architecture"`
}

// ReleaseHistory is a signed append-only public release index.
type ReleaseHistory struct {
	Schema   int                   `json:"schema"`
	Releases []ReleaseHistoryEntry `json:"releases"`
}

// ResolveVersion returns one exact immutable release from the authenticated
// history. Historical installs deliberately require both version and channel,
// so selecting an older development build can never silently cross into a
// different release channel.
func (h *ReleaseHistory) ResolveVersion(version string, channel Channel) (*Release, bool) {
	if h == nil || strings.TrimSpace(version) == "" || !channel.valid() {
		return nil, false
	}
	for _, entry := range h.Releases {
		if entry.Version != version || entry.Channel != channel {
			continue
		}
		return &Release{
			Version: entry.Version, Artifact: path.Base(entry.ArtifactURL), ArtifactURL: entry.ArtifactURL, SHA256: entry.SHA256,
			Notes: entry.Notes, MinimumOS: entry.MinimumOS, Architecture: entry.Architecture,
			PublishedAt: entry.PublishedAt,
		}, true
	}
	return nil, false
}

// ResolveExactRelease resolves a requested published version without weakening
// signature guarantees. The current channel manifest is tried first; older
// versions are then resolved only from the signed append-only history.
func ResolveExactRelease(ctx context.Context, manifestSource string, channel Channel, version string) (*Release, error) {
	version = strings.TrimSpace(version)
	if version == "" {
		return nil, fmt.Errorf("release version is empty")
	}
	manifest, err := DefaultManifestFetcher(ctx, manifestSource)
	if err != nil {
		return nil, err
	}
	if channel == ChannelAuto {
		if _, release, ok := manifest.ResolvePreferred(); ok && release.Version == version {
			return release, nil
		}
		for _, concrete := range PreferredChannels {
			if release, ok := manifest.Resolve(concrete); ok && release.Version == version {
				return release, nil
			}
		}
	} else if release, ok := manifest.Resolve(channel); ok && release.Version == version {
		return release, nil
	}
	history, err := LoadReleaseHistory(ctx, manifestSource)
	if err != nil {
		return nil, err
	}
	if channel == ChannelAuto {
		for _, concrete := range PreferredChannels {
			if release, ok := history.ResolveVersion(version, concrete); ok {
				return release, nil
			}
		}
		return nil, fmt.Errorf("release %s is not published on any known channel", version)
	}
	release, ok := history.ResolveVersion(version, channel)
	if !ok {
		return nil, fmt.Errorf("release %s is not published on channel %s", version, channel)
	}
	return release, nil
}

func ParseReleaseHistory(data []byte) (*ReleaseHistory, error) {
	var history ReleaseHistory
	if err := json.Unmarshal(data, &history); err != nil {
		return nil, fmt.Errorf("decode release history: %w", err)
	}
	if history.Schema != releaseHistorySchema {
		return nil, fmt.Errorf("unsupported release history schema %d (expected %d)", history.Schema, releaseHistorySchema)
	}
	seen := map[string]bool{}
	for i, entry := range history.Releases {
		if !entry.Channel.valid() {
			return nil, fmt.Errorf("release history entry %d has invalid channel %q", i, entry.Channel)
		}
		if strings.TrimSpace(entry.Notes) == "" {
			return nil, fmt.Errorf("release history entry %d (%s) has no release notes", i, entry.Version)
		}
		if strings.TrimSpace(entry.PublishedAt) == "" {
			return nil, fmt.Errorf("release history entry %d (%s) has no published_at", i, entry.Version)
		}
		release := &Release{
			Version: entry.Version, ArtifactURL: entry.ArtifactURL, SHA256: entry.SHA256,
			MinimumOS: entry.MinimumOS, Architecture: entry.Architecture,
		}
		if err := release.validate(entry.Channel); err != nil {
			return nil, fmt.Errorf("release history entry %d: %w", i, err)
		}
		key := string(entry.Channel) + "\x00" + entry.Version
		if seen[key] {
			return nil, fmt.Errorf("duplicate release history entry %s on %s", entry.Version, entry.Channel)
		}
		seen[key] = true
	}
	return &history, nil
}

func HistorySourceFromManifest(manifestSource string) (string, error) {
	manifestSource = strings.TrimSpace(manifestSource)
	if manifestSource == "" {
		return "", fmt.Errorf("manifest source is empty")
	}
	u, err := url.Parse(manifestSource)
	if err != nil {
		return "", fmt.Errorf("parse manifest source: %w", err)
	}
	if u.Scheme == "" {
		return filepath.Join(filepath.Dir(manifestSource), "history.json"), nil
	}
	u.Path = path.Join(path.Dir(u.Path), "history.json")
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// LoadReleaseHistory loads and authenticates the public history document.
// For releases.mupibox.de the detached Ed25519 signature is mandatory.
func LoadReleaseHistory(ctx context.Context, manifestSource string) (*ReleaseHistory, error) {
	source, err := HistorySourceFromManifest(manifestSource)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp("", "mupibox-history-*.json")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)
	if err := Download(ctx, source, tmpPath); err != nil {
		return nil, fmt.Errorf("fetch release history: %w", err)
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, err
	}

	if _, err := verifySourceSignature(ctx, source, data); err != nil {
		return nil, fmt.Errorf("release history: %w", err)
	}
	return ParseReleaseHistory(data)
}
