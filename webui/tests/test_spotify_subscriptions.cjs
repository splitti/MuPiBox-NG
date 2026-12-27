'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function element(tag) {
  const e = {tag, children: [], dataset: {}, value: '', textContent: '', className: '', disabled: false, open: false,
    append(...c) { e.children.push(...c.map(x => { if (typeof x === 'object') x.parent = e; return x })) },
    prepend(...c) { e.children.unshift(...c) },
    replaceChildren(...c) { e.children = []; e.append(...c) },
    remove() { e.parent.children = e.parent.children.filter(x => x !== e) },
    removeAttribute(n) { delete e[n] },
    cloneNode() { return element(tag) },
    querySelectorAll() { return [] }};
  return e;
}
const ids = {}, sent = [];
const context = {
  $: id => ids[id] ||= element('div'),
  t: (key, fallback) => fallback || key,
  typeKeys: {},
  document: {createElement: element},
  window: {confirm: () => true},
  createAdminArtworkImage: () => element('img'),
  loadSpotifySmartSync: async () => { sent.push('reload') },
  request: async (url, options = {}) => { sent.push(options.body || url); return {cards: [], items: []} },
};
vm.createContext(context);
vm.runInContext(fs.readFileSync(__dirname + '/../static/admin/spotify-subscriptions.js', 'utf8'), context);
const all = (e, tag) => e.children.flatMap(c => [...(c.tag === tag ? [c] : []), ...all(c, tag)]);
const button = (root, label) => all(root, 'button').find(b => b.textContent === label);

(async () => {
  context.showSpotifySubscriptions([
    {id: 'prefix', kind: 'prefix', name: 'MuPiBox', paused: false, row_id: '', entries: []},
    {id: 'artist:a', kind: 'artist', name: '<img>', paused: true, row_id: '', entries: [{id: 'album:1', title: 'Eins', new: true}]},
  ]);
  const [prefix, artist] = ids['spotify-subs-cards'].children;
  assert.equal(button(prefix, 'Abo beenden'), undefined, 'the name rule cannot be ended');
  assert.equal(all(artist, 'strong')[0].textContent, '<img>', 'names are text, never markup');
  await button(artist, 'Fortsetzen').onclick();
  assert.deepEqual(JSON.parse(sent.pop()), {id: 'artist:a', action: 'update', paused: false});
  await button(ids['spotify-subs-cards'], 'Ausblenden')?.onclick();
  context.showSpotifyOrphans([{id: 'spotify-album-1', title: 'Eins'}], false);
  sent.length = 0;
  await button(ids['spotify-sync-orphans'], 'Behalten').onclick();
  assert.deepEqual(JSON.parse(sent[0]), {id: 'spotify-album-1', action: 'keep'});
  assert.equal(sent[1], 'reload');
  context.showSpotifySubsResults([{provider_type: 'show', provider_id: 's'}, {provider_type: 'album', provider_id: 'b', provider_name: 'B'}]);
  assert.equal(all(ids['spotify-subs-results'], 'button').length, 1, 'shows are not offered');
  sent.length = 0;
  await button(ids['spotify-subs-results'], 'Hinzufügen').onclick();
  assert.equal(JSON.parse(sent[0]).id, 'album:b');
  console.log('Spotify subscription cards: OK');
})().catch(e => { console.error(e); process.exit(1) });
