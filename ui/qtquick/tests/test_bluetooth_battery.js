'use strict';
// Exercise the actual JavaScript functions from App.qml without needing Qt on CI.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const source = fs.readFileSync(__dirname + '/../App.qml', 'utf8');

function getFunction(name, next) {
    const start = source.indexOf('    function ' + name + '(');
    const end = source.indexOf('    function ' + next + '(', start);
    assert(start >= 0 && end > start, 'missing QML function ' + name);
    return source.slice(start, end).trim();
}
const valid = new Function('return (' + getFunction('validBluetoothBattery', 'bluetoothBatteryColor') + ')')();
for (const value of [0, 1, 73, 100]) assert.equal(valid(value), true);
for (const value of [undefined, null, -1, 101, NaN, '73']) assert.equal(valid(value), false);

function check(devices, selectedID) {
    const root = {
        bluetoothEnabled: true,
        bluetoothStatusRequestRunning: false,
        bluetoothHeadphoneBattery: null,
        bluetoothConnectedNames: [],
        outputTargets: selectedID ? [{ id: selectedID, active: true }] : [],
        validBluetoothBattery: valid,
        samePollPayload: (a, b) => JSON.stringify(a) === JSON.stringify(b)
    };
    const requestJson = (_method, _url, _body, success) => success({devices});
    const fn = new Function('root', 'requestJson',
        'return (' + getFunction('refreshBluetoothStatus', 'outputKindBadge') + ')')(root, requestJson);
    fn();
    assert.equal(root.bluetoothStatusRequestRunning, false);
    return root;
}
const headset = {name:'JBL JR310BT', address:'AA:BB:CC:DD:EE:FF',
                 audio_sink:true, connected:true, battery_percent:74};
assert.equal(check([headset]).bluetoothHeadphoneBattery, 74);
assert.equal(check([{...headset,battery_percent:0}]).bluetoothHeadphoneBattery, 0);
assert.equal(check([{...headset,battery_percent:null}]).bluetoothHeadphoneBattery, null);
assert.equal(check([{...headset,connected:false}]).bluetoothHeadphoneBattery, null);
assert.equal(check([{...headset,battery_percent:101}]).bluetoothHeadphoneBattery, null);
assert.equal(check([{...headset,audio_sink:false}]).bluetoothHeadphoneBattery, null);
const other = {...headset, address:'11:22:33:44:55:66', battery_percent:22};
assert.equal(check([other,headset], 'bluetooth:AA:BB:CC:DD:EE:FF').bluetoothHeadphoneBattery, 74);
assert.match(source, /visible: !!targetData\.connected && root\.validBluetoothBattery\(targetData\.battery_percent\)/);
assert.match(source, /property bool headphoneMode: root\.validBluetoothBattery\(root\.bluetoothHeadphoneBattery\)/);
console.log('Bluetooth battery UI status: OK');
