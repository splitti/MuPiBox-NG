// Community web apps must not reach the sound card through Chromium. Their
// sound goes through the host bridge, which applies the box volume limits;
// Chromium's own output would bypass them (ALSA default device).
// This source-level check runs on CI hosts without QtQuick installed.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const view = fs.readFileSync(path.join(__dirname, '..', 'game', 'CommunityWebView.qml'), 'utf8');

function webEngineBlock(text) {
  const start = text.indexOf('WebEngineView {');
  assert.notEqual(start, -1, 'missing WebEngineView');
  let depth = 0;
  for (let i = start; i < text.length; i++) {
    if (text[i] === '{') depth++;
    if (text[i] === '}' && --depth === 0) return text.slice(start, i + 1);
  }
  assert.fail('unterminated WebEngineView block');
}

test('community web view mutes Chromium audio output', () => {
  const block = webEngineBlock(view);
  assert.match(block, /^\s*audioMuted:\s*true\s*$/m);
  assert.doesNotMatch(block, /audioMuted\s*=\s*false/);
  assert.doesNotMatch(view, /\.audioMuted\s*=\s*(?!true)/);
});
