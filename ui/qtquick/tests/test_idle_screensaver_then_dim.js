'use strict';
const fs = require('node:fs');
const assert = require('node:assert/strict');
const src = fs.readFileSync(__dirname + '/../App.qml', 'utf8');
function extract(name) {
  const at = src.indexOf('function ' + name + '(');
  assert(at >= 0, name + ' must exist');
  const begin = src.indexOf('{', at);
  let depth = 0;
  for (let i = begin; i < src.length; i++) {
    if (src[i] === '{') depth++;
    if (src[i] === '}' && --depth === 0) return src.slice(at, i + 1);
  }
  throw new Error('Unbalanced ' + name);
}
const calls = [];
const root = {
  displayPowerSettingsLoaded: true, criticalBatteryScreenVisible: false,
  standbyBlack: false, idlePowerPending: false, backendPlaying: true,
  idlePlayingSteps: [{after_seconds: 300, action: 'screensaver'}, {after_seconds: 900, action: 'dim'}],
  idleStoppedSteps: [], lastDisplayActivityMs: 1000000, playbackStoppedMs: 0,
  idleDepth: 0, displayIdleActive: false, displayIdleStageAction: '',
  displaySleepState: 'awake', displayEffectiveBrightness: 100, displayIdleBrightness: 10,
  applyIlluminationBrightness() {},
  setDisplayBacklight(power, brightness) { calls.push([power, brightness]) },
};
Object.defineProperty(root, 'screensaverActive', {get() {
  return this.displayIdleActive && this.displayIdleStageAction === 'screensaver'
      && this.displaySleepState === 'screensaver';
}});
const code = 'return {advanceIdle: (' + extract('advanceIdle') + '), enterIdleStage: ('
  + extract('enterIdleStage') + ')}';
const funcs = new Function('root','requestJson','displayFadeOffTimer','displaySleepOverlay', code)(
  root, () => {throw Error('Unexpected standby')}, {restart(){}}, {opacity:0});
root.enterIdleStage = funcs.enterIdleStage;
funcs.advanceIdle(1000000 + 299000);
assert.equal(calls.length, 0, 'No action before 5 minutes');
funcs.advanceIdle(1000000 + 300000);
assert(root.screensaverActive, 'Screensaver starts after 5 minutes');
assert.deepEqual(calls, [['on', 100]], 'Screensaver initially keeps current brightness');
funcs.advanceIdle(1000000 + 1199000);
assert.deepEqual(calls, [['on', 100]]);
funcs.advanceIdle(1000000 + 1200000);
assert(root.screensaverActive, 'Dim must not destroy screensaver');
assert.deepEqual(calls, [['on', 100], ['on', 10]], 'Dim after additional 15 minutes');
assert.equal(root.idleDepth, 2, 'Second stage is applied by sequence order');
funcs.advanceIdle(1000000 + 1300000);
assert.equal(calls.length, 2, 'No repeated backlight commands');
console.log('screensaver -> dim: ordered stages, overlay and brightness OK');
