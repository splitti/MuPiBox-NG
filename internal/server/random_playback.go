package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"strings"

	"mupibox/internal/store"
)

// randomAudioTypes is an explicit allowlist: not even a misconfigured
// collection can launch a game, gallery, TTS action or arbitrary command.
var randomAudioTypes = map[string]bool{
	"local-folder": true, "local-playlist": true,
	"spotify-album": true, "spotify-playlist": true, "spotify-track": true, "spotify-episode": true, "spotify-album-resolve": true,
	"radio-station": true, "podcast-episode": true, "podcast-feed": true,
	"ard-sounds-episode": true, "ard-sounds-show": true,
	"audible-book": true,
}

var errRandomEmpty = errors.New("keine abspielbaren Medien in den ausgewählten Quellen gefunden")

func randomIndex(max int) int {
	if max <= 1 {
		return 0
	}
	number, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return int(number.Int64())
}

func (a *API) randomPlaybackConfig() store.RandomPlaybackSettings {
	if a == nil || a.Store == nil {
		return store.RandomPlaybackSettings{}
	}
	cfg, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return store.RandomPlaybackSettings{}
	}
	return cfg.Services.RandomPlayback
}

func (a *API) randomPlaybackItemsForRow(row HomeRowConfig) []HomeItem {
	cfg := a.randomPlaybackConfig()
	if !cfg.Enabled || len(cfg.Providers) == 0 {
		return nil
	}
	name := "Zufallswiedergabe"
	subtitle := "Lass dich überraschen!"
	if a.boxLanguage() != "de" {
		name = "Surprise Play"
		subtitle = "Play something unexpected"
	}
	return []HomeItem{{
		ID: "random-playback-" + row.ID, Kind: "random-playback-app", Provider: "random-playback",
		Title: name, Subtitle: subtitle, Cover: "/admin/icons/providers/random-playback.png",
		Capabilities:     CapabilitiesForKind("random-playback-app"),
		PlaybackTarget:   &PlaybackTarget{Type: "random-playback", Provider: "random-playback"},
		OfflineAvailable: containsRandomLocal(cfg.Providers),
	}}
}

// randomCandidate accepts only existing server-generated playback targets,
// not raw client-supplied URLs or executable app commands.
func containsRandomLocal(providers []string) bool {
	for _, p := range providers {
		if p == "local-library" {
			return true
		}
	}
	return false
}

func randomCandidate(t *PlaybackTarget, provider string, allow map[string]bool, blocked store.ParentalControlSettings) bool {
	if t == nil || !allow[provider] || !store.RandomPlaybackProviders[provider] || parentalProviderBlocked(blocked, provider) {
		return false
	}
	if t.Resume != nil || t.Type == "resume" {
		return false
	}
	if !randomAudioTypes[t.Type] && !(provider == "jellyfin" || provider == "music-assistant") {
		return false
	}
	if strings.TrimSpace(t.Type) == "" || t.Type == "random-playback" || strings.HasSuffix(t.Type, "-app") {
		return false
	}
	return true
}

