// Regression tests for the JavaScript methods embedded in App.qml.
// Run with: node --test ui/qtquick/tests/test_listening_status_sync.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");

const qml = fs.readFileSync(path.join(__dirname, "..", "App.qml"), "utf8");
function method(name) {
    const start = qml.indexOf("    function " + name + "(");
    assert.ok(start >= 0, name + " is missing");
    const end = qml.indexOf("\n    }\n", start);
    assert.ok(end > start, name + " has no end");
    return qml.slice(start, end + "\n    }".length).trim();
}
const names = ["listeningStatusItems", "listeningState", "listeningMenuSelection", "listeningCount", "filteredListeningItems", "refreshListeningStatuses", "markListening"];
// trUi() resolves display text through UiStrings.js, as in App.qml.
const uiStrings = vm.createContext({});
vm.runInContext(fs.readFileSync(path.join(__dirname, "..", "UiStrings.js"), "utf8").replace(/^\s*\.pragma library\s*$/m, ""), uiStrings);

function fixture(count = 173) {
    const calls = [];
    const items = Array.from({length: count}, (_, i) => ({
        id: "album-" + i, title: "Album " + i,
        playback_target: {provider: "spotify", type: "spotify-album", uri: "spotify:album:" + i}
    }));
    const root = {
        backendOnline: true, listeningRequestRunning: false,
        listeningRefreshPending: false, listeningStatusRevision: 0,
        listeningLastRefreshMS: 0, listeningStatuses: {}, listeningStatusErrorCode: 0,
        spotifyBrowseItems: items, categories: [], boxLanguage: "de",
        favoriteKeyFor: item => item.id,
        favoriteSnapshot: item => item,
        canTrackListening: () => true,
        requestJson: (method, url, payload, done, failed) => calls.push({method, url, payload, done, failed}),
        showMessage: msg => { root.lastMessage=msg; },
        trUi: key => uiStrings.text(root.boxLanguage, key)
    };
    const Qt = {callLater: callback => callback()};
    for (const name of names) {
        root[name] = vm.runInNewContext("(" + method(name) + ")", {root, Qt, Date, Object, Number});
    }
    function answerResolve(call, overrides = {}) {
        assert.equal(call.url, "/api/listening-status/resolve");
        const statuses = {};
        for (const item of call.payload.items) {
            statuses[item.id] = overrides[item.id] || {state: "unheard", percent: 0};
        }
        call.done({statuses});
    }
    function drain(overrides) {
        let guard = 0;
        while (root.listeningRequestRunning) {
            assert.ok(++guard < 30, "resolve did not finish");
            assert.ok(calls.length > 0);
            answerResolve(calls.shift(), overrides);
        }
    }
    return {root, items, calls, answerResolve, drain};
}

test("173 albums are not assumed unheard before resolve; batches publish progress", () => {
    const {root, items, calls, answerResolve, drain} = fixture();
    assert.equal(root.listeningState(items[0]), "unknown");
    assert.equal(root.listeningCount(items, "unheard"), 0);
    // Without a manual override the menu checks "automatic" (""); there is
    // no "unknown" option to select.
    assert.equal(root.listeningMenuSelection(items[0]), "");
    root.refreshListeningStatuses(true);
    assert.equal(calls[0].payload.items.length, 40);
    answerResolve(calls.shift(), {[items[0].id]: {state:"completed", percent:100}});
    assert.equal(root.listeningCount(items, "completed"), 1);
    assert.equal(root.listeningCount(items, "unheard"), 39);
    drain();
    assert.equal(root.listeningCount(items, "completed"), 1); // First page stays completed
    assert.equal(root.listeningCount(items, "unheard"), 172);
});

