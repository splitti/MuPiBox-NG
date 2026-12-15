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
console.log('Issue #213 Sendspin transport polling: OK');
