.pragma library

// Keep native titles and installed Community games in one predictable order.
// The manifest-provided app object is passed through unchanged, so its
// validated cover/icon paths remain available to CommunityGameTile.
function buildCards(memoryAllowed, coverAllowed, communityApps) {
    var result = []
    if (memoryAllowed) result.push({ kind: "native", id: "memory" })
    if (coverAllowed) result.push({ kind: "native", id: "cover-memory" })
    var apps = communityApps || []
    for (var i = 0; i < apps.length; ++i)
        result.push({ kind: "community", app: apps[i] })
    return result
}
