'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const qml = fs.readFileSync(path.join(__dirname, '../App.qml'), 'utf8');
const strings = fs.readFileSync(path.join(__dirname, '../UiStrings.js'), 'utf8').replace(/^\.pragma library.*$/m, '');
const text = new Function(strings + '\nreturn text;')();
const languages = ['de', 'en', 'fr', 'es', 'it', 'nl', 'sv'];
function extract(name) {
  const at = qml.indexOf('function ' + name + '(');
  assert(at > 0, name + ' is missing');
  let depth = 0;
  for (let i = qml.indexOf('{', at); i < qml.length; i++) {
    if (qml[i] === '{') depth++;
    if (qml[i] === '}' && --depth === 0) return qml.slice(at, i + 1);
  }
  throw new Error('Unbalanced function ' + name);
}
// Every message exists in its own words in every language.
for (const key of ['playback.autoplay_refused', 'playback.title_outdated']) {
  const all = languages.map(language => text(language, key));
  assert.equal(new Set(all).size, languages.length, key);
  for (const message of all) assert(message.length > 40 && message.length < 170 && message.includes('Music Assistant'), message);
}
let shown = [], request = null;
const root = {
  pending: false, maNavigationGeneration: 0,
  trUi: key => text('de', key), cancelCoverLaunch() {}, nasPlaybackError: () => false,
  showMessage: (message, duration) => shown.push([message, duration])
};
const requestJson = (method, url, body, done, failed) => { request = {url, failed}; };
for (const name of ['musicResponseError', 'playContentTarget', 'externalPlay'])
  root[name] = new Function('root', 'requestJson', 'return ' + extract(name))(root, requestJson);
const refused = {responseText: '{"error":"x","code":"music_autoplay_refused"}'};
const outdated = {responseText: '{"error":"x","code":"music_reference_outdated"}'};
const autoplay = text('de', 'playback.autoplay_refused'), title = text('de', 'playback.title_outdated');
const start = {
  content: () => root.playContentTarget({type: 'music-assistant-album', uri: 'library://album/1'}),
  external: () => root.externalPlay({provider: 'music-assistant', provider_uri: 'library://album/1'}, 'Title', '')
};
for (const [way, general] of [['content', 'playback.failed'], ['external', 'playback.music_assistant_failed']]) {
  for (const [xhr, status, wanted] of [
    [refused, 502, autoplay], [outdated, 404, title],
    [{responseText: '{"error":"x"}'}, 502, text('de', general)],
    [{responseText: '{"code":"something_else"}'}, 502, text('de', general)],
    [{responseText: 'no JSON'}, 502, text('de', general)],
    [{responseText: 'null'}, 502, text('de', general)],
    [undefined, 0, text('de', general)]
  ]) {
    shown = [];
    start[way]();
    assert.equal(root.pending, true);
    request.failed(status, xhr);
    assert.equal(root.pending, false);
    assert.deepEqual(shown, [[wanted, wanted === autoplay || wanted === title ? 10000 : 6000]], way + ' ' + status);
  }
}
console.log('Music error messages: OK');