// resolveRandomPlaybackTarget samples configured audio content only. Nested
// folders, podcast feeds, artist collections and library roots can be browsed
// through the existing provider-neutral API. There is a strict per-request
// search budget so slow NAS/online sources cannot cause unbounded traversal.
func (a *API) resolveRandomPlaybackTarget(ctx context.Context) (PlaybackTarget, error) {
	cfg := a.randomPlaybackConfig()
	if !cfg.Enabled {
		return PlaybackTarget{}, errors.New("Zufallswiedergabe ist deaktiviert")
	}
	allow := make(map[string]bool, len(cfg.Providers))
	for _, p := range cfg.Providers {
		if store.RandomPlaybackProviders[p] {
			allow[p] = true
		}
	}
	if len(allow) == 0 {
		return PlaybackTarget{}, errRandomEmpty
	}
	parental := a.parentalSettings()
	if err := a.parentalPlaybackAllowed("random-playback"); err != nil {
		return PlaybackTarget{}, err
	}
	var direct []PlaybackTarget
	var folders []ContentBrowseTarget
	seen := make(map[string]bool)
	collect := func(t *PlaybackTarget, provider string) {
		if !randomCandidate(t, provider, allow, parental) {
			return
		}
		if t.Type == "local-folder" && t.ID == "" {
			return
		}
		// Prevent repeated rows from multiplying the same album's chance.
		key := provider + "/" + t.Type + "/" + t.ID + "/" + t.URI
		if seen[key] {
			return
		}
		seen[key] = true
		direct = append(direct, *t)
	}
	home := a.profileHomeConfig()
	categoryAllowed := map[string]bool{}
	for _, id := range cfg.Categories {
		categoryAllowed[id] = true
	}
	for _, cat := range home.Categories {
		if len(categoryAllowed) > 0 && !categoryAllowed[cat.ID] {
			continue
		}
		for _, row := range cat.Rows {
			if !allow[row.Provider] || !store.RandomPlaybackProviders[row.Provider] {
				continue
			}
			for _, item := range a.homeItemsForRow(row) {
				collect(item.PlaybackTarget, row.Provider)
				if item.BrowseTarget != nil && item.BrowseTarget.Type != "album-tracks" {
					folders = append(folders, *item.BrowseTarget)
				}
			}
		}
	}
	// Prefer actual leaf albums/episodes; explore only a bounded number of
	// browse containers and use provider implementations already in place.
	const maxBrowses = 8
	for browsed := 0; len(folders) > 0 && browsed < maxBrowses && len(direct) < 200; browsed++ {
		if err := ctx.Err(); err != nil {
			break
		}
		i := randomIndex(len(folders))
		target := folders[i]
		folders[i] = folders[len(folders)-1]
		folders = folders[:len(folders)-1]
		if !allow[target.Provider] {
			continue
		}
		result, err := a.browseProviderContent(ctx, target)
		if err != nil {
			continue
		}
		if target.Type == maLibraryType {
			// Otherwise the limit below always keeps the start of the alphabet.
			for i := len(result.Items) - 1; i > 0; i-- {
				j := randomIndex(i + 1)
				result.Items[i], result.Items[j] = result.Items[j], result.Items[i]
			}
		}
		for _, item := range result.Items {
			collect(item.PlaybackTarget, item.Provider)
			if item.BrowseTarget != nil && item.BrowseTarget.Type != "album-tracks" && len(folders) < 100 {
				folders = append(folders, *item.BrowseTarget)
			}
		}
	}
	if len(direct) == 0 {
		return PlaybackTarget{}, errRandomEmpty
	}
	target := direct[randomIndex(len(direct))]
	if cfg.TracksPerAlbum == "one" {
		// A complete audiobook is never implicitly chopped into a single
		// track. This mode is intended for music and requires known local or
		// cached Spotify album tracks. Try other sampled media if necessary.
		indices := make([]int, len(direct))
		for i := range indices {
			indices[i] = i
		}
		for i := len(indices) - 1; i > 0; i-- {
			j := randomIndex(i + 1)
			indices[i], indices[j] = indices[j], indices[i]
		}
		found := false
		for _, i := range indices {
			choice, ok := a.singleRandomAlbumTrack(direct[i])
			if ok {
				target = choice
				found = true
				break
			}
		}
		if !found {
			return PlaybackTarget{}, errRandomEmpty
		}
	}
	// Check again immediately before dispatch; parental settings may have
	// changed while an online provider was being browsed.
	if err := a.parentalPlaybackAllowed(playbackProvider(target)); err != nil {
		return PlaybackTarget{}, err
	}
	return target, nil
}

// singleRandomAlbumTrack transforms album targets into a one-song queue.
// Existing single tracks/episodes are already exactly one item; podcasts,
// Audible and entire audiobook shows are not truncated.
func (a *API) singleRandomAlbumTrack(t PlaybackTarget) (PlaybackTarget, bool) {
	switch t.Type {
	case "local-folder", "local-playlist":
		if a.librarySnapshot() == nil {
			return PlaybackTarget{}, false
		}
		album, ok := a.librarySnapshot().Folder(t.ID)
		if !ok || len(album.Tracks) == 0 {
			return PlaybackTarget{}, false
		}
		t.Type = "local-track"
		t.ItemIndex = randomIndex(len(album.Tracks))
		t.TrackID = album.Tracks[t.ItemIndex].ID
		return t, true
	case "spotify-album":
		if a.Store == nil {
			return PlaybackTarget{}, false
		}
		id := strings.TrimPrefix(t.URI, "spotify:album:")
		if id == "" || id == t.URI {
			id = t.ID
		}
		raw, found, _, err := a.Store.GetSpotifyCache("album-tracks", id)
		if err != nil || !found {
			return PlaybackTarget{}, false
		}
		var tracks []struct {
			ID  string `json:"id"`
			URI string `json:"uri"`
		}
		if json.Unmarshal([]byte(raw), &tracks) != nil || len(tracks) == 0 {
			return PlaybackTarget{}, false
		}
		picked := tracks[randomIndex(len(tracks))]
		uri := strings.TrimSpace(picked.URI)
		if uri == "" && picked.ID != "" {
			uri = "spotify:track:" + picked.ID
		}
		if !strings.HasPrefix(uri, "spotify:track:") {
			return PlaybackTarget{}, false
		}
		t.Type = "spotify-track"
		t.URI = uri
		t.ID = strings.TrimPrefix(uri, "spotify:track:")
		t.ContextURI = ""
		return t, true
	case "spotify-track", "spotify-episode", "podcast-episode", "ard-sounds-episode":
		return t, true
	default:
		return PlaybackTarget{}, false
	}
}
