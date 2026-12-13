const { test } = require("node:test")
const assert = require("node:assert/strict")
const fs = require("node:fs")
const path = require("node:path")

const app = fs.readFileSync(path.join(__dirname, "..", "App.qml"), "utf8")

test("visible category and browse filters omit unknown but keep all as default", () => {
    assert.match(app, /property string listeningFilter: "all"/)
    const models = app.match(/model: \["all", "unheard", "started", "completed"\]/g) || []
    assert.equal(models.length, 2, "both browsing contexts must have four visible filter tabs")
    assert.doesNotMatch(app, /model: \["all", "unheard", "started", "completed", "unknown"\]/)
    // Unknown remains an internal state when the API has not yet resolved an
    // album. It must not silently become "unheard" after a request fails.
    assert.match(app, /return entry && entry\.state \? entry\.state : "unknown"/)
})

test("listening menu defaults to automatic detection before first lookup", () => {
    const start = app.indexOf("    function listeningMenuSelection(item) {")
    assert.ok(start >= 0)
    const end = app.indexOf("\n    function ", start + 1)
    const body = app.slice(start, end)
    assert.match(body, /return entry \? \(entry\.manual_status \|\| ""\) : ""/)
    assert.match(app, /model: \["completed", "unheard", ""\]/)
})
