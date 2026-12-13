'use strict';
// Regression test: a wall-clock jump (NTP sync after boot on a Pi without a
// real-time clock) must not count as idle time. Before the fix a forward
// jump made the deepest idle stage (standby/shutdown) fire right after boot.
// Run with: node ui/qtquick/tests/test_idle_clock_jump.js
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

assert.match(src, /onTriggered: \{\s*var now = Date\.now\(\)\s*root\.compensateIdleClockJump\(now, interval\)\s*root\.advanceIdle\(now\)/,
  'the idle timer must compensate clock jumps before advancing idle');
assert.match(src, /onRunningChanged: root\.idleClockLastMs = 0/,
  'a restarted idle timer must not mistake its pause for a clock jump');

let clock = 0;
const entered = [];
function makeRoot(start) {
  const root = {
    displayPowerSettingsLoaded: true,
    criticalBatteryScreenVisible: false,
    standbyBlack: false,
    idlePowerPending: false,
    backendPlaying: false,
    idlePlayingSteps: [],
    idleStoppedSteps: [{ after_seconds: 60, action: 'screensaver' }, { after_seconds: 600, action: 'shutdown' }],
    lastDisplayActivityMs: start,
    playbackStoppedMs: 0,
    idleClockLastMs: 0,
    idleDepth: 0,
    idleActionDepth: null,
    enterIdleStage(action, depth) { entered.push(action); this.idleDepth = depth; }
  };
  return root;
}
const code = 'return {advanceIdle: (' + extract('advanceIdle') + '), compensateIdleClockJump: (' +
  extract('compensateIdleClockJump') + '), idleActionDepth: (' + extract('idleActionDepth') + ')}';
const realNow = Date.now;
Date.now = () => clock;
function tick(root, funcs) {
  funcs.compensateIdleClockJump(clock, 1000);
  funcs.advanceIdle(clock);
}

try {
  // Boot with the fake-hwclock time, NTP jumps 10 h ahead after 15 s.
  clock = 1_000_000_000_000;
  const root = makeRoot(clock);
  const funcs = new Function('root', code)(root);
  root.idleActionDepth = funcs.idleActionDepth;
  for (let i = 0; i < 15; i++) { clock += 1000; tick(root, funcs); }
  clock += 10 * 3600 * 1000;
  tick(root, funcs);
  assert.deepEqual(entered, [], 'a forward clock jump must not trigger any idle stage');
  // Real idle time still counts: screensaver after 60 s, shutdown 600 s later.
  for (let i = 0; i < 50; i++) { clock += 1000; tick(root, funcs); }
  assert.deepEqual(entered, ['screensaver'], 'screensaver must follow after 60 s of real idle time');
  for (let i = 0; i < 600; i++) { clock += 1000; tick(root, funcs); }
  assert.deepEqual(entered, ['screensaver', 'shutdown'], 'shutdown must follow after 600 more seconds');

  // A backward jump must not keep the box awake until the clock catches up.
  entered.length = 0;
  clock = 2_000_000_000_000;
  const back = makeRoot(clock);
  const funcsBack = new Function('root', code)(back);
  back.idleActionDepth = funcsBack.idleActionDepth;
  for (let i = 0; i < 10; i++) { clock += 1000; tick(back, funcsBack); }
  clock -= 5 * 3600 * 1000;
  for (let i = 0; i < 51; i++) { clock += 1000; tick(back, funcsBack); }
  assert.deepEqual(entered, ['screensaver'], 'a backward clock jump must not postpone idle');

  // Ordinary ticks with small jitter are not touched.
  const steady = makeRoot(clock);
  const funcsSteady = new Function('root', code)(steady);
  steady.idleClockLastMs = clock;
  clock += 1300;
  funcsSteady.compensateIdleClockJump(clock, 1000);
  assert.equal(steady.lastDisplayActivityMs, clock - 1300, 'normal ticks must not shift the anchor');
} finally {
  Date.now = realNow;
}
console.log('idle clock jump: ok');
