'use strict';
// When the system agent stops the Qt service to power down DSI, QML is
// freshly created at wake, while playback in the backend keeps running.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const src = fs.readFileSync(__dirname + '/../App.qml', 'utf8');

const name = 'restorePlayerAfterUIRestart';
const at = src.indexOf('function ' + name + '(');
assert(at > 0, 'restart restore function is required');
const end = src.indexOf('    // Persistent mini-player layout.', at);
assert(end > at);
const code = src.slice(at, end).trim();
const build = new Function('root', 'return (' + code + ')');

function scenario({ mode = 'dedicated', source = 'local', playing = true,
                    localReady = true, spotifyReady = true, infoReady = true } = {}) {
    const root = {
        startupAutostartChecked: true,
        startupAutostartLoading: false,
        playerBootRestorePending: true,
        playerBootLocalReady: localReady,
        playerBootSpotifyReady: spotifyReady,
        playerBootInfoReady: infoReady,
        playerMode: mode,
        playbackSessionActive: playing && source !== 'none',
        playerView: false,
        playerQueueViewOpen: true
    };
    return { root, restore: build(root) };
}

let { root, restore } = scenario();
restore();
assert.equal(root.playerView, true, 'local playing after Qt service restart reopens Player');
assert.equal(root.playerQueueViewOpen, false);
assert.equal(root.playerBootRestorePending, false);

({ root, restore } = scenario({ source: 'spotify' }));
restore();
assert.equal(root.playerView, true, 'Spotify playing after Qt restart reopens Player');

({ root, restore } = scenario({ playing: false }));
restore();
assert.equal(root.playerView, false, 'empty/finished session remains at Home');

({ root, restore } = scenario({ mode: 'persistent' }));
restore();
assert.equal(root.playerView, false, 'persistent remains on Home with mini-player');

({ root, restore } = scenario({ localReady: false }));
restore();
assert.equal(root.playerBootRestorePending, true, 'wait for first local status');
root.playerBootLocalReady = true;
restore();
assert.equal(root.playerView, true);

({ root, restore } = scenario({ spotifyReady: false }));
restore();
assert.equal(root.playerBootRestorePending, true, 'wait for Spotify status to avoid wrong source');
root.playerBootSpotifyReady = true;
restore();
assert.equal(root.playerView, true);

({ root, restore } = scenario({ infoReady: false, mode: 'persistent' }));
restore();
assert.equal(root.playerBootRestorePending, true, 'must not use default dedicated before config arrives');
root.playerBootInfoReady = true;
restore();
assert.equal(root.playerView, false);

({ root, restore } = scenario());
restore();
root.playerView = false;
restore();
assert.equal(root.playerView, false, 'never reopen Player after a deliberate navigation/close');

assert.match(src, /playerMode = data && data\.player[\s\S]{0,170}root\.playerBootInfoReady = true/);
assert.match(src, /root\.reconcileInitialActiveSource\(\);?\s*root\.playerBootLocalReady = true/);
assert.match(src, /root\.reconcileInitialActiveSource\(\);?\s*root\.playerBootSpotifyReady = true/);
console.log('Qt restart / Player recovery: OK');
