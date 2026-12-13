'use strict';
const fs = require('node:fs');
const assert = require('node:assert/strict');
const src = fs.readFileSync(__dirname + '/../App.qml', 'utf8');
function extract(name) {
  const at = src.indexOf('function ' + name + '(');
  assert(at > 0, name + ' is missing');
  const begin = src.indexOf('{', at);
  let depth = 0;
  for (let i = begin; i < src.length; i++) {
    if (src[i] === '{') depth++;
    if (src[i] === '}' && --depth === 0) return src.slice(at, i + 1);
  }
  throw new Error('Unbalanced function ' + name);
}
const originalNow = Date.now;
let now = 1000000;
Date.now = () => now;
const stages = [];
const root = {
  displayPowerSettingsLoaded: true, criticalBatteryScreenVisible: false,
  standbyBlack: false, idlePowerPending: false,
  backendPlaying: true, playbackStoppedMs: 0, idleDepth: 2,
  lastDisplayActivityMs: now - 600000,
  idlePlayingSteps: [{after_seconds: 300, action: 'dim'}, {after_seconds: 300, action: 'screensaver'}],
  idleStoppedSteps: [{after_seconds: 180, action: 'off'}, {after_seconds: 180, action: 'standby'}, {after_seconds: 180, action: 'shutdown'}],
  wakeDisplay() { this.lastDisplayActivityMs = now; this.idleDepth = 0; },
  enterIdleStage(action, depth) { stages.push(action); this.idleDepth = depth; }
};
const funcs = new Function('root', 'return {' +
  'updateIdlePlayback: (' + extract('updateIdlePlayback') + '),' +
  'advanceIdle: (' + extract('advanceIdle') + ')}')(root);
try {
  assert.match(src, /root\.updateIdlePlayback\(playingNow\)/);
  funcs.updateIdlePlayback(false);
  assert.equal(root.idleDepth, 0);
  assert.equal(root.playbackStoppedMs, now);
  funcs.advanceIdle(now + 179999);
  assert.deepEqual(stages, []);
  // A repeated paused/stopped snapshot must not restart the timer.
  const pauseTime = now;
  now += 90000;
  funcs.updateIdlePlayback(false);
  assert.equal(root.playbackStoppedMs, pauseTime);
  funcs.advanceIdle(pauseTime + 180000);
  funcs.advanceIdle(pauseTime + 360000);
  funcs.advanceIdle(pauseTime + 540000);
  assert.deepEqual(stages, ['off', 'standby', 'shutdown']);
  // Resuming playback starts the playing chain from zero as well.
  now = pauseTime + 550000;
  funcs.updateIdlePlayback(true);
  assert.equal(root.idleDepth, 0);
  assert.equal(root.playbackStoppedMs, 0);
  funcs.advanceIdle(now + 299999);
  assert.equal(stages.length, 3);
  funcs.advanceIdle(now + 300000);
  assert.deepEqual(stages, ['off', 'standby', 'shutdown', 'dim']);
} finally {
  Date.now = originalNow;
}
console.log('Idle playback transitions: pause, repeat, ordered stopped stages, resume OK');
