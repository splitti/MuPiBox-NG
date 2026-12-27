package server

// What a Home item needs to play. The UI shows an item only while its
// requirement is met (see /api/system: online, internet, spotify_ready), so
// a child never taps Spotify or a podcast that cannot start.
const (
	requiresOffline  = "offline"  // files on the box, built-in apps
	requiresNetwork  = "network"  // a server on the home network (NAS, Jellyfin)
	requiresInternet = "internet" // podcasts, radio, ARD Sounds
	requiresSpotify  = "spotify"  // internet plus a logged-in Spotify player
	requiresTIDAL    = "tidal"    // internet plus authenticated local TIDAL client
	requiresAudible  = "audible"  // internet plus a successful Audible account/library check
)

// homeItemRequirement maps an item to what it needs. Items that are offline
// available (local files, downloaded podcast episodes) need nothing.
func homeItemRequirement(item HomeItem) string {
	if item.OfflineAvailable {
		return requiresOffline
	}
	switch item.Provider {
	case "local-library", "local", "usb-library", "usb", "piano", "tonstudio", "games", "coloring-book", "gallery":
		return requiresOffline
	case "spotify":
		return requiresSpotify
	case "audible":
		return requiresAudible
	case "tidal":
		return requiresTIDAL
	case "podcast", "radio", "ard-sounds":
		return requiresInternet
	}
	// NAS, Jellyfin, Music Assistant and anything unknown keep the previous
	// rule: shown while the box has a network.
	return requiresNetwork
}

// setHomeItemRequirement fills Requires unless a builder already set it
// (collections derive theirs from their children).
func setHomeItemRequirement(item *HomeItem) {
	// Normalize legacy stored TIDAL favorites with requires=internet.
	if item.Provider == "tidal" && !item.OfflineAvailable {
		item.Requires = requiresTIDAL
		return
	}
	if item.Requires == "" {
		item.Requires = homeItemRequirement(*item)
	}
}

var requirementRank = map[string]int{requiresOffline: 0, requiresNetwork: 1, requiresInternet: 2, requiresSpotify: 3, requiresAudible: 3, requiresTIDAL: 3}

// weakerRequirement returns the requirement that is met more often: a
// collection with one local album stays visible offline. "" means none yet.
func weakerRequirement(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if requirementRank[b] < requirementRank[a] {
		return b
	}
	return a
}
