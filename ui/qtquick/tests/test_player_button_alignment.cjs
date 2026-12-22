// Regression guard for the 800x480 Player screenshot (Pi Display 2).
// This source-level check runs on CI hosts without QtQuick installed.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const app = fs.readFileSync(path.join(__dirname, '..', 'App.qml'), 'utf8');
const arrow = fs.readFileSync(path.join(__dirname, '..', 'BackArrow.qml'), 'utf8');

function between(text, start, end) {
  const i = text.indexOf(start);
  assert.notEqual(i, -1, `missing start marker: ${start}`);
  const j = text.indexOf(end, i);
  assert.notEqual(j, -1, `missing end marker: ${end}`);
  return text.slice(i, j);
}

test('full Player volume +/- glyphs are centered in their touch targets', () => {
  const row = between(app, 'id: playerVolumeButtons', '// Phase 14 §23.1');
  for (const glyph of ['−', '+']) {
    const escaped = glyph === '+' ? '\\+' : glyph;
    assert.match(row, new RegExp('Text\\s*\\{\\s*anchors.centerIn: parent\\s*text: "' + escaped + '"'));
  }
  assert.doesNotMatch(row, /anchors\.rightMargin: root\.playerSize\(8\)/);
  assert.doesNotMatch(row, /x: root\.playerSize\(7\)/);
  assert.match(row, /id: volumeDownTouch; anchors.fill: parent; onClicked: root.onVolumeStepTapped\(-1\)/);
  assert.match(row, /id: volumeUpTouch; anchors.fill: parent; onClicked: root.onVolumeStepTapped\(1\)/);
});

test('shared Back icon is centered and remains geometrically symmetric', () => {
  const header = between(app, 'id: contextBackButton', 'id: contextBackTouch');
  // Properties may be declared in any order inside the BackArrow block.
  assert.match(header, /BackArrow\s*\{[^{}]*anchors\.centerIn: parent/);
  for (const x of ['0.17', '0.83']) {
    assert.ok(arrow.includes(`arrow.width * ${x}`), `missing horizontal bound ${x}`);
  }
  for (const y of ['0.20', '0.80']) {
    assert.ok(arrow.includes(`arrow.height * ${y}`), `missing vertical bound ${y}`);
  }
});
