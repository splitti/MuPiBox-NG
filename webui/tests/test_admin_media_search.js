'use strict';
// The panel reads the GET answer and saves one profile's ticks.
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

function element(tag) {
  return { tag, children: [], append(...n) { this.children.push(...n); }, replaceChildren(...n) { this.children = n; } };
}
const nodes = { 'media-search-list': element('div'), 'media-search-status': element('p') };
let toggle;
nodes['media-search-catalogs'] = { open: true, addEventListener: (_, fn) => { toggle = fn; } };
const saved = [];
const context = {
  document: { createElement: element, getElementById: id => nodes[id] },
  t: (_, fallback) => fallback,
  request: async (url, options) => {
    if (options) { saved.push(JSON.parse(options.body)); return {}; }
    return { catalogs: [{ id: 'radio', ready: true }, { id: 'jellyfin', ready: false }],
      profiles: [{ id: '', name: '', catalogs: [] }, { id: 'kid', name: 'Kim', catalogs: ['radio'] }] };
  },
};
vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../static/admin/media-search.js'), 'utf8'), context);

(async () => {
  toggle();
  await new Promise(resolve => setImmediate(resolve));
  const rows = nodes['media-search-list'].children;
  assert.strictEqual(rows.length, 2);
  const labels = rows[1].children[1].children;
  const boxes = labels.map(label => label.children[0]);
  assert.deepStrictEqual(boxes.map(b => b.checked), [true, false]);
  assert.match(labels[1].children[1].textContent, /Jellyfin \(not set up\)/);
  boxes[1].checked = true;
  boxes[1].onchange();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepStrictEqual(JSON.parse(JSON.stringify(saved)), [{ profile: 'kid', catalogs: ['radio', 'jellyfin'] }]);
  console.log('admin media search: ok');
})().catch(error => { console.error(error); process.exit(1); });
