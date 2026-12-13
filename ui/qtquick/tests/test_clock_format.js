'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '..', 'ClockFormat.js'), 'utf8').replace(/^\s*\.pragma library\s*/,'');
const sandbox = {};
vm.createContext(sandbox);
vm.runInContext(source, sandbox);
const clock = (hour, minute, format) => sandbox.formatClock(new Date(2026, 0, 1, hour, minute), format);
for (const [hour,minute,as24,as12] of [
  [0,0,'00:00','12:00 AM'],
  [8,5,'08:05','8:05 AM'],
  [12,0,'12:00','12:00 PM'],
  [13,9,'13:09','1:09 PM'],
  [20,0,'20:00','8:00 PM'],
  [23,59,'23:59','11:59 PM'],
]) {
  assert.equal(clock(hour,minute,'24h'),as24);
  assert.equal(clock(hour,minute,'12h'),as12);
  assert.equal(clock(hour,minute,undefined),as24);
}
console.log('Clock format tests passed');
