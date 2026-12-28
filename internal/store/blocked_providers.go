package store

import "slices"

// Older versions refuse to save any box setting while blocked_providers names
// a provider they do not know. They do keep fields they do not know, so newer
// providers are stored in a field of their own and the way back stays open.
var laterParentalProviders = map[string]bool{"audiobookshelf": true, "phone": true}

// mergeBlockedProviders makes BlockedProviders complete. What even this
// version does not know stays in BlockedProvidersExtra untouched.
func mergeBlockedProviders(v *ParentalControlSettings) {
	var unknown []string
	for _, provider := range v.BlockedProvidersExtra {
		if ValidParentalProviders[provider] {
			v.BlockedProviders = append(slices.Clip(v.BlockedProviders), provider)
		} else {
			unknown = append(unknown, provider)
		}
	}
	v.BlockedProvidersExtra = unknown
}

// splitBlockedProviders prepares normalized settings for the database.
func splitBlockedProviders(v *ParentalControlSettings) {
	var known []string
	extra := slices.Clone(v.BlockedProvidersExtra)
	for _, provider := range v.BlockedProviders {
		if laterParentalProviders[provider] {
			extra = append(extra, provider)
		} else {
			known = append(known, provider)
		}
	}
	v.BlockedProviders, v.BlockedProvidersExtra = known, extra
}
