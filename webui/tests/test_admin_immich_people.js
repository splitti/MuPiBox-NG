'use strict';
// The Immich list offers favourites, memories and people next to the albums
// and never drops a choice it can no longer name.
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

class Element {
  constructor(tag) { this.tag = tag; this.children = []; this.dataset = {}; this.listeners = {}; this.value = ''; this.checked = false; }
  append(...nodes) { for (const n of nodes) { n.parent = this; this.children.push(n); } }
  before(node) { node.parent = this.parent; this.parent.children.splice(this.parent.children.indexOf(this), 0, node); }
  replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
  setAttribute() {}
  addEventListener(name, fn) { this.listeners[name] = fn; }
  dispatchEvent(event) { changes.push(event.type); }
  all() { return this.children.flatMap(child => [child, ...child.all()]); }
  querySelectorAll() { return this.inputs().filter(input => input.dataset.immichAlbum.startsWith('people-')); }
  inputs() { return this.all().filter(node => node.dataset.immichAlbum); }
}
const changes = [];
const errors = [];
const list = new Element('div');
let answer;
const oma = '11111111-1111-4111-8111-111111111111', mia = '22222222-2222-4222-8222-222222222222', gone = '33333333-3333-4333-8333-333333333333';
const context = {
  $: () => list,
  t: (_, fallback) => fallback,
  message: (text, bad) => { if (bad) errors.push(text); },
  request: async () => answer,
  settings: { services: { gallery: { immich_albums: ['memories', `people-${oma}_${mia}`, `people-${gone}`] } } },
  document: { createElement: tag => new Element(tag), querySelectorAll: () => list.inputs() },
  Option: function Option(text, value) { const o = new Element('option'); o.textContent = text; o.value = value; return o; },
  Event: function Event(type) { this.type = type; },
};
const source = fs.readFileSync(path.join(__dirname, '../static/admin/admin.js'), 'utf8');
const take = name => { const from = source.indexOf(name); return source.slice(from, source.indexOf('\n}\n', from) + 3); };
vm.runInNewContext(take('function galleryImmichSelectedAlbums(') + take('async function loadGalleryImmichAlbums(') +
  ';this.load=loadGalleryImmichAlbums;this.chosen=galleryImmichSelectedAlbums;', context);
const chosen = () => [...context.chosen()].sort();

(async () => {
  answer = { albums: [{ id: 'a1', albumName: 'Urlaub', assetCount: 3 }], people: [{ id: mia, name: 'Mia' }, { id: oma, name: 'Oma' }], people_allowed: true, memories_allowed: true };
  await context.load();
  const labels = list.all().filter(node => node.tag === 'span').map(node => node.textContent);
  assert.ok(labels.includes('Oma & Mia') && labels.includes('Unbekannte Person') && labels.includes('Urlaub (3)'), labels.join());
  const before = ['memories', `people-${gone}`, `people-${oma}_${mia}`].sort();
  assert.deepStrictEqual(chosen(), before);

  const selects = list.all().filter(node => node.tag === 'select');
  const add = list.all().find(node => node.tag === 'button');
  selects[0].value = mia; selects[1].value = mia;
  add.listeners.click();
  assert.strictEqual(errors.length, 1, 'one person is no album together');
  // Mia and Oma are already there as Oma and Mia.
  selects[0].value = mia; selects[1].value = oma;
  add.listeners.click();
  assert.deepStrictEqual(chosen(), before);
  list.inputs().find(input => input.dataset.immichAlbum === `people-${oma}_${mia}`).checked = false;
  selects[0].value = mia; selects[1].value = oma;
  add.listeners.click();
  assert.deepStrictEqual(chosen(), before);
  assert.deepStrictEqual(changes, ['change'], 'the page must notice the new choice');

  // A key without the permissions keeps what was chosen before.
  answer = { albums: [], people: null, people_allowed: false, memories_allowed: false };
  await context.load();
  assert.deepStrictEqual(chosen(), before);
  const hints = list.all().filter(node => node.tag === 'p').map(node => node.textContent).join(' ');
  assert.match(hints, /person\.read/);
  assert.match(hints, /memory\.read/);
  console.log('admin immich people: ok');
})().catch(error => { console.error(error); process.exit(1); });
