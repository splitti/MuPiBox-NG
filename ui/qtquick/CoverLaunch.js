.pragma library

// The same rule drives category/Home and nested media browsing. Merely
// opening an artist, album list, folder, etc. must never trigger a player
// cover animation: only an actual playback request can end in the player.
function homeIsPlayable(item) {
    if (!item) return false
    if (item.browse_target || item.collection_browse || item.audible_browse ||
        item.external_browse || item.spotify_browse || item.podcast_browse ||
        item.ard_sounds_browse || item.nas_browse || item.local_browse ||
        item.kind === "piano-app" || item.kind === "games-app" ||
        item.kind === "coloring-book-app" || item.kind === "gallery-app") return false
    if (item.playback_target || item.resume_target || item.audible_play_asin ||
        item.external_play || item.spotify_play_uri || item.spotify_album_resolve) return true
    var action = item.command && item.command.action || ""
    return ["folder", "radio", "podcast", "item"].indexOf(action) >= 0
}

function browseIsPlayable(item) {
    if (!item) return false
    if (item.browse_target) return false
    if (item.collection_item) return homeIsPlayable(item)
    if (item.playback_target) return true
    if (["nas-folder", "local-directory", "artist", "show"].indexOf(item.provider_type) >= 0) return false
    if (item.external_provider && item.capabilities && item.capabilities.can_browse) return false
    return !!(item.provider_uri || item.provider_id || item.spotify_play_uri || item.command || item.resolve_key)
}

function usableRectangle(x, y, width, height) {
    return isFinite(x) && isFinite(y) && isFinite(width) && isFinite(height) &&
           width > 8 && height > 8
}

function zoomSide(displayWidth) {
    // 13% more than the former 94%-width peak: deliberately overscan beyond
    // the display edges to give the zoom a stronger cinematic effect.
    return Math.max(1, displayWidth * 0.94 * 1.13)
}


// The full-screen Player may initially expose the LAST track's artwork after
// a successful new playback command. Never reveal that stale image (or its
// placeholder while it loads) when the flying cover reaches the target.
// Artwork from a different album is allowed once it is fully decoded,
// because an album card and a playing track can legitimately have different
// covers. Replaying the same selection also needs to work.
function playerArtworkReady(current, previous, selected, decoded) {
    var actual = String(current || "")
    return !!decoded && actual !== "" &&
           (actual !== String(previous || "") || actual === String(selected || ""))
}
