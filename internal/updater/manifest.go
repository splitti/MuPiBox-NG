// Package updater is the one common install/update engine MuPiBox-NG's
// installer, mupi-update and Admin UI all share (ROADMAP.md §41.3): manifest
// parsing/channel resolution, download+checksum verification, versioned
// release staging/activation, persistent-state backup, and a structured
// progress Status -- never three separate implementations of the same
// logic. Privileged filesystem/service operations are NOT done here: this
// package is safe to import from the unprivileged mupibox-ng process (e.g.
// for Check()); actual staging/activation/service-restart is performed by
// the separate root-invoked cmd/mupibox-updater binary, which is the only
// thing mupibox-system-agent's "artifact-update" action ever starts (see
// docs/spotify.md-style privilege-boundary note in internal/connectivity).
package updater

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Channel is one of the public update channels (ROADMAP.md §41.4), ordered
// by maturity: development, test, alpha, stable. Development is for explicit
// public development-build artifacts -- never a live view of arbitrary
// private Git branches.
type Channel string

const (
	ChannelAuto        Channel = "auto"
	ChannelStable      Channel = "stable"
	ChannelAlpha       Channel = "alpha"
	ChannelTest        Channel = "test"
	ChannelDevelopment Channel = "development"
)

// PreferredChannels is the product-wide maturity order used whenever the
// user selects Auto. A more mature published channel always wins over a
// numerically newer lower-maturity build.
var PreferredChannels = []Channel{ChannelStable, ChannelAlpha, ChannelTest, ChannelDevelopment}

func (c Channel) valid() bool {
	return c == ChannelStable || c == ChannelAlpha || c == ChannelTest || c == ChannelDevelopment
}

// prereleaseRank orders the well-known prerelease tags by maturity so a
// promotion (dev -> test -> alpha -> stable) is always a newer version, e.g.
// 0.1.0-dev.9 < 0.1.0-test.1 < 0.1.0-alpha.1 < 0.1.0. Unknown tags rank
// below all known ones and are ordered lexically among themselves.
var prereleaseRank = map[string]int{"dev": 0, "test": 1, "alpha": 2}

func rankOf(tag string) int {
	if r, ok := prereleaseRank[tag]; ok {
		return r
	}
	return -1
}

// Release describes one installable build on one channel.
type Release struct {
	Version      string `json:"version"`
	Artifact     string `json:"artifact"`
	ArtifactURL  string `json:"artifact_url"`
	SHA256       string `json:"sha256"`
	Notes        string `json:"notes,omitempty"`
	MinimumOS    string `json:"minimum_os,omitempty"`
	Architecture string `json:"architecture"`
	PublishedAt  string `json:"published_at,omitempty"`
}

func (r *Release) validate(channel Channel) error {
	if r == nil {
		return nil
	}
	if strings.TrimSpace(r.Version) == "" {
		return fmt.Errorf("channel %s: version is required", channel)
	}
	if strings.TrimSpace(r.ArtifactURL) == "" {
		return fmt.Errorf("channel %s: artifact_url is required", channel)
	}
	if strings.TrimSpace(r.Architecture) == "" {
		return fmt.Errorf("channel %s: architecture is required", channel)
	}
	if len(r.SHA256) != 64 || strings.TrimSpace(r.SHA256) != r.SHA256 {
		return fmt.Errorf("channel %s: sha256 must be a 64-character hex digest", channel)
	}
	for _, c := range r.SHA256 {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return fmt.Errorf("channel %s: sha256 contains non-hex characters", channel)
		}
	}
	return nil
}

// Manifest is the schema described in ROADMAP.md §41.4 / the Alpha
// distribution round: a small, versioned document a manifest source (an
// HTTPS URL for the public case, or a local file for development/testing
// per this round's owner instruction) serves. A channel key that is
// absent or null means "nothing published on that channel yet" -- Stable
// is expected to be null/absent until a real stable release exists.
type Manifest struct {
	Schema   int                  `json:"schema"`
	Channels map[Channel]*Release `json:"channels"`
}

const currentSchema = 1

// ParseManifest decodes and validates raw manifest JSON. It never touches
// the network or filesystem; callers fetch the bytes (LoadManifestFile,
// LoadManifestURL, or their own transport) and hand them here.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if m.Schema != currentSchema {
		return nil, fmt.Errorf("unsupported manifest schema %d (expected %d)", m.Schema, currentSchema)
	}
	for channel, release := range m.Channels {
		if !channel.valid() {
			return nil, fmt.Errorf("unknown channel %q in manifest", channel)
		}
		if err := release.validate(channel); err != nil {
			return nil, err
		}
	}
	return &m, nil
}

