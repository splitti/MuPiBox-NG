'use strict';
// Regression: a live station's backend snapshot may tick for 0–2 seconds,
// then reset. The admin must show LIVE rather than a fake elapsed counter.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '..', 'static', 'admin', 'admin.js'), 'utf8');
const css = fs.readFileSync(path.join(__dirname, '..', 'static', 'admin', 'admin.css'), 'utf8');
const start = source.indexOf('function formatPlaybackTime(ms){');
const end = source.indexOf('function updateQuickPlaybackStatus(now){', start);
assert.ok(start >= 0 && end > start);
assert.match(css, /\.quick-progress-live.*\.quick-progress-track\{display:none\}/);
const elements = {};
for (const id of ['quick-progress', 'quick-progress-position', 'quick-progress-duration', 'quick-progress-fill']) {
  elements[id] = { hidden: true, textContent: '', style: { width: '' }, classList: {
    toggle(name, active) { elements[id][name] = active; }
  }};
}
const clock = {now: Date.now()};
class FakeDate extends Date {static now() {return clock.now;}}
const context = {
  Date: FakeDate,
  quickNowAt: clock.now,
  quickNow: {source:'radio',state:'playing',live:true,position_ms:0,duration_ms:0},
  $: id => elements[id],
  t: (_key, fallback) => fallback
};
vm.createContext(context);
vm.runInContext(source.slice(start,end),context);
const render = vm.runInContext('renderQuickProgress',context);
for (let ms of [0,1000,2000,0,1000]) {
  context.quickNow.position_ms = ms;
  clock.now += 1000;
  render();
  assert.equal(elements['quick-progress'].hidden, false);
  assert.equal(elements['quick-progress'].quickProgressLive, undefined);
  assert.equal(elements['quick-progress']['quick-progress-live'], true);
  assert.equal(elements['quick-progress-position'].textContent, '');
  assert.equal(elements['quick-progress-duration'].textContent,'Live');
  assert.equal(elements['quick-progress-fill'].style.width,'0%');
}
context.quickNow={source:'local',state:'paused',live:false,position_ms:2000,duration_ms:60000};
render();
assert.equal(elements['quick-progress']['quick-progress-live'],false);
assert.equal(elements['quick-progress-position'].textContent,'0:02');
assert.equal(elements['quick-progress-duration'].textContent,'1:00');
console.log('Quick Controls: live radio does not invent a ticking track duration; finite playback still works.');
