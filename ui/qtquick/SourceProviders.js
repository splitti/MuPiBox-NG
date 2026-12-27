.pragma library

// A source badge is display-only. Never guess a provider for an aggregate.
function badgeForProvider(value) {
    var p = String(value || "").trim().toLowerCase()
    if (p === "local" || p === "local-library" || p === "usb" || p === "usb-library") return "local-media"
    if (p === "nas" || p === "nas-library") return "nas"
    if (p === "spotify" || p.indexOf("spotify-") === 0) return "spotify"
    if (p === "radio") return "radio"
    if (p === "podcast") return "podcast"
    if (p === "audible") return "audible"
    if (p === "ard-sounds") return "ard-sounds"
    if (p === "jellyfin") return "jellyfin"
    if (p === "tidal") return "tidal"
    if (p === "music-assistant") return "music-assistant"
    return ""
}

// Music Assistant remains the playback route. Only label a concrete
// origin when MA explicitly identifies it; never guess for library items.
function musicAssistantBadge(source, uri) {
    var p = String(source || "").trim().toLowerCase()
    var scheme = String(uri || "").trim().toLowerCase().split("://")[0]
    function domain(value) {
        if (/^spotify($|[-_])/.test(value)) return "spotify"
        if (/^tidal($|[-_])/.test(value)) return "tidal"
        return ""
    }
    var a = domain(p)
    var b = String(uri || "").indexOf("://") >= 0 ? domain(scheme) : ""
    if (a && b && a !== b) return "music-assistant"
    return a || b || "music-assistant"
}

function badgeForItem(item) {
    if (!item) return ""
    var playback = item.playback_target || item.playbackTarget
    var browse = item.browse_target || item.browseTarget
    var source = (playback && playback.provider) || (browse && browse.provider)
                 || item.provider || item.external_provider || ""
    if (!source && (item.spotify_browse || item.spotify_play_uri || item.spotify_album_resolve)) source = "spotify"
    if (!source && item.nas_browse) source = "nas"
    if (!source && item.local_browse) source = "local"
    if (!source && item.podcast_browse) source = "podcast"
    if (!source && item.ard_sounds_browse) source = "ard-sounds"
    if (!source && item.audible_browse) source = "audible"
    if (source === "music-assistant") {
        var t = (playback && playback.provider === source) ? playback
              : ((browse && browse.provider === source) ? browse : {})
        return musicAssistantBadge(t.source || item.external_source || item.source,
                                  t.uri || item.provider_uri || "")
    }
    return badgeForProvider(source)
}

function badgeForPlayback(spotifyActive, track, radioActive) {
    if (spotifyActive) return "spotify"
    // Core queue tracks distinguish local and NAS at scan time.
    var source = badgeForProvider(track && track.provider)
    return source || (radioActive ? "radio" : "")
}
