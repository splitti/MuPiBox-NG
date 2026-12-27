'use strict';
// The switch-off symbol must ask for the PIN whether or not a timer runs.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const src = fs.readFileSync(__dirname + '/../App.qml', 'utf8');
function take(name) {
  const from = src.indexOf('function ' + name + '(');
  assert(from >= 0, name);
  return src.slice(from, src.indexOf('\n    }\n', from) + 6);
}
function box(status) {
  const root = {displayPowerMenuOpen: false};
  const pad = {opened: false, open() { this.opened = true }};
  const vars = ['touchSleepEnabled', 'touchSleepPINRequired', 'touchAlarmSetup', 'touchPINSet', 'touchSleepRemaining', 'touchSleepAction', 'timedPoweroffRemaining'];
  new Function('root', 'data', 'var ' + vars.join(',') + ';(' + take('applyTouchSleepStatus') + ')(data);' +
    vars.map(v => 'root.' + v + '=' + v).join(';'))(root, status);
  new Function('root', 'statusPowerPin', '(' + take('openStatusPower') + ')()')(root, pad);
  return {menu: root.displayPowerMenuOpen, pad: pad.opened};
}
assert.deepEqual(box({touch_pin_set: true, touch_sleep_pin_required: false}), {menu: false, pad: true}, 'no timer running');
assert.deepEqual(box({touch_pin_set: true, touch_sleep_pin_required: true}), {menu: false, pad: true}, 'timer running');
assert.deepEqual(box({}), {menu: false, pad: false}, 'no PIN set');
const symbol = src.slice(src.indexOf('objectName: "status-power"'));
assert.match(symbol.slice(0, 400), /visible: root\.statusPowerShown && root\.touchPINSet && !root\.parentalLocked/);
console.log('status power PIN: ok');
