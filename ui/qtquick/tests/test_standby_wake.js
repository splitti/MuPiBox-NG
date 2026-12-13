'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const src = fs.readFileSync(__dirname + '/../App.qml', 'utf8');
const from = src.indexOf('function refreshUIState()');
const end = src.indexOf('    // markNetworkUnavailable', from);
assert(from >= 0 && end > from);
const refreshSource = src.slice(from, end).trim();
function apply(oldStandby, oldGeneration, nextStandby, nextGeneration) {
  const root = {
    standbyBlack: oldStandby, uiActivityGeneration: oldGeneration,
    backendPlaying: false, wakeCount: 0,
    wakeDisplay() { this.wakeCount++ },
    handleScreenshotGeneration() {},
    applyHAPairingDisplay() {},
    maybeOpenMusicAssistantPlayer() {},
    presentRFIDPlayer() {}
  };
  const requestJson = (_, path, _payload, done) => {
    assert.equal(path, '/api/ui-state');
    done({standby: nextStandby, activity_generation: nextGeneration, restart_generation: 0});
  };
  const fn = new Function('root', 'requestJson', 'Qt', 'uiRestartGeneration', 'remoteMessageID',
    'return (' + refreshSource + ')')(root, requestJson, {quit() { throw Error('unexpected quit') }}, 0, 0);
  fn();
  return root;
}
let result = apply(true, 2, false, 2);
assert.equal(result.wakeCount, 1, 'standby release must wake even if activity counter was missed');
assert.equal(result.standbyBlack, false);
result = apply(true, 2, false, 3);
assert.equal(result.wakeCount, 1, 'one wake, not two, if both transitions occur');
result = apply(true, 2, true, 2);
assert.equal(result.wakeCount, 0, 'standby must stay asleep while active');
result = apply(false, 2, false, 2);
assert.equal(result.wakeCount, 0, 'normal polling must not cause spurious wakes');
console.log('Standby QML thaw/wake lifecycle: OK');