test("acknowledged manual mark updates filter and selected menu option immediately", () => {
    const {root, items, calls, drain} = fixture(3);
    root.refreshListeningStatuses(true);
    drain();
    root.markListening(items[0], "completed");
    const marked = calls.shift();
    assert.equal(marked.url, "/api/listening-status/mark");
    marked.done({key: items[0].id});
    assert.equal(root.listeningState(items[0]), "completed");
    assert.equal(root.listeningCount(items, "unheard"), 2);
    assert.equal(root.listeningMenuSelection(items[0]), "completed");
    drain({[items[0].id]: {state:"completed", percent:100, manual_status:"completed"}});
    assert.equal(root.listeningCount(items, "completed"), 1);
    root.markListening(items[0], "");
    calls.shift().done({key:items[0].id});
    assert.equal(root.listeningState(items[0]), "unknown");
    drain({[items[0].id]: {state:"completed", percent:100}});
    assert.equal(root.listeningMenuSelection(items[0]), "");
});

test("a stale in-flight resolve cannot undo a manual change", () => {
    const {root, items, calls, answerResolve, drain} = fixture(2);
    root.refreshListeningStatuses(true);
    const stale = calls.shift();
    root.markListening(items[0], "completed");
    const marked = calls.shift();
    assert.equal(marked.url, "/api/listening-status/mark");
    marked.done({key:items[0].id});
    assert.equal(root.listeningState(items[0]), "completed");
    answerResolve(stale); // started before the mark, contains stale "unheard"
    assert.equal(root.listeningState(items[0]), "completed");
    assert.equal(calls[0].url, "/api/listening-status/resolve");
    drain({[items[0].id]: {state:"completed", percent:100, manual_status:"completed"}});
    assert.equal(root.listeningState(items[0]), "completed");
});

test("a new browse page while resolving triggers a fresh lookup", () => {
    const {root, items, calls, answerResolve, drain} = fixture(1);
    root.refreshListeningStatuses(true);
    const first = calls.shift();
    const another = {id:"another", playback_target:{provider:"spotify",type:"spotify-album",uri:"spotify:album:another"}};
    root.spotifyBrowseItems.push(another);
    root.refreshListeningStatuses(true);
    assert.equal(root.listeningRefreshPending, true);
    answerResolve(first);
    assert.equal(calls[0].payload.items.length, 2);
    drain();
    assert.equal(root.listeningState(another), "unheard");
});

test("failed status lookup does not convert unknown books to unheard", () => {
    const {root, items, calls} = fixture(2);
    root.refreshListeningStatuses(true);
    calls.shift().failed(503);
    assert.equal(root.listeningRequestRunning, false);
    assert.equal(root.listeningLastRefreshMS, 0);
    assert.equal(root.listeningStatusErrorCode, 503);
    assert.match(root.lastMessage, /HTTP 503/);
    assert.equal(root.listeningState(items[0]), "unknown");
    assert.equal(root.listeningCount(items, "unheard"), 0);
});

test("when all 173 statuses fail to load, the covers stay reachable through \"all\"", () => {
    const {root, items, calls} = fixture();
    root.refreshListeningStatuses(true);
    calls.shift().failed(503);
    root.listeningFilter = "unknown";
    assert.equal(root.listeningCount(items, "unheard"), 0);
    assert.equal(root.listeningCount(items, "unknown"), 173);
    assert.equal(root.filteredListeningItems(items).length, 173);
    root.listeningFilter = "all";
    assert.equal(root.filteredListeningItems(items).length, 173);
    assert.match(qml, /unknown:"Nicht geladen"/);
    // The filter chips are "all", "unheard", "started", "completed" (since
    // the NG 1.1.1 import); unloaded covers stay reachable through "all".
    assert.match(qml, /model: \["all", "unheard", "started", "completed"\]/);
});

test("invalid status response is visible as an error rather than silently empty filters", () => {
    const {root, items, calls} = fixture(4);
    root.refreshListeningStatuses(true);
    calls.shift().done({unexpected:"schema"});
    assert.equal(root.listeningStatusErrorCode, -1);
    assert.match(root.lastMessage, /Hörstatus nicht geladen/);
    assert.equal(root.listeningCount(items, "unknown"), 4);
});
