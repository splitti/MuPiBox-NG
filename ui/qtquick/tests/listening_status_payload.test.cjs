// Regression for HTTP 400 on album switches: the native browse model has
// fields unknown to the strict HomeItem JSON decoder. Exercise the actual
// App.qml JavaScript functions rather than a duplicated implementation.
// Run with: node --test ui/qtquick/tests/test_listening_status_payload.cjs
const { test } = require("node:test")
const assert = require("node:assert/strict")
const fs = require("node:fs")
const path = require("node:path")

const app = fs.readFileSync(path.join(__dirname, "..", "App.qml"), "utf8")

function extractFunction(name) {
    const start = app.indexOf("    function " + name + "(")
    assert.ok(start >= 0, name + " must remain available in App.qml")
    const brace = app.indexOf("{", start)
    let depth = 0
    for (let i = brace; i < app.length; i++) {
        if (app[i] === "{") depth++
        else if (app[i] === "}" && --depth === 0)
            return app.slice(start, i + 1)
    }
    throw new Error("unclosed function " + name)
}

function listeningRequestPayload(root) {
    const functions = ["favoriteSnapshot", "favoriteKeyFor", "listeningStatusItems"]
        .map(extractFunction).join("\n")
    const evaluate = new Function("root", functions + "\n" +
        "root.favoriteSnapshot = favoriteSnapshot;" +
        "root.favoriteKeyFor = favoriteKeyFor;" +
        "return listeningStatusItems();")
    return evaluate(root)
}

test("album switch sends a HomeItem-shaped status payload, not browse metadata", () => {
    const target = { provider: "spotify", type: "spotify-album",
                     id: "album-1", uri: "spotify:album:album-1" }
    const browse = {
        id: "album-1", provider: "spotify", type: "spotify-album",
        provider_type: "album", provider_id: "album-1", parent_id: "artist-1",
        display_name: "Fabi Fuchs 01", name: "Fabi Fuchs 01",
        duration_ms: 1234567, artwork: "https://example.invalid/cover",
        playback_target: target
    }
    const items = listeningRequestPayload({
        spotifyBrowseItems: [browse], categories: [], spotifyBrowseStack: []
    })
    assert.equal(items.length, 1)
    const [item] = items
    assert.equal(item.title, "Fabi Fuchs 01")
    assert.equal(item.playback_target.uri, "spotify:album:album-1")
    const knownHomeItemFields = new Set([
        "id", "kind", "title", "subtitle", "cover", "provider",
        "playback_target", "browse_target", "command"
    ])
    for (const key of Object.keys(item)) {
        assert.ok(knownHomeItemFields.has(key), "unexpected HomeItem field: " + key)
    }
    assert.ok(!("provider_type" in item) && !("display_name" in item))
})

test("status batches deduplicate album IDs and exclude browse-only entries", () => {
    const target = { provider: "spotify", type: "spotify-album", uri: "spotify:album:one" }
    const root = {
        spotifyBrowseItems: [
            { provider: "spotify", provider_type: "album", provider_id: "one",
              display_name: "Album", playback_target: target },
            { provider: "spotify", provider_type: "artist", provider_id: "artist",
              display_name: "Artist",
              browse_target: { provider: "spotify", type: "artist", id: "artist" } }
        ],
        categories: [{ rows: [{ items: [
            { id: "one", provider: "spotify", title: "Album",
              playback_target: target },
            { id: "local", provider: "local-library", title: "Local",
              playback_target: { provider: "local-library", type: "local-folder", id: "local" } }
        ] }] }],
        spotifyBrowseStack: []
    }
    const items = listeningRequestPayload(root)
    assert.equal(items.length, 2)
    assert.equal(items[0].playback_target.uri, "spotify:album:one")
    assert.equal(items[1].playback_target.type, "local-folder")
})
