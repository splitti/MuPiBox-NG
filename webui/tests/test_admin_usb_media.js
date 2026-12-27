'use strict';
// The panel shows stored settings and known drives and saves each change.
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

function element(tag) {
  return { tag, children: [], value: '', checked: false, textContent: '',
    append(...n) { this.children.push(...n); }, replaceChildren(...n) { this.children = n; },
    addEventListener(_, fn) { this.toggle = fn; } };
}
const nodes = {};
const node = id => nodes[id] || (nodes[id] = element(id));
const calls = [];
const answer = { settings: { disabled: false, require_approval: true, on_plug: 'play', known: [{ id: 'usb-a', label: 'Kids', approved: true }, { id: 'usb-b', label: '' }] },
  media: [{ id: 'usb-b', state: 'ready', albums: 3, limited: true }] };
vm.runInNewContext(fs.readFileSync(path.join(__dirname, '../static/admin/usb-media.js'), 'utf8'), {
  document: { createElement: element, getElementById: node },
  t: (_, fallback) => fallback,
  setTimeout: () => 0, clearTimeout: () => {},
  request: async (url, options) => { calls.push([options?.method || 'GET', url, options?.body]); return answer; },
});
const tick = () => new Promise(resolve => setImmediate(resolve));

(async () => {
  node('usb-media-settings').open = true;
  node('usb-media-settings').toggle();
  await tick();
  assert.strictEqual(node('usb-media-enabled').checked, true);
  assert.strictEqual(node('usb-media-approval').checked, true);
  assert.strictEqual(node('usb-media-on-plug').value, 'play');
  const rows = node('usb-media-list').children;
  assert.strictEqual(rows.length, 2);
  const [text, label, forget] = rows[0].children; // newest first
  assert.strictEqual(text.children[0].textContent, 'USB');
  assert.strictEqual(text.children[1].textContent, 'Ready · 3 albums · only partly read (too many files)');
  assert.strictEqual(rows[1].children[0].children[1].textContent, 'Not plugged in');

  node('usb-media-enabled').checked = false;
  node('usb-media-enabled').onchange();
  await tick();
  assert.deepStrictEqual(JSON.parse(calls.at(-1)[2]), { disabled: true, require_approval: true, restricted_profiles: false, on_plug: 'play' });
  label.children[0].checked = true;
  label.children[0].onchange();
  await tick();
  assert.deepStrictEqual(calls.at(-1), ['PUT', '/api/admin/usb-media/known/usb-b', '{"approved":true}']);
  forget.onclick();
  await tick();
  assert.deepStrictEqual(calls.at(-1).slice(0, 2), ['DELETE', '/api/admin/usb-media/known/usb-b']);
  answer.media = [{ id: 'usb-b', state: 'ready', albums: 3 }];
  answer.import = { id: 'usb-b', state: 'done', copied: 4, total: 4 };
  node('usb-media-refresh').onclick();
  await tick();
  const [body, , , importButton] = node('usb-media-list').children[0].children;
  assert.strictEqual(body.children[2].textContent, 'Copied to the library · 4/4');
  importButton.onclick();
  await tick();
  assert.deepStrictEqual(calls.at(-1).slice(0, 2), ['POST', '/api/admin/usb-media/known/usb-b/import']);
  console.log('admin usb media: ok');
})().catch(error => { console.error(error); process.exit(1); });
