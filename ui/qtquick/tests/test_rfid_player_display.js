'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const qml = fs.readFileSync(path.join(__dirname, '../App.qml'), 'utf8');
const start = qml.indexOf('    function presentRFIDPlayer(');
const end = qml.indexOf('    function refreshUIState(', start);
assert(start >= 0 && end > start);
let pushes = 0;
const root = {
  startupAutostartChecked:true,startupAutostartLoading:false,
  rfidPlayerGeneration: 0, playerView: false, playerQueueViewOpen: true,
  cancelCoverLaunch() {}, navPush() { pushes++; }
};
root.presentRFIDPlayer = new Function('root', qml.slice(start,end) +
  '\nreturn presentRFIDPlayer;')(root);
root.presentRFIDPlayer({});
assert.equal(root.playerView, false);
root.presentRFIDPlayer({rfid_player_generation:1});
assert.equal(root.playerView, true);
assert.equal(root.playerQueueViewOpen, false);
assert.equal(pushes, 1);
root.playerView=false;
root.presentRFIDPlayer({rfid_player_generation:1});
assert.equal(root.playerView, false);
root.presentRFIDPlayer({rfid_player_generation:2,ha_pairing:{}});
assert.equal(root.playerView, false);
root.presentRFIDPlayer({rfid_player_generation:2});
assert.equal(root.playerView, true);
root.playerView=false;root.gamesView=true;
root.presentRFIDPlayer({rfid_player_generation:3});
assert.equal(root.playerView,false);
root.gamesView=false;
root.presentRFIDPlayer({rfid_player_generation:3});
assert.equal(root.playerView,false);
console.log('RFID player display: OK');
