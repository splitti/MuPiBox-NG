package store

import "strings"

// Local playback namespaces are independent of cloud-provider account IDs.
// Existing unscoped checkpoints remain in box mode.
const profileProgressPrefix = "@mupibox-profile:"

func ProfileLocalProvider(provider string) bool {
	switch provider {
	case "local", "nas", "podcast", "ard-sounds", "jellyfin", "tidal", "spotify", "audible":
		return true
	}
	return false
}

func ProfileProgressAccount(profile, provider, account string) string {
	if ValidParentalProfileID(profile) && ProfileLocalProvider(provider) {
		return profileProgressPrefix + profile + ":" + account
	}
	return account
}

func profileAccountScope(account string) string {
	if !strings.HasPrefix(account, profileProgressPrefix) {
		return ""
	}
	rest := strings.TrimPrefix(account, profileProgressPrefix)
	id, _, ok := strings.Cut(rest, ":")
	if !ok || !ValidParentalProfileID(id) {
		return ""
	}
	return id
}

func profileAccountFilter(column, profile string) (string, []any) {
	// Named profiles see only their own NG-managed checkpoints. Box mode retains the original provider-account positions.
	prefix := profileProgressPrefix
	if !ValidParentalProfileID(profile) {
		return "substr(" + column + ",1,?)<>?", []any{len(prefix), prefix}
	}
	own := prefix + profile + ":"
	return "(substr(" + column + ",1,?)=? OR (provider NOT IN ('local','nas','podcast','ard-sounds','jellyfin','tidal','spotify','audible') AND substr(" + column + ",1,?)<>?))", []any{len(own), own, len(prefix), prefix}
}

func ProfileProgressUnscopeAccount(profile, account string) string {
	if profile == "" {
		return account
	}
	return strings.TrimPrefix(account, profileProgressPrefix+profile+":")
}

type ProfileProgressRepository struct {
	Store   *Store
	Profile string
}

// Named child profiles use local Audible progress, never cloud writes.
func (r ProfileProgressRepository) AudibleCloudSync() bool { return r.Profile == "" }

func (r ProfileProgressRepository) PutProgress(p, a, m string, pos, dur int64, c string, i int, done bool) error {
	return r.Store.PutProgress(p, ProfileProgressAccount(r.Profile, p, a), m, pos, dur, c, i, done)
}
func (r ProfileProgressRepository) PutProgressWithMetadata(p, a, m string, pos, dur int64, c string, i int, done bool, t, sub, cover, ct string) error {
	return r.Store.PutProgressWithMetadata(p, ProfileProgressAccount(r.Profile, p, a), m, pos, dur, c, i, done, t, sub, cover, ct)
}
func (r ProfileProgressRepository) GetProgress(p, a, m string) (int64, int64, bool, bool, error) {
	return r.Store.GetProgress(p, ProfileProgressAccount(r.Profile, p, a), m)
}
func (r ProfileProgressRepository) LatestFolderProgressMediaID(p, a, c string) (string, bool, error) {
	return r.Store.LatestFolderProgressMediaID(p, ProfileProgressAccount(r.Profile, p, a), c)
}
func (r ProfileProgressRepository) HasUnfinishedProgressInContext(p, a, c, m string) (bool, error) {
	return r.Store.HasUnfinishedProgressInContext(p, ProfileProgressAccount(r.Profile, p, a), c, m)
}

func ProfileListeningKey(profile, key string) string {
	provider, _, ok := listeningContextFromFavoriteKey(key)
	if ok && ValidParentalProfileID(profile) && ProfileLocalProvider(provider) {
		return profileProgressPrefix + profile + ":" + key
	}
	return key
}
func visibleProfileListeningKey(profile, key string) (string, bool) {
	if strings.HasPrefix(key, profileProgressPrefix) {
		own := profileProgressPrefix + profile + ":"
		if profile != "" && strings.HasPrefix(key, own) {
			return strings.TrimPrefix(key, own), true
		}
		return "", false
	}
	if ProfileListeningKey(profile, key) != key {
		return "", false
	}
	return key, true
}
