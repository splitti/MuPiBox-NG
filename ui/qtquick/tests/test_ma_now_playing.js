'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const qml = fs.readFileSync(path.join(__dirname, '../App.qml'), 'utf8');
const start = qml.indexOf('    function requestMusicAssistantPlayer(');
const end = qml.indexOf('    function playContentTarget(', start);
assert(start >= 0 && end > start);
let pushes = 0;
const root = {
  maNavigationGeneration: 1, maOpenPlayerDeadline: 0, pending: false,
  spotifyPending: false, sendspinDisplayed: false, sendspinState: '',
  playerView: false, playerQueueViewOpen: true,
  cancelCoverLaunch() {}, navPush() { pushes++; this.maNavigationGeneration++; }
};
Object.assign(root, new Function('root', qml.slice(start,end) +
  '\nreturn {requestMusicAssistantPlayer,maybeOpenMusicAssistantPlayer};')(root));
assert.equal(root.requestMusicAssistantPlayer({open_now_playing:false},1),false);
assert.equal(root.requestMusicAssistantPlayer({open_now_playing:true},0),false);
assert.equal(root.requestMusicAssistantPlayer({open_now_playing:true},1),true);
assert.equal(root.playerView,false);
root.sendspinDisplayed=true;root.sendspinState='playing';
root.maybeOpenMusicAssistantPlayer();
assert.equal(root.playerView,true);
assert.equal(root.playerQueueViewOpen,false);
assert.equal(pushes,1);
root.maybeOpenMusicAssistantPlayer();
assert.equal(pushes,1);
root.playerView=false;root.sendspinDisplayed=false;
root.requestMusicAssistantPlayer({open_now_playing:true},2);
root.maOpenPlayerDeadline=Date.now()-1;
root.sendspinDisplayed=true;
root.maybeOpenMusicAssistantPlayer();
assert.equal(root.playerView,false);
root.sendspinDisplayed=false;
root.requestMusicAssistantPlayer({open_now_playing:true},2);
root.gamesView=true;root.sendspinDisplayed=true;
root.maybeOpenMusicAssistantPlayer();
assert.equal(root.playerView,false);
assert.equal(root.maOpenPlayerDeadline,0);
assert.match(qml,/function navBack\(\) \{\s+root.maNavigationGeneration\+\+\s+root.maOpenPlayerDeadline = 0/);
assert.match(qml,/function navPush\(\) \{\s+root.maNavigationGeneration\+\+\s+root.maOpenPlayerDeadline = 0/);
console.log('Music Assistant Now Playing navigation: OK');
