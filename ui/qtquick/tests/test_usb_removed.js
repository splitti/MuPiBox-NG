'use strict';
// A pulled stick closes its folder, but only while that folder is on screen.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const qml = fs.readFileSync(path.join(__dirname, '..', 'App.qml'), 'utf8');
const start = qml.indexOf('function leaveRemovedUSB()');
const source = qml.slice(start, qml.indexOf('function openUSB()', start));

function run(view, stack, sources) {
  const root = { spotifyBrowseStack: stack, usbSources: sources, karaokeViewOpen: false, backs: 0,
    contextBarActive: () => view, navBack() { this.backs++; this.spotifyBrowseStack = this.spotifyBrowseStack.slice(0, -1); } };
  vm.runInNewContext(source + '\nleaveRemovedUSB()', { root });
  return root.backs;
}
const usb = id => ({ provider: 'usb-library', id });
assert.equal(run('spotify', [usb('usb:a'), usb('usb:a')], []), 2);
assert.equal(run('spotify', [usb('usb:a')], ['usb:a']), 0);
assert.equal(run('spotify', [{ provider: 'spotify', id: 'x' }], []), 0);
for (const view of ['games', 'player', 'gallery', 'tonstudio', '']) assert.equal(run(view, [usb('usb:a')], []), 0, view);
console.log('usb removal navigation: ok');
