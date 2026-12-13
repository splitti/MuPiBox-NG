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
const root = {
  displayIdleActive: true,
  displayIdleStageAction: 'screensaver',
  displaySleepState: 'screensaver',
  idlePowerPending: false,
  standbyBlack: false,
  idleDepth: 2,
  screensaverBodyLength: 22,
  screensaverWorm: { length: 22 },
  screensaverTurboSteps: 9,
  screensaverGameOver: true,
  screensaverGameOverUntil: 1234,
  applyIlluminationBrightness() {},
  setDisplayBacklight() {}
};
Object.defineProperty(root, 'screensaverActive', {
  get() {
    return this.displayIdleActive && this.displayIdleStageAction === 'screensaver'
      && this.displaySleepState === 'screensaver' && !this.idlePowerPending && !this.standbyBlack;
  }
});
let request, fade = 0, steps = 0;
const callbacks = (method, path, data, success, failure) => {
  request = { method, path, data, success, failure };
};
const code = 'return {enterIdleStage: (' + extract('enterIdleStage') +
  '), screensaverStep: (' + extract('screensaverStep') +
  '), releaseScreensaverWorm: (' + extract('releaseScreensaverWorm') + ')}';
const funcs = new Function('root', 'requestJson', 'displayFadeOffTimer', 'displaySleepOverlay', 'ScreensaverWorm', code)(
  root, callbacks, {restart() { fade++ }}, {opacity: 0}, {step() { steps++ }}
);
assert.match(src, /visible: root\.screensaverActive/);
assert.match(src, /running: root\.screensaverActive/);
assert.match(src, /else\s*\{\s*root\.releaseGalleryScreensaver\(\)\s*root\.releaseScreensaverWorm\(\)/);
assert(root.screensaverActive, 'screensaver should initially be active');
funcs.enterIdleStage('off', 3);
assert(!root.screensaverActive, 'display-off must stop animation immediately');
funcs.screensaverStep();
assert.equal(steps, 0);
assert.equal(fade, 1);
funcs.releaseScreensaverWorm();
assert.equal(root.screensaverBodyLength, 0);
assert.equal(root.screensaverWorm, null);
assert.equal(root.screensaverTurboSteps, 0);
root.displayIdleStageAction = 'screensaver';
root.displaySleepState = 'screensaver';
root.screensaverWorm = {};
root.screensaverBodyLength = 16;
assert(root.screensaverActive);
funcs.enterIdleStage('standby', 4);
assert.equal(request.path, '/api/ui/idle-power');
assert.equal(request.data.action, 'standby');
assert.equal(root.displayIdleStageAction, 'standby');
assert(!root.screensaverActive, 'standby request must stop animation immediately');
funcs.screensaverStep();
assert.equal(steps, 0);
request.success();
assert(!root.screensaverActive, 'accepted standby must not restart screensaver');
root.displayIdleStageAction = 'screensaver';
root.idlePowerPending = false;
funcs.enterIdleStage('standby', 4);
request.failure();
assert(root.screensaverActive, 'rejected standby restores previous idle stage');
root.standbyBlack = true;
assert(!root.screensaverActive, 'backend standby must stop animation');
console.log('Screensaver idle lifecycle: display-off, standby, guard and rejection OK');
