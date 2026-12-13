'use strict';
// Every touch counts as idle activity (kids apps are not playback), but the
// first touch on the screensaver/black display must stay with its wake
// overlay. Run with: node ui/qtquick/tests/test_touch_activity.js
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
const layer = src.indexOf('id: touchActivityLayer');
assert(layer > 0, 'touch activity layer missing');
assert.match(src.slice(layer, layer + 400), /PointHandler \{[\s\S]*onActiveChanged: if \(active\) root\.noteTouchActivity\(\)[\s\S]*onPointChanged: if \(active\) root\.noteTouchActivity\(\)/);
assert(!/^    TapHandler \{/m.test(src), 'the root TapHandler only saw empty areas and must not come back as the activity source');

let clock = 1_000_000;
const realNow = Date.now;
Date.now = () => clock;
function make(state, idle) {
  const root = { displaySleepState: state, displayIdleActive: idle, lastDisplayActivityMs: 0, woke: 0, noted: 0 };
  root.noteDisplayActivity = () => { root.noted++; root.lastDisplayActivityMs = Date.now(); };
  root.wakeDisplay = () => { root.woke++; };
  return root;
}
const code = 'return (' + extract('noteTouchActivity') + ')';
try {
  // Awake: a touch (e.g. a piano key) resets the idle timer; drag points are throttled.
  let r = make('awake', false);
  let f = new Function('root', code)(r);
  f(); assert.equal(r.noted, 1);
  clock += 300; f(); assert.equal(r.noted, 1, 'drag points within 1 s are throttled');
  clock += 900; f(); assert.equal(r.noted, 2, 'continued drawing keeps the box awake');

  // Dimmed: the touch wakes the display directly.
  r = make('dimmed', true); f = new Function('root', code)(r);
  f(); assert.equal(r.woke, 1); assert.equal(r.noted, 0);

  // Screensaver and display off: the wake overlay owns the first touch.
  for (const state of ['screensaver', 'fading-out', 'sleeping']) {
    r = make(state, true); f = new Function('root', code)(r);
    f(); assert.equal(r.woke + r.noted, 0, state + ' must leave the touch to its wake overlay');
  }
} finally {
  Date.now = realNow;
}
console.log('touch activity: ok');
