'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const qml = fs.readFileSync(path.join(__dirname, '../App.qml'), 'utf8');
const start = qml.indexOf('    function applySendspinSnapshot(');
const end = qml.indexOf('    function refreshUIState()', start);
const commandStart = qml.indexOf('    function musicAssistantCommand(');
const commandEnd = qml.indexOf('    function onPreviousTapped()', commandStart);
assert(start >= 0 && end > start && commandStart >= 0 && commandEnd > commandStart);
const root = {
    sendspinControlGeneration: 0, sendspinPollApplied: 0, sendspinControlPending: false,
    sendspinActive: true, sendspinTitle: 'MA', sendspinState: 'playing',
    maybeOpenMusicAssistantPlayer() {}, refreshUIState() {}, showMessage() {}
};
let done;
const clockSource = fs.readFileSync(path.join(__dirname, '../ProgressClock.js'), 'utf8').replace(/^\.pragma library\s*/, '');
const ProgressClock = new Function(clockSource + '\nreturn {reconcile, positionAt};')();
const funcs = new Function('root','requestJson','ProgressClock',
    qml.slice(start,end) + qml.slice(commandStart,commandEnd) +
    '\nreturn {applySendspinSnapshot, musicAssistantCommand};')(root, (method,path,payload,success) => {done = success;}, ProgressClock);
const ma = {sendspin_active:true,sendspin_title:'MA',sendspin_state:'paused'};
const idle = {sendspin_active:false};
funcs.musicAssistantCommand('pause');
assert.equal(root.sendspinControlPending,true);
funcs.applySendspinSnapshot(idle,1,1);
assert.equal(root.sendspinActive,true);
done();
assert.equal(root.sendspinState,'paused');
funcs.applySendspinSnapshot(idle,2,1);
assert.equal(root.sendspinActive,true,'late snapshot from pending control');
funcs.applySendspinSnapshot(ma,4,2);
funcs.applySendspinSnapshot(idle,3,2);
assert.equal(root.sendspinActive,true,'out-of-order UI-state poll');
funcs.musicAssistantCommand('stop');
funcs.applySendspinSnapshot(idle,5,3);
assert.equal(root.sendspinActive,true,'stop not yet confirmed');
done();
funcs.applySendspinSnapshot(idle,6,4);
assert.equal(root.sendspinActive,false,'confirmed stop');
funcs.applySendspinSnapshot(ma,7,3);
assert.equal(root.sendspinActive,false,'late response must not resurrect stopped MA');

// A title over a whole minute: the box checks Music Assistant every 2 s, the
// display asks every 500 ms. The bar runs, never falls back and does not reach
// the end early.
const realNow = Date.now;
let now = 1_000_000;
Date.now = () => now;
let shown = 0, sequence = 100;
for (let ms = 0; ms <= 60000; ms += 500) {
    now = 1_000_000 + ms;
    const sample = ms - ms % 2000;
    funcs.applySendspinSnapshot({sendspin_active:true, sendspin_title:'Title', sendspin_state:'playing',
        sendspin_media_id:'library://track/1', sendspin_duration_seconds:200,
        sendspin_position_seconds:sample / 1000, sendspin_sample_ms:1_000_000 + sample}, ++sequence, 4);
    const position = ProgressClock.positionAt(root.sendspinProgressClock, now, 200);
    assert(position >= shown - 1e-6, `bar falls back at ${ms} ms: ${shown} -> ${position}`);
    assert(Math.abs(position - ms / 1000) < 1, `bar is wrong at ${ms} ms: ${position}`);
    shown = position;
}
Date.now = realNow;
console.log('Issue #213 Sendspin transport polling: OK');
