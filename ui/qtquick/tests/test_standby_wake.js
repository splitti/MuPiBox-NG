'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const src = fs.readFileSync(__dirname + '/../App.qml', 'utf8');
const from = src.indexOf('function refreshUIState()');
const end = src.indexOf('    // markNetworkUnavailable', from);
assert(from >= 0 && end > from);
const refreshSource = src.slice(from, end).trim();
function apply(oldStandby, oldGeneration, nextStandby, nextGeneration) {
  // refreshUIState polls through root.requestPeriodicPoll (one request in
  // flight per endpoint, #48); stub only what the wake decision touches.
  const root = {
    standbyBlack: oldStandby, uiActivityGeneration: oldGeneration,
    backendPlaying: false, wakeCount: 0,
    periodicPollsInFlight: {}, sendspinPollIssued: 0, sendspinControlGeneration: 0,
    touchProfiles: {mode: 'off', active: '', profiles: []}, profileSwitcherVisible: false,
    screensaverActive: false, parentalLocked: false, touchSleepEnabled: false,
    requestPeriodicPoll(path, done) {
      assert.equal(path, '/api/ui-state');
      done({standby: nextStandby, activity_generation: nextGeneration, restart_generation: 0, statusbar_revision: 7});
    },
    wakeDisplay() { this.wakeCount++ },
    updateIdlePlayback() {},
    applySendspinSnapshot() {},
    samePollPayload() { return true },
    resetProfileNavigation() {},
    handleScreenshotGeneration() {},
    applyHAPairingDisplay() {},
    claimRFIDApp() {},
    claimCommunityTimer() {},
    presentRFIDPlayer() {}
  };
  const closedPopup = {opened: false, busy: false, close() {}};
  root.statusBarApps = {revision: 0};
  const fn = new Function('root', 'Qt', 'uiRestartGeneration', 'remoteMessageID', 'profileSwitcher', 'sleepTimerDialog', 'statusBarApps',
    'return (' + refreshSource + ')')(root, {quit() { throw Error('unexpected quit') }}, 0, 0, closedPopup, closedPopup, root.statusBarApps);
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
assert.equal(result.statusBarApps.revision, 7, 'a new status bar revision reaches the symbols');
console.log('Standby QML thaw/wake lifecycle: OK');