// Resolve returns the release published on the given channel, or
// (nil, false) if that channel has nothing published yet -- never an
// error, since an empty Stable channel before the first stable release is
// an expected, valid state (ROADMAP.md §41.4).
func (m *Manifest) Resolve(channel Channel) (*Release, bool) {
	if m == nil {
		return nil, false
	}
	r, ok := m.Channels[channel]
	if !ok || r == nil {
		return nil, false
	}
	return r, true
}

// ResolvePreferred returns the highest-maturity published release and its
// concrete channel. Stable > Alpha > Test > Development.
func (m *Manifest) ResolvePreferred() (Channel, *Release, bool) {
	if m == nil {
		return "", nil, false
	}
	for _, channel := range PreferredChannels {
		if release, ok := m.Resolve(channel); ok {
			return channel, release, true
		}
	}
	return "", nil, false
}

// ResolveSelection resolves either one concrete channel or the automatic
// product-wide maturity selection.
func (m *Manifest) ResolveSelection(channel Channel) (Channel, *Release, bool) {
	if channel == ChannelAuto {
		return m.ResolvePreferred()
	}
	release, ok := m.Resolve(channel)
	return channel, release, ok
}

// VersionChannel infers the maturity channel encoded in MuPiBox's public
// version strings. Plain X.Y.Z versions are Stable.
func VersionChannel(version string) Channel {
	_, prerelease := splitVersion(version)
	switch {
	case strings.HasPrefix(prerelease, "alpha"):
		return ChannelAlpha
	case strings.HasPrefix(prerelease, "test"):
		return ChannelTest
	case strings.HasPrefix(prerelease, "dev"):
		return ChannelDevelopment
	case prerelease == "":
		return ChannelStable
	default:
		return ""
	}
}

func channelMaturity(channel Channel) int {
	switch channel {
	case ChannelStable:
		return 4
	case ChannelAlpha:
		return 3
	case ChannelTest:
		return 2
	case ChannelDevelopment:
		return 1
	default:
		return 0
	}
}

// CompareVersions returns -1/0/1 the way sort.Slice-style comparators do.
// Only meaningful for versions on the SAME channel (e.g. two "alpha.N"
// releases, or two plain "X.Y.Z" stable releases) -- comparing across
// unrelated prerelease tags (e.g. "alpha.3" vs "dev") is not a claim this
// function makes any promise about beyond "not equal"; update-availability
// checks always resolve within one configured channel, never across
// channels, so that ambiguity never needs to be resolved in practice.
// Follows semver precedence closely enough for this project's actual
// version strings (MAJOR.MINOR.PATCH[-PRERELEASE]): numeric core compared
// numerically, no-prerelease beats any-prerelease, prerelease identifiers
// compared segment by segment (numeric segments numerically, others
// lexically, per semver's own tie-break rule).
func CompareVersions(a, b string) int {
	aCore, aPre := splitVersion(a)
	bCore, bPre := splitVersion(b)
	if c := compareCore(aCore, bCore); c != 0 {
		return c
	}
	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre == "" && bPre != "":
		return 1 // release > prerelease
	case aPre != "" && bPre == "":
		return -1
	default:
		return comparePrerelease(aPre, bPre)
	}
}

func splitVersion(v string) (core string, prerelease string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexByte(v, '-'); i >= 0 {
		return v[:i], v[i+1:]
	}
	return v, ""
}

func compareCore(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	for i := 0; i < len(aParts) || i < len(bParts); i++ {
		var av, bv int
		if i < len(aParts) {
			av, _ = strconv.Atoi(aParts[i])
		}
		if i < len(bParts) {
			bv, _ = strconv.Atoi(bParts[i])
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

func comparePrerelease(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	// The first identifier is the maturity tag (dev, test, alpha, ...).
	if ra, rb := rankOf(aParts[0]), rankOf(bParts[0]); ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	for i := 0; i < len(aParts) || i < len(bParts); i++ {
		if i >= len(aParts) {
			return -1 // fewer identifiers = lower precedence
		}
		if i >= len(bParts) {
			return 1
		}
		as, bs := aParts[i], bParts[i]
		an, aErr := strconv.Atoi(as)
		bn, bErr := strconv.Atoi(bs)
		switch {
		case aErr == nil && bErr == nil:
			if an != bn {
				if an < bn {
					return -1
				}
				return 1
			}
		case aErr == nil:
			return -1 // numeric identifiers have lower precedence than alphanumeric
		case bErr == nil:
			return 1
		default:
			if as != bs {
				if as < bs {
					return -1
				}
				return 1
			}
		}
	}
	return 0
}
