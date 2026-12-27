package store

import "strings"

// Local playback namespaces are independent of cloud-provider account IDs.
// Existing unscoped checkpoints remain in box mode.
const profileProgressPrefix = "@mupibox-profile:"

func ProfileLocalProvider(provider string) bool {
	switch provider {
	case "local", "nas", "usb", "podcast", "ard-sounds", "jellyfin", "tidal", "spotify", "audible":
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

func profileAccountFilter(column, profile string, audibleShared bool) (string, []any) {
	// Named profiles see only their own NG-managed checkpoints. Box mode retains the original provider-account positions.
	prefix := profileProgressPrefix
	if !ValidParentalProfileID(profile) {
		return "substr(" + column + ",1,?)<>?", []any{len(prefix), prefix}
	}
	own := prefix + profile + ":"
	if audibleShared {
		// The explicit provider-shared option selects only account-wide Audible
		// checkpoints, never another profile's private namespace.
		return "( (provider<>'audible' AND substr(" + column + ",1,?)=?) OR (provider NOT IN ('local','nas','podcast','ard-sounds','jellyfin','tidal','spotify') AND substr(" + column + ",1,?)<>?))", []any{len(own), own, len(prefix), prefix}
	}
	return "(substr(" + column + ",1,?)=? OR (provider NOT IN ('local','nas','podcast','ard-sounds','jellyfin','tidal','spotify','audible') AND substr(" + column + ",1,?)<>?))", []any{len(own), own, len(prefix), prefix}
}

func ProfileProgressUnscopeAccount(profile, account string) string {
	if profile == "" {
		return account
	}
	return strings.TrimPrefix(account, profileProgressPrefix+profile+":")
}

type ProfileProgressRepository struct {
	Store         *Store
	Profile       string
	AudibleShared bool
}

// Named profiles stay isolated unless an administrator explicitly selects
// the account-wide Audible position. Changing the option never migrates data.
func (r ProfileProgressRepository) AudibleCloudSync() bool { return r.Profile == "" || r.AudibleShared }
func (r ProfileProgressRepository) Account(provider, account string) string {
	if provider == "audible" && r.AudibleCloudSync() {
		return account
	}
	return ProfileProgressAccount(r.Profile, provider, account)
}

func (r ProfileProgressRepository) PutProgress(p, a, m string, pos, dur int64, c string, i int, done bool) error {
	return r.Store.PutProgress(p, r.Account(p, a), m, pos, dur, c, i, done)
}
func (r ProfileProgressRepository) PutProgressWithMetadata(p, a, m string, pos, dur int64, c string, i int, done bool, t, sub, cover, ct string) error {
	return r.Store.PutProgressWithMetadata(p, r.Account(p, a), m, pos, dur, c, i, done, t, sub, cover, ct)
}
func (r ProfileProgressRepository) GetProgress(p, a, m string) (int64, int64, bool, bool, error) {
	return r.Store.GetProgress(p, r.Account(p, a), m)
}
func (r ProfileProgressRepository) LatestFolderProgressMediaID(p, a, c string) (string, bool, error) {
	return r.Store.LatestFolderProgressMediaID(p, r.Account(p, a), c)
}
func (r ProfileProgressRepository) HasUnfinishedProgressInContext(p, a, c, m string) (bool, error) {
	return r.Store.HasUnfinishedProgressInContext(p, r.Account(p, a), c, m)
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
